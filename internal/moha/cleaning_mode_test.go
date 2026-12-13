package moha

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCleaningModePreservesPackedSettings(t *testing.T) {
	// 0xff012312 contains a high bit, plus unrelated settings in the upper bytes.
	const readback = `[{"siid":4,"piid":23,"code":0,"value":4278264594},
 {"siid":4,"piid":7,"code":0,"value":0},{"siid":4,"piid":26,"code":0,"value":false},
 {"siid":4,"piid":50,"code":0,"value":"[{\"k\":\"SmartHost\",\"v\":0}]"}]`
	const robotID = "123"
	topic := robotStateTopic(robotID, "cleaning_mode/set")
	for _, tc := range []struct {
		name string
		bits uint32
	}{{"Vacuum", 2}, {"Mop", 1}, {"Vacuum and mop", 0}, {"Mop after vacuuming", 3}} {
		target, cmd := robotProfiles[v50Model].parseVacuumControlCommand(topic, []byte(tc.name), false)
		if target != robotID || cmd.commandName != vacuumCleaningMode || cmd.level != int(tc.bits) {
			t.Fatalf("unexpected target %s: %+v", target, cmd)
		}
		packed, err := cleaningModeWrite(robotID, []byte(readback), cmd.level)
		if err != nil || packed != uint32(4278264594)&^3|tc.bits {
			t.Fatalf("%s: packed %x (%v)", tc.name, packed, err)
		}
		value, _ := json.Marshal(packed)
		update, ok := (robotIdentity{robotID: robotID, model: v50Model}).propertyUpdate(cleaningGroupKey, value)
		if !ok || update.payload != tc.name || update.topic != robotStateTopic(robotID, vacuumCleaningMode) {
			t.Fatalf("wrong confirmation for %s: %+v", tc.name, update)
		}
		if target, _ := robotProfiles[v50Model].parseVacuumControlCommand(topic, []byte(tc.name), true); target != "" {
			t.Fatal("accepted retained mode change")
		}
	}
	for _, edit := range [][2]string{
		{`"piid":23,"code":0`, `"piid":23,"code":-1`},
		{`"piid":7,"code":0,"value":0`, `"piid":7,"code":0,"value":2`},
		{`"value":false`, `"value":true`},
		{`\"v\":0`, `\"v\":1`},
		{`SmartHost`, `OtherSetting`},
	} {
		if _, err := cleaningModeWrite(robotID, []byte(strings.Replace(readback, edit[0], edit[1], 1)), 2); err == nil {
			t.Errorf("accepted unsafe settings when %s", edit[1])
		}
	}
}

func TestCleaningModeDiscovery(t *testing.T) {
	for _, p := range homeAssistantDiscovery(robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}, "availability", false) {
		if p.topic != "homeassistant/select/moha_mova_123/cleaning_mode/config" {
			continue
		}
		var cfg struct {
			Options    []string
			State      string `json:"state_topic"`
			Command    string `json:"command_topic"`
			Optimistic *bool
		}
		if err := json.Unmarshal([]byte(p.payload), &cfg); err != nil || !slices.Equal(cfg.Options, []string{"Vacuum and mop", "Mop", "Vacuum", "Mop after vacuuming"}) || cfg.State != "moha/mova/123/cleaning_mode" || cfg.Command != "moha/mova/123/cleaning_mode/set" || cfg.Optimistic == nil || *cfg.Optimistic {
			t.Fatalf("bad cleaning mode config: %+v (%v)", cfg, err)
		}
		return
	}
	t.Fatal("cleaning mode selector not discovered")
}
