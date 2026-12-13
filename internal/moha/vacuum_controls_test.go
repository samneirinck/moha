package moha

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestVacuumCommandAllowlist(t *testing.T) {
	topic := vacuumCommandTopic("123")
	for _, tc := range []struct {
		commandName string
		siid, aiid  uint16
	}{
		{"start", 2, 1}, {"pause", 2, 2}, {"stop", 4, 2}, {"return_to_base", 3, 1}, {"locate", 7, 1},
	} {
		robotID, commandName := vacuumCommandTarget(topic, []byte(tc.commandName), false)
		req, ok := vacuumAction(robotID, commandName)
		if !ok || req.RobotID != "123" || req.SIID != tc.siid || req.AIID != tc.aiid || len(req.In) != 0 {
			t.Fatalf("unexpected %q action: %+v", tc.commandName, req)
		}
		if robotID, _ := vacuumCommandTarget(topic, []byte(tc.commandName), true); robotID != "" {
			t.Fatalf("accepted retained %q", tc.commandName)
		}
	}
	for _, commandName := range []string{"START", "start ", "resume", `{"action":"start"}`, "request-map", "fast_mapping"} {
		if robotID, _ := vacuumCommandTarget(topic, []byte(commandName), false); robotID != "" {
			t.Errorf("accepted %q", commandName)
		}
	}
	if robotID, _ := vacuumCommandTarget(vacuumCommandTopic("../x"), []byte("start"), false); robotID != "" {
		t.Error("accepted invalid robot ID")
	}
}

func TestVacuumCommandDiscovery(t *testing.T) {
	for _, model := range []string{v50Model, "mova.vacuum.other", "mova.mower.other"} {
		found := false
		for _, p := range homeAssistantDiscovery(robotIdentity{robotID: "123", model: model, kind: robotKindFromModel(model)}, "status", false) {
			if p.topic != "homeassistant/vacuum/moha_mova_123/vacuum/config" {
				continue
			}
			found = true
			var d struct {
				Command  string   `json:"command_topic"`
				Features []string `json:"supported_features"`
				Retain   bool     `json:"retain"`
			}
			if err := json.Unmarshal([]byte(p.payload), &d); err != nil {
				t.Fatal(err)
			}
			if model == v50Model {
				if d.Command != vacuumCommandTopic("123") || !slices.Equal(d.Features, []string{"start", "pause", "stop", "return_home", "locate", "status", "fan_speed", "send_command", "clean_spot"}) || d.Retain {
					t.Fatalf("wrong discovery: %+v", d)
				}
			} else if d.Command != "" || len(d.Features) != 0 {
				t.Fatalf("other vacuum should stay read-only: %+v", d)
			}
		}
		if found != (model != "mova.mower.other") {
			t.Errorf("unexpected vacuum entity for %s: %v", model, found)
		}
	}
}

func TestVacuumCommandQueuePrioritizesStop(t *testing.T) {
	if queueVacuumCommand("", vacuumStart) != "" || queueVacuumCommand("", vacuumPause) != vacuumPause || queueVacuumCommand(vacuumPause, vacuumDock) != vacuumDock || queueVacuumCommand("", vacuumDock) != vacuumDock || queueVacuumCommand(vacuumDock, vacuumStop) != vacuumStop || queueVacuumCommand(vacuumStop, vacuumDock) != vacuumStop {
		t.Fatal("wrong pending command policy")
	}
}
