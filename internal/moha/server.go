// Package moha runs the web setup server and MQTT device.
package moha

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"sync"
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
		MQTTURL:         os.Getenv("MQTT_URL"),
		MQTTTopicFilter: os.Getenv("MQTT_TOPIC_FILTER"),
		MQTTForwardURL:  os.Getenv("MQTT_FORWARD_URL"),
	})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", envOr("HTTP_ADDR", ":8080"))
	if err != nil {
		return err
	}
	return serve(ctx, listener, cfg, path, id)
}

func serve(ctx context.Context, listener net.Listener, cfg config, path, id string) error {
	app := &webApp{configPath: path, ready: make(chan config, 1)}
	if cfg.MQTTURL != "" {
		app.configured = true
		app.ready <- cfg
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mqttDone := make(chan struct{})
	go func() {
		defer close(mqttDone)
		select {
		case cfg := <-app.ready:
			var workers sync.WaitGroup
			if cfg.MQTTTopicFilter != "" {
				workers.Go(func() { runEvents(ctx, cfg, id, handleMQTTEvent) })
			}
			runMQTT(ctx, cfg, id, &app.online)
			cancel()
			workers.Wait()
		case <-ctx.Done():
		}
	}()

	srv := &http.Server{
		Handler:           app.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	httpDone := make(chan error, 1)
	go func() {
		slog.Info("starting web server", "address", listener.Addr())
		httpDone <- srv.Serve(listener)
	}()

	var err error
	select {
	case err = <-httpDone:
		cancel()
	case <-ctx.Done():
		shutdown, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelShutdown()
		err = srv.Shutdown(shutdown)
		<-httpDone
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
