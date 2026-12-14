package moha

import (
	"slices"
	"testing"
)

func TestStartupReadsKeepNewerUpdates(t *testing.T) {
	reads := make(startupReads)
	vacuum := robotIdentity{robotID: "123", kind: "vacuum"}
	other := robotIdentity{robotID: "456", kind: "vacuum"}
	if !reads.begin(vacuum) || !reads.begin(other) || reads.begin(vacuum) ||
		reads.begin(robotIdentity{robotID: "789", kind: "mower"}) {
		t.Fatal("only one startup read per vacuum should be scheduled")
	}
	battery := publication{robotStateTopic(vacuum.robotID, "battery"), "80", true}
	firmware := publication{robotStateTopic(vacuum.robotID, "firmware"), "1.2.3", true}
	otherBattery := publication{robotStateTopic(other.robotID, "battery"), "82", true}
	reads.recordUpdate(vacuum.robotID, battery.topic)
	if got := reads.finish(startupPropertyRead{vacuum.robotID, []publication{battery, firmware}}); !slices.Equal(got, []publication{firmware}) {
		t.Fatalf("snapshot published stale or missing values: %+v", got)
	}
	if got := reads.finish(startupPropertyRead{other.robotID, []publication{otherBattery}}); !slices.Equal(got, []publication{otherBattery}) {
		t.Fatalf("first robot's update affected a second robot: %+v", got)
	}
	if reads.begin(vacuum) || len(reads.finish(startupPropertyRead{vacuum.robotID, []publication{battery}})) != 0 {
		t.Fatal("completed read accepted a duplicate")
	}
}

func TestPropertyReadStateUpdates(t *testing.T) {
	const robotID = "123"
	got := propertyReadStateUpdates(robotIdentity{robotID: robotID}, []byte(`[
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
		{robotStateTopic(robotID, "vacuum"), `{"state":"docked"}`, true},
		{robotStateTopic(robotID, "fault_code"), "0", true},
		{robotStateTopic(robotID, "battery"), "82", true},
		{robotStateTopic(robotID, "charging_status"), "charging_completed", true},
		{robotStateTopic(robotID, "task_status_code"), "2", true},
		{robotStateTopic(robotID, "dock_status"), "washing", true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("propertyReadStateUpdates = %+v, want %+v", got, want)
	}
}
