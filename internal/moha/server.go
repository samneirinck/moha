// Package moha runs the web setup server and MQTT device.
package moha

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Run loads settings and serves HTTP and MQTT until ctx is canceled or HTTP fails.
func Run(ctx context.Context) error {
	path := envOr("MOHA_CONFIG", "config.json")
	id := envOr("MOHA_DEVICE_ID", "moha")
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,23}$`).MatchString(id) {
		return errors.New("MOHA_DEVICE_ID must be 1–23 letters, digits, underscores or hyphens")
	}
	cfg, err := loadConfig(path, config{
		MQTTURL:      os.Getenv("MQTT_URL"),
		MOVADeviceID: os.Getenv("MOVA_DEVICE_ID"),
	})
	if err != nil {
		return err
	}
	uploadDir := filepath.Join(filepath.Dir(path), "uploads")
	cfg.uploads, err = newUploadService(os.Getenv("MOVA_UPLOAD_BASE_URL"), uploadDir)
	cfg.valetudoMap = os.Getenv("MOVA_PUBLISH_VALETUDO_MAP") == "1"
	cfg.publishSavedMapPNG = os.Getenv("MOVA_PUBLISH_MAP") == "1"
	cfg.savedMapDir = uploadDir
	if err != nil {
		return err
	}
	captureMode := os.Getenv("MOHA_CAPTURE")
	cfg.capture, err = startCapture(filepath.Dir(path), captureMode)
	if err != nil {
		if captureMode != "" {
			return err
		}
		// Read-only deployments should still be able to run the bridge.
		slog.Warn("robot capture unavailable", "error", err)
	}
	defer cfg.capture.close()
	addr := envOr("HTTP_ADDR", ":8080")
	return serve(ctx, func(ctx context.Context) (net.Listener, error) {
		return (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	}, cfg, path, id)
}

func serve(ctx context.Context, listen func(context.Context) (net.Listener, error), cfg config, path, id string) error {
	app := &webApp{configPath: path, ready: make(chan config, 1), configured: cfg.MQTTURL != ""}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mqttDone := make(chan struct{})
	go func() {
		defer close(mqttDone)
		mqttConfig := cfg
		if mqttConfig.MQTTURL == "" {
			// Only first-run setup needs to wait for settings from HTTP.
			select {
			case mqttConfig = <-app.ready:
				// Web setup supplies broker settings only; keep any startup default.
				mqttConfig.MOVADeviceID = cfg.MOVADeviceID
				mqttConfig.capture = cfg.capture
				mqttConfig.uploads = cfg.uploads
				mqttConfig.savedMapDir = cfg.savedMapDir
				mqttConfig.valetudoMap = cfg.valetudoMap
				mqttConfig.publishSavedMapPNG = cfg.publishSavedMapPNG
			case <-ctx.Done():
				return
			}
		}
		runMQTT(ctx, mqttConfig, id, path+".devices.json", &app.online)
	}()

	handler := app.handler()
	if cfg.uploads != nil {
		mux := http.NewServeMux()
		mux.Handle("/uploads/{token}", cfg.uploads)
		mux.Handle("/", handler)
		handler = mux
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	httpDone := make(chan error, 1)
	go func() {
		listener, err := listen(ctx)
		if err == nil {
			slog.Info("starting web server", "address", listener.Addr())
			err = srv.Serve(listener)
		}
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, context.Canceled) {
			err = nil
		}
		httpDone <- err
	}()

	var err error
	select {
	case err = <-httpDone:
		cancel()
	case <-ctx.Done():
		shutdown, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelShutdown()
		err = errors.Join(srv.Shutdown(shutdown), <-httpDone)
	}
	<-mqttDone
	return err
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
