package moha

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestConfiguredMQTTStartsWhileHTTPIsStarting(t *testing.T) {
	broker, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	if err := broker.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveHTTPAndMQTT(ctx, func(ctx context.Context) (net.Listener, error) {
			// Hold HTTP startup until shutdown; MQTT must not wait for it.
			<-ctx.Done()
			return nil, ctx.Err()
		}, config{MQTTURL: "mqtt://" + broker.Addr().String()}, serviceOptions{}, "", "test")
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("server error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})

	conn, err := broker.Accept()
	if err != nil {
		t.Fatalf("MQTT did not connect while HTTP startup was blocked: %v", err)
	}
	conn.Close()
}
