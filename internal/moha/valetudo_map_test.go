package moha

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"moha/internal/robotmap"
)

func TestValetudoDiscoveryUsesCameraCompatibleBase(t *testing.T) {
	robot := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	for _, msg := range homeAssistantDiscovery(robot, "moha/ha/availability", true) {
		if msg.topic != "homeassistant/vacuum/moha_mova_123/vacuum/config" {
			continue
		}
		var cfg struct {
			State        string `json:"state_topic"`
			Mode         string `json:"availability_mode"`
			Availability []struct{ Topic string }
			Command      string         `json:"command_topic"`
			Device       map[string]any `json:"device"`
		}
		if err := json.Unmarshal([]byte(msg.payload), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.State != "moha/mova/123/vacuum" || len(cfg.Availability) != 2 || cfg.Availability[0].Topic != "moha-map/123/$state" || cfg.Availability[1].Topic != "moha/ha/availability" || cfg.Mode != "all" || cfg.Command != vacuumCommandTopic(robot.robotID) || cfg.Device["sw_version"] != "Valetudo-compatible map adapter (Moha)" || cfg.Device["manufacturer"] != "MOVA" {
			t.Fatalf("bad discovery: %+v", cfg)
		}
		return
	}
	t.Fatal("vacuum not discovered")
}

func TestValetudoDiscoveryClearsLegacyRetainedTopics(t *testing.T) {
	robot := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	messages := homeAssistantDiscovery(robot, "moha/ha/availability", true)
	for _, want := range []publication{
		{"moha/mova/123/$state", "", true},
		{"moha/mova/123/MapData/segments", "", true},
		{"moha/mova/123/MapData/map-data", "", true},
		{"moha-map/123/$state", "ready", true},
	} {
		if !slices.Contains(messages, want) {
			t.Errorf("missing retained publication for %s", want.topic)
		}
	}
}

func TestValetudoSavedMapLocalSample(t *testing.T) {
	path := os.Getenv("MOHA_TEST_SAVED_MAP")
	if path == "" {
		t.Skip("no optional local saved-map file")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := readSavedMapFile(path, info)
	if err != nil {
		t.Fatal(err)
	}
	f, angle, err := robotmap.DecodeActiveSavedMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	payload, _, err := robotmap.EncodeValetudo(f, angle, robotmap.Pose{})
	if err != nil {
		t.Fatal(err)
	}
	if output := os.Getenv("MOHA_TEST_VALETUDO_OUTPUT"); output != "" {
		if err := os.WriteFile(output, payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("encoded %d-byte Valetudo map", len(payload))
}
