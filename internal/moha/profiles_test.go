package moha

import (
	"slices"
	"strings"
	"testing"
)

func TestSensorOnlyProfile(t *testing.T) {
	r := robotIdentity{robotID: "123", model: "dreame.vacuum.test", kind: "vacuum"}
	robotProfiles[r.model] = robotProfile{sensors: []scalarSensor{{42, 1, "test_hours", "Test hours", "h"}}}
	t.Cleanup(func() { delete(robotProfiles, r.model) })

	if !slices.Equal(startupPropertyKeys(r), append(slices.Clone(baseVacuumPropertyKeys), propertyKey{42, 1})) {
		t.Fatalf("unexpected property reads: %v", startupPropertyKeys(r))
	}
	updates := propertyReadStateUpdates(r, []byte(`[{"siid":42,"piid":1,"value":9,"code":0}]`))
	if !slices.Equal(updates, []publication{{"moha/mova/123/test_hours", "9", true}}) {
		t.Fatalf("unexpected updates: %v", updates)
	}
	found := false
	for _, msg := range homeAssistantDiscovery(r, "availability", true) {
		if strings.HasSuffix(msg.topic, "/test_hours/config") {
			found = true
		}
		if strings.Contains(msg.payload, `"command_topic"`) && !strings.HasSuffix(msg.topic, "/find_robot/config") || msg.topic == valetudoStateTopic(r.robotID) {
			t.Errorf("unexpected discovery: %s", msg.topic)
		}
	}
	if !found {
		t.Error("missing sensor discovery")
	}

	registry := robotRegistry{robots: map[string]robotIdentity{r.robotID: r, "456": {robotID: "456", model: v50Model, kind: "vacuum"}}}
	for suffix, payload := range map[string]string{
		vacuumCommandSuffix: vacuumStart, vacuumFanSuffix: "quiet", vacuumCustomSuffix: vacuumRequestMap,
		cleaningModeSuffix: "Mop", "/settings/child_lock/set": "ON",
	} {
		for _, robotID := range []string{r.robotID, "456", "789"} {
			topic := robotTopicPrefix + robotID + suffix
			got, _ := registry.vacuumTarget(topic, []byte(payload), false)
			if (got != "") != (robotID == "456") {
				t.Errorf("%s routed to %q", topic, got)
			}
		}
	}
}

func TestProfileProperties(t *testing.T) {
	for model, p := range robotProfiles {
		keys := make(map[propertyKey]bool)
		for _, k := range startupPropertyKeys(robotIdentity{model: model}) {
			if keys[k] {
				t.Errorf("%s: conflicting property %v", model, k)
			}
			keys[k] = true
		}
		for _, required := range []struct {
			enabled bool
			sensor  scalarSensor
		}{
			{p.vacuumEntityControls, scalarSensor{siid: 4, piid: 4, key: "suction_code"}},
			{p.speakerVolume, scalarSensor{siid: 7, piid: 1, key: "volume"}},
		} {
			want := required.sensor
			if required.enabled && !slices.ContainsFunc(p.sensors, func(s scalarSensor) bool {
				return s.key == want.key && s.siid == want.siid && s.piid == want.piid
			}) {
				t.Errorf("%s: missing readback sensor %s", model, want.key)
			}
		}
	}
}
