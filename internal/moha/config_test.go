package moha

import (
	"os"
	"path/filepath"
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

func TestConfigSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "config.json")
	if cfg, err := loadConfig(path, config{}); err != nil || cfg.MQTTURL != "mqtt://localhost:1883" {
		t.Fatalf("missing config should use localhost: %+v, %v", cfg, err)
	}
	if cfg, err := loadConfig(path, config{MOVADeviceID: "123"}); err != nil || cfg.MQTTURL != defaultMQTTURL || cfg.MOVADeviceID != "123" {
		t.Fatalf("robot ID override should work with localhost: %+v, %v", cfg, err)
	}
	saved := config{MQTTURL: "mqtt://saved"}
	if err := saveConfig(path, saved); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("config mode = %o, want 600", info.Mode().Perm())
	}
	if cfg, err := loadConfig(path, config{}); err != nil || cfg != saved {
		t.Fatalf("saved config not loaded: %+v, %v", cfg, err)
	}
	if cfg, err := loadConfig(path, config{MOVADeviceID: "123"}); err != nil || cfg.MQTTURL != saved.MQTTURL || cfg.MOVADeviceID != "123" {
		t.Fatalf("robot ID override should preserve saved endpoint: %+v, %v", cfg, err)
	}
	env := config{MQTTURL: "mqtt://env", MOVADeviceID: "1234567890"}
	if cfg, err := loadConfig(path, env); err != nil || cfg != env {
		t.Fatalf("env config should win: %+v, %v", cfg, err)
	}
}

func TestMOVADeviceID(t *testing.T) {
	for _, did := range []string{"", "123", "-123"} {
		if err := (config{MQTTURL: "mqtt://broker", MOVADeviceID: did}).validate(); err != nil {
			t.Errorf("valid MOVA ID %q rejected: %v", did, err)
		}
	}
	for _, did := range []string{"+", "123/#", "../123", "123456789012345678901"} {
		if err := (config{MQTTURL: "mqtt://broker", MOVADeviceID: did}).validate(); err == nil {
			t.Errorf("invalid MOVA ID %q accepted", did)
		}
	}
}
