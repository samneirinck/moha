package broker

import (
	"strings"
	"testing"
)

func TestParseBroker(t *testing.T) {
	endpoint, user, pass, err := parseBroker("mqtts://reader:p%40ss@[::1]")
	if err != nil || endpoint != "ssl://[::1]:8883" || user != "reader" || pass != "p@ss" {
		t.Fatal("TLS URL was not translated correctly")
	}
	endpoint, _, _, err = parseBroker("mqtt://broker")
	if err != nil || endpoint != "tcp://broker:1883" {
		t.Fatalf("plain MQTT endpoint = %q, err = %v", endpoint, err)
	}

	for _, raw := range []string{"", "http://broker", "mqtt://broker/topic", "mqtt://broker:65536", "mqtt://broker:", "mqtt://broker?key=value", "mqtt://user:secret%xx@broker"} {
		if _, _, _, err := parseBroker(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("expected a safe validation error, got %v", err)
		}
	}
}
