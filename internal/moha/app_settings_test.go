package moha

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func testAppSetting(t *testing.T, key string) appSetting {
	t.Helper()
	for _, s := range v50AppSettings {
		if s.key == key {
			return s
		}
	}
	t.Fatalf("missing setting %s", key)
	return appSetting{}
}

func TestAppSettingCatalog(t *testing.T) {
	r := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	seen := make(map[propertyKey]bool)
	for _, s := range v50AppSettings {
		if seen[s.property] || !slices.Contains(startupPropertyKeys(r), s.property) {
			t.Errorf("duplicate or missing initial property for %s", s.key)
		}
		seen[s.property] = true
		component, cfg := s.discovery(r.robotID)
		payload := "ON"
		if len(s.options) > 0 {
			payload = s.options[0].label
		}
		topic := cfg["command_topic"].(string)
		robotID, cmd := robotProfiles[v50Model].parseVacuumControlCommand(topic, []byte(payload), false)
		if robotID != r.robotID || cmd.commandName != vacuumAppSetting || v50AppSettings[cmd.setting].key != s.key {
			t.Fatalf("bad route: %s %s %+v", component, robotID, cmd)
		}
		if robotID, _ := robotProfiles[v50Model].parseVacuumControlCommand(topic, []byte(payload), true); robotID != "" {
			t.Fatalf("accepted retained setting %s", s.key)
		}
	}
	for _, suffix := range []string{"multi_floor_map", "camera", "reset_map", "unknown"} {
		if robotID, _ := robotProfiles[v50Model].parseVacuumControlCommand("moha/mova/123/settings/"+suffix+"/set", []byte("ON"), false); robotID != "" {
			t.Fatalf("accepted unlisted setting %s", suffix)
		}
	}
}

func TestAppSettingUsesFreshValues(t *testing.T) {
	idle := `{"siid":4,"piid":7,"code":0,"value":0}`
	field := func(s appSetting, value string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`[%s,{"siid":%d,"piid":%d,"code":0,"value":%s}]`, idle, s.property.SIID, s.property.PIID, value))
	}
	child := testAppSetting(t, "child_lock")
	if got, err := appSettingValue(child, "123", field(child, "false"), 1); err != nil || got != true {
		t.Fatalf("boolean wire type lost: %v, %v", got, err)
	}
	if got, err := appSettingValue(child, "123", field(child, "0"), 1); err != nil || got != 1 {
		t.Fatalf("numeric wire type lost: %v, %v", got, err)
	}
	detergent := testAppSetting(t, "auto_add_detergent")
	if _, err := appSettingValue(detergent, "123", field(detergent, "2"), 1); err == nil {
		t.Fatal("overwrote a detergent alert state")
	}
	genius := testAppSetting(t, "cleangenius")
	if got, err := appSettingValue(genius, "123", field(genius, `"[{\"k\":\"SmartHost\",\"v\":1},{\"k\":\"Other\",\"v\":7}]"`), 0); err != nil || got != `{"k":"SmartHost","v":0}` {
		t.Fatalf("bad CleanGenius delta: %v %v", got, err)
	}
	wet := testAppSetting(t, "mop_wetness")
	wetRaw := `[{"siid":28,"piid":1,"code":0,"value":16},{"siid":4,"piid":7,"code":0,"value":0},{"siid":4,"piid":23,"code":0,"value":1},{"siid":4,"piid":26,"code":0,"value":0},{"siid":4,"piid":50,"code":0,"value":[{"k":"SmartHost","v":0}]}]`
	if got, err := appSettingValue(wet, "123", []byte(wetRaw), 27); err != nil || got != 27 {
		t.Fatalf("moisture change refused: %v %v", got, err)
	}
	for _, bad := range []string{strings.Replace(wetRaw, `"piid":23,"code":0,"value":1`, `"piid":23,"code":0,"value":2`, 1), strings.Replace(wetRaw, `"piid":7,"code":0,"value":0`, `"piid":7,"code":0,"value":1`, 1), strings.Replace(wetRaw, `"SmartHost","v":0`, `"SmartHost","v":2`, 1)} {
		if _, err := appSettingValue(wet, "123", []byte(bad), 27); err == nil {
			t.Fatal("expected guarded wetness write to refuse")
		}
	}
}

func TestDNDSettingsPreserveOtherPeriods(t *testing.T) {
	setting := testAppSetting(t, "dnd")
	fixture := `[{"siid":5,"piid":4,"code":0,"value":"[{\"id\":1,\"en\":false,\"st\":\"22:00\",\"et\":\"08:00\",\"wk\":127},{\"id\":2,\"en\":false,\"st\":\"10:00\",\"et\":\"12:00\",\"wk\":2}]"},{"siid":4,"piid":7,"code":0,"value":0}]`
	value, err := appSettingValue(setting, "123", json.RawMessage(fixture), 1)
	want := `[{"en":true,"et":"08:00","id":1,"st":"22:00","wk":127},{"en":false,"et":"12:00","id":2,"st":"10:00","wk":2}]`
	if err != nil || value != want {
		t.Fatalf("modified DND period: %v (%v)", value, err)
	}
}
