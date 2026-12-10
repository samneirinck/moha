//go:build integration

package moha

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mosquitto"
)

func TestMQTTIntegration(t *testing.T) {
	brokerURL := integrationBroker(t, "MOHA_TEST_MQTT_URL")
	id := "moha-it-" + strings.ToLower(rand.Text()[:12])
	path := filepath.Join(t.TempDir(), "config.json")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := "http://" + listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var serveErr error
	go func() {
		defer close(done)
		serveErr = serve(ctx, listener, config{}, path, id)
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
			if serveErr != nil {
				t.Errorf("server error: %v", serveErr)
			}
		case <-time.After(12 * time.Second):
			t.Error("server did not stop")
		}
	})
	t.Cleanup(stop)

	httpClient := &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t.Cleanup(httpClient.CloseIdleConnections)
	resp, err := httpClient.PostForm(baseURL+"/setup", url.Values{"mqtt_url": {brokerURL}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("setup returned %s, want redirect to /", resp.Status)
	}
	if saved, err := loadConfig(path, config{}); err != nil || saved.MQTTURL != brokerURL {
		t.Fatal("setup did not persist the broker URL")
	}

	waitForOnlinePage(t, httpClient, baseURL)
	checkRetained(t, brokerURL, id, "online")
	stop()
	checkRetained(t, brokerURL, id, "offline")
}

func TestMQTTForwarding(t *testing.T) {
	sourceURL := integrationBroker(t, "MOHA_TEST_MQTT_URL")
	destinationURL := integrationBroker(t, "MOHA_TEST_MQTT_FORWARD_URL")
	prefix := "moha-test/" + strings.ToLower(rand.Text()[:12]) + "/"
	cfg := config{MQTTURL: sourceURL, MQTTForwardURL: destinationURL, MQTTTopicFilter: prefix + "events/#"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}

	publisher := eventTestClient(t, sourceURL, "source")
	observer := eventTestClient(t, destinationURL, "observer")
	forwarded := make(chan mqtt.Message, 8)
	waitMQTTToken(t, observer.Subscribe(prefix+"#", 2, func(_ mqtt.Client, msg mqtt.Message) {
		select {
		case forwarded <- msg:
		default:
		}
	}))

	// The retained message acts as a readiness signal without sleeps or logs.
	retained := mqttEvent{prefix + "events/status", "ready", 1, true}
	waitMQTTToken(t, publisher.Publish(retained.Topic, retained.QoS, true, retained.Payload))
	handled := make(chan mqttEvent, 8)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runEvents(ctx, cfg, prefix, func(event mqttEvent) {
			select {
			case handled <- event:
			case <-ctx.Done():
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("event worker did not stop")
		}
	})

	if got := awaitEvent(t, handled); got != retained {
		t.Fatalf("local retained event = %+v, want %+v", got, retained)
	}
	// MQTT 3.1.1 delivers a live publish with RETAIN unset to existing subscribers.
	if got := awaitEvent(t, forwarded); got.Topic() != retained.Topic || string(got.Payload()) != retained.Payload || got.Qos() != retained.QoS {
		t.Fatalf("forwarded retained event mismatch: %q %q QoS %d", got.Topic(), got.Payload(), got.Qos())
	}
	late := eventTestClient(t, destinationURL, "late")
	lateEvents := make(chan mqtt.Message, 1)
	waitMQTTToken(t, late.Subscribe(retained.Topic, 2, func(_ mqtt.Client, msg mqtt.Message) {
		select {
		case lateEvents <- msg:
		default:
		}
	}))
	if got := awaitEvent(t, lateEvents); !got.Retained() || string(got.Payload()) != retained.Payload {
		t.Fatal("destination did not retain the forwarded event")
	}

	waitMQTTToken(t, publisher.Publish(prefix+"ignore", 2, false, "not forwarded"))
	live := mqttEvent{prefix + "events/data", "\x00\xff\x01", 2, false}
	waitMQTTToken(t, publisher.Publish(live.Topic, live.QoS, false, live.Payload))
	if got := awaitEvent(t, handled); got != live {
		t.Fatalf("local event = %+v, want %+v", got, live)
	}
	if got := awaitEvent(t, forwarded); got.Topic() != live.Topic || string(got.Payload()) != live.Payload || got.Qos() != live.QoS || got.Retained() {
		t.Fatalf("forwarded event mismatch: %q %q QoS %d", got.Topic(), got.Payload(), got.Qos())
	}
}

