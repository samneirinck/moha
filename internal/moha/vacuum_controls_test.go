package moha

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestVacuumCommandAllowlist(t *testing.T) {
	topic := vacuumCommandTopic("123")
	for _, tc := range []struct {
		word       string
		siid, aiid uint16
	}{
		{"start", 2, 1}, {"pause", 2, 2}, {"stop", 4, 2}, {"return_to_base", 3, 1}, {"locate", 7, 1},
	} {
		did, word := vacuumCommandTarget(topic, []byte(tc.word), false)
		req, ok := vacuumAction(did, word)
		if !ok || req.DID != "123" || req.SIID != tc.siid || req.AIID != tc.aiid || len(req.In) != 0 {
			t.Fatalf("unexpected %q action: %+v", tc.word, req)
		}
		if did, _ := vacuumCommandTarget(topic, []byte(tc.word), true); did != "" {
			t.Fatalf("accepted retained %q", tc.word)
		}
	}
	for _, word := range []string{"START", "start ", "resume", `{"action":"start"}`, "request-map", "fast_mapping"} {
		if did, _ := vacuumCommandTarget(topic, []byte(word), false); did != "" {
			t.Errorf("accepted %q", word)
		}
	}
	if did, _ := vacuumCommandTarget(vacuumCommandTopic("../x"), []byte("start"), false); did != "" {
		t.Error("accepted invalid DID")
	}
}

func TestVacuumCommandDiscovery(t *testing.T) {
	for _, model := range []string{v50Model, "mova.vacuum.other", "mova.mower.other"} {
		found := false
		for _, p := range movaDiscovery(movaRobot{did: "123", model: model, kind: movaModelKind(model)}, "status", false) {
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
