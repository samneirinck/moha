package moha

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVolumeTarget(t *testing.T) {
	topic := volumeCommandTopic("123")
	for _, tc := range []struct {
		topic, payload string
		retained       bool
		want           int
	}{
		{topic, "1", false, 1}, {topic, "100", false, 100}, {topic, "0", false, 0}, {topic, "101", false, 0}, {topic, "42.5", false, 0}, {topic, "NaN", false, 0}, {topic, "-1", false, 0}, {topic, "50", true, 0}, {volumeCommandTopic("bad"), "50", false, 0}, {topic + "/other", "50", false, 0},
	} {
		robotID, level := volumeTarget(tc.topic, []byte(tc.payload), tc.retained)
		if level != tc.want || (tc.want == 0) != (robotID == "") || (tc.want != 0 && robotID != "123") {
			t.Errorf("%+v: %s %d", tc, robotID, level)
		}
	}
}

func TestVolumeSliderDiscovery(t *testing.T) {
	for _, model := range []string{v50Model, "mova.vacuum.other", "mova.mower.other"} {
		found := false
		for _, p := range homeAssistantDiscovery(robotIdentity{robotID: "123", model: model, kind: robotKindFromModel(model)}, "availability", false) {
			if !strings.HasPrefix(p.topic, "homeassistant/number/") {
				continue
			}
			found = true
			var a map[string]any
			if err := json.Unmarshal([]byte(p.payload), &a); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]any{"state_topic": robotStateTopic("123", "volume"), "command_topic": volumeCommandTopic("123"), "mode": "slider", "min": float64(1), "max": float64(100), "step": float64(1), "optimistic": false, "retain": false} {
				if a[key] != want {
					t.Errorf("%s: %v, want %v", key, a[key], want)
				}
			}
		}
		if found != (model == v50Model) {
			t.Errorf("slider discovered for %s: %t", model, found)
		}
	}
}