func eventTestClient(t *testing.T, rawURL, name string) mqtt.Client {
	t.Helper()
	broker, err := newBrokerSettings(rawURL, "")
	if err != nil {
		t.Fatal(err)
	}
	client := mqtt.NewClient(clientOptions(broker, name+"-"+rand.Text()[:12]))
	waitMQTTToken(t, client.Connect())
	t.Cleanup(func() { client.Disconnect(250) })
	return client
}

func awaitEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for MQTT event")
		var zero T
		return zero
	}
}

func integrationBroker(t *testing.T, envName string) string {
	t.Helper()
	if brokerURL := os.Getenv(envName); brokerURL != "" {
		return brokerURL
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	broker, err := mosquitto.Run(ctx, "eclipse-mosquitto:2.0.23")
	if broker != nil {
		t.Cleanup(func() {
			if err := testcontainers.TerminateContainer(broker); err != nil {
				t.Errorf("stop Mosquitto: %v", err)
			}
		})
	}
	if err != nil {
		t.Fatalf("start Mosquitto (requires Docker): %v", err)
	}
	brokerURL, err := broker.BrokerURL(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return brokerURL
}

func waitForOnlinePage(t *testing.T, client *http.Client, baseURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("read status page: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("status page returned %s, read error: %v", resp.Status, err)
		}
		if strings.Contains(string(body), "MQTT: connected") {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("expected the status page to report MQTT connected")
		case <-ticker.C:
		}
	}
}

func checkRetained(t *testing.T, brokerURL, id, availability string) {
	t.Helper()
	endpoint, username, password, err := parseBroker(brokerURL)
	if err != nil {
		t.Fatal(err)
	}
	client := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(endpoint).
		SetClientID(id + "-rx").SetUsername(username).SetPassword(password).
		SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}).
		SetAutoReconnect(false).SetConnectTimeout(3 * time.Second))
	waitMQTTToken(t, client.Connect())
	defer client.Disconnect(250)

	// A new subscriber must receive all three messages without Moha republishing.
	discoveryTopic := "homeassistant/binary_sensor/" + id + "_connectivity/config"
	stateTopic := "moha/" + id + "/state"
	availabilityTopic := "moha/" + id + "/availability"
	pending := map[string]byte{discoveryTopic: 1, stateTopic: 1, availabilityTopic: 1}
	messages := make(chan mqtt.Message, len(pending))
	waitMQTTToken(t, client.SubscribeMultiple(pending, func(_ mqtt.Client, msg mqtt.Message) {
		select {
		case messages <- msg:
		default:
		}
	}))
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for len(pending) > 0 {
		select {
		case msg := <-messages:
			if !msg.Retained() {
				t.Fatalf("message on %s was not retained", msg.Topic())
			}
			switch msg.Topic() {
			case discoveryTopic:
				var payload struct {
					UniqueID          string `json:"unique_id"`
					DeviceClass       string `json:"device_class"`
					StateTopic        string `json:"state_topic"`
					AvailabilityTopic string `json:"availability_topic"`
					Device            struct{ Identifiers []string }
				}
				if err := json.Unmarshal(msg.Payload(), &payload); err != nil {
					t.Fatal(err)
				}
				if payload.UniqueID != id+"_connectivity" || payload.DeviceClass != "connectivity" ||
					payload.StateTopic != stateTopic || payload.AvailabilityTopic != availabilityTopic ||
					!slices.Equal(payload.Device.Identifiers, []string{id}) {
					t.Fatalf("unexpected discovery payload: %s", msg.Payload())
				}
			case stateTopic:
				if string(msg.Payload()) != "ON" {
					t.Fatalf("state = %q, want ON", msg.Payload())
				}
			case availabilityTopic:
				if string(msg.Payload()) != availability {
					t.Fatalf("availability = %q, want %q", msg.Payload(), availability)
				}
			}
			delete(pending, msg.Topic())
		case <-timer.C:
			t.Fatalf("missing retained messages: %v", pending)
		}
	}
}

func waitMQTTToken(t *testing.T, token mqtt.Token) {
	t.Helper()
	if !token.WaitTimeout(5 * time.Second) {
		t.Fatal("MQTT operation timed out")
	}
	if err := token.Error(); err != nil {
		t.Fatal(err)
	}
}
