// Package moha bridges MOVA and Dreame robots to Home Assistant over MQTT.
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

	"moha/internal/capture"
)

// serviceOptions holds runtime dependencies that are never saved in config.json.
type serviceOptions struct {
	capture            *capture.Recorder
	uploads            *uploadService
	savedMapDir        string
	valetudoMap        bool
	publishSavedMapPNG bool
}

// runService loads settings and runs the HTTP server and MQTT bridge.
func runService(ctx context.Context) error {
	path := envOr("MOHA_CONFIG", "config.json")
	bridgeID := envOr("MOHA_DEVICE_ID", "moha")
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,23}$`).MatchString(bridgeID) {
		return errors.New("MOHA_DEVICE_ID must be 1–23 letters, digits, underscores or hyphens")
	}
	cfg, err := loadConfig(path, config{
		MQTTURL: os.Getenv("MQTT_URL"),
		RobotID: os.Getenv("MOVA_DEVICE_ID"),
	})
	if err != nil {
		return err
	}
	options := serviceOptions{
		savedMapDir:        filepath.Join(filepath.Dir(path), "uploads"),
		valetudoMap:        envOr("MOVA_PUBLISH_VALETUDO_MAP", "1") == "1",
		publishSavedMapPNG: os.Getenv("MOVA_PUBLISH_MAP") == "1",
	}
	options.uploads, err = newUploadService(os.Getenv("MOVA_UPLOAD_BASE_URL"), options.savedMapDir)
	if err != nil {
		return err
	}
	captureMode := os.Getenv("MOHA_CAPTURE")
	options.capture, err = capture.Open(filepath.Dir(path), captureMode)
	if err != nil {
		if captureMode != "" {
			return err
		}
		// Read-only deployments should still be able to run the bridge.
		slog.Warn("robot capture unavailable", "error", err)
	}
	defer options.capture.Close()
	addr := envOr("HTTP_ADDR", ":8080")
	return serveHTTPAndMQTT(ctx, func(ctx context.Context) (net.Listener, error) {
		return (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	}, cfg, options, path, bridgeID)
}

func serveHTTPAndMQTT(ctx context.Context, listen func(context.Context) (net.Listener, error), cfg config, options serviceOptions, path, bridgeID string) error {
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
				// Web setup supplies broker settings only; keep the robot ID seed.
				mqttConfig = mqttConfig.forRobot(cfg.RobotID)
			case <-ctx.Done():
				return
			}
		}
		runMQTT(ctx, mqttConfig, options, bridgeID, path+".devices.json", &app.online)
	}()

	handler := app.handler()
	if options.uploads != nil {
		mux := http.NewServeMux()
		mux.Handle("/uploads/{token}", options.uploads)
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
