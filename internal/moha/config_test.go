package moha

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "config.json")
	if cfg, err := loadConfig(path, config{}); err != nil || cfg.MQTTURL != "mqtt://localhost:1883" {
		t.Fatalf("missing config should use localhost: %+v, %v", cfg, err)
	}
	if cfg, err := loadConfig(path, config{RobotID: "123"}); err != nil || cfg.MQTTURL != defaultMQTTURL || cfg.RobotID != "123" {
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
	if cfg, err := loadConfig(path, config{RobotID: "123"}); err != nil || cfg.MQTTURL != saved.MQTTURL || cfg.RobotID != "123" {
		t.Fatalf("robot ID override should preserve saved endpoint: %+v, %v", cfg, err)
	}
	env := config{MQTTURL: "mqtt://env", RobotID: "1234567890"}
	if cfg, err := loadConfig(path, env); err != nil || cfg != env {
		t.Fatalf("env config should win: %+v, %v", cfg, err)
	}
}

func TestMOVADeviceID(t *testing.T) {
	for _, robotID := range []string{"", "123", "-123"} {
		if err := (config{MQTTURL: "mqtt://broker", RobotID: robotID}).validate(); err != nil {
			t.Errorf("valid MOVA ID %q rejected: %v", robotID, err)
		}
	}
	for _, robotID := range []string{"+", "123/#", "../123", "123456789012345678901"} {
		if err := (config{MQTTURL: "mqtt://broker", RobotID: robotID}).validate(); err == nil {
			t.Errorf("invalid MOVA ID %q accepted", robotID)
		}
	}
}
