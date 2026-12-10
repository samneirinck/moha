package moha

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type publication struct {
	topic, payload string
}

func discovery(id string) []publication {
	base := "moha/" + id
	payload, err := json.Marshal(map[string]any{
		"name":               "Connectivity",
		"unique_id":          id + "_connectivity",
		"device_class":       "connectivity",
		"state_topic":        base + "/state",
		"availability_topic": base + "/availability",
		"device": map[string]any{
			"identifiers": []string{id},
			"name":        "Moha (" + id + ")",
		},
	})
	if err != nil {
		panic(err) // The payload contains only strings and string slices.
	}
	return []publication{
		{"homeassistant/binary_sensor/" + id + "_connectivity/config", string(payload)},
		{base + "/state", "ON"},
		{base + "/availability", "online"},
	}
}

func runMQTT(ctx context.Context, cfg config, id string, online *atomic.Bool) {
	broker, err := cfg.broker()
	if err != nil {
		slog.Error("invalid MQTT settings", "error", err)
		return
	}
	messages := discovery(id)
	availability := messages[len(messages)-1].topic
	for ctx.Err() == nil {
		lost := make(chan error, 1)
		opts := clientOptions(broker, id).
			SetWill(availability, "offline", 1, true).
			SetConnectionLostHandler(func(_ mqtt.Client, err error) { lost <- err })

		err := mqttSession(ctx, mqtt.NewClient(opts), lost, messages, availability, online)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("MQTT unavailable; retrying in 5s", "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func clientOptions(broker brokerSettings, id string) *mqtt.ClientOptions {
	return mqtt.NewClientOptions().
		AddBroker(broker.endpoint).
		SetClientID(id).
		SetUsername(broker.username).
		SetPassword(broker.password).
		SetTLSConfig(broker.tlsConfig).
		SetProtocolVersion(4). // MQTT 3.1.1
		SetAutoReconnect(false).
		SetConnectTimeout(3 * time.Second).
		SetWriteTimeout(3 * time.Second).
		SetKeepAlive(15 * time.Second).
		SetPingTimeout(5 * time.Second)
}

func waitMQTT(ctx context.Context, token mqtt.Token) error {
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return errors.New("MQTT operation timed out")
	case <-token.Done():
		return token.Error()
	}
}

func mqttSession(ctx context.Context, client mqtt.Client, lost <-chan error, messages []publication, availability string, online *atomic.Bool) error {
	token := client.Connect()
	token.Wait() // A single attempt, bounded by the MQTT client's connect timeout.
	if err := token.Error(); err != nil {
		return err
	}
	defer func() {
		online.Store(false)
		if client.IsConnectionOpen() {
			client.Publish(availability, 1, true, "offline").WaitTimeout(2 * time.Second)
		}
		client.Disconnect(250)
	}()

	for _, msg := range messages {
		if err := waitMQTT(ctx, client.Publish(msg.topic, 1, true, msg.payload)); err != nil {
			return err
		}
	}
	online.Store(true)
	slog.Info("published Home Assistant MQTT discovery")
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-lost:
		return err
	}
}
