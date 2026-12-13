package moha

import (
	"slices"
	"testing"
)

func TestInitialVacuumUpdates(t *testing.T) {
	const did = "123"
	got := initialVacuumUpdates(movaRobot{did: did}, []byte(`[
		{"siid":2,"piid":1,"value":6,"code":0},
		{"siid":2,"piid":2,"value":0,"code":0},
		{"siid":3,"piid":1,"did":"123","value":82,"code":0},
		{"siid":3,"piid":2,"value":3,"code":0},
		{"siid":4,"piid":7,"value":2,"code":0},
		{"siid":4,"piid":25,"value":1,"code":0},
		{"siid":3,"piid":1,"did":456,"value":60,"code":0},
		{"siid":3,"piid":1,"value":"82","code":0},
		{"siid":3,"piid":1,"value":80},
		{"siid":3,"piid":1,"value":80,"code":-1},
		{"siid":3,"piid":2,"value":99,"code":0},
		{"siid":99,"piid":22,"value":39,"code":0}
	]`))
	want := []publication{
		{movaStateTopic(did, "vacuum"), `{"state":"docked"}`, true},
		{movaStateTopic(did, "fault_code"), "0", true},
		{movaStateTopic(did, "battery"), "82", true},
		{movaStateTopic(did, "charging_status"), "charging_completed", true},
		{movaStateTopic(did, "task_status_code"), "2", true},
		{movaStateTopic(did, "dock_status"), "washing", true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("initialVacuumUpdates = %+v, want %+v", got, want)
	}
}
