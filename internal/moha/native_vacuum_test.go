package moha

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"moha/internal/robotmap"
)

func TestNativeVacuumTargets(t *testing.T) {
	for _, tc := range []struct {
		suffix, payload, commandName string
		rooms                        []int
		number                       int
	}{
		{vacuumFanSuffix, "turbo", vacuumFan, nil, 3},
		{vacuumFanSuffix, "4", "", nil, 0},
		{vacuumSegmentsSuffix, `["1","4"]`, vacuumCleanSegment, []int{1, 4}, 1},
		{vacuumSegmentsSuffix, `["1",1]`, "", nil, 0},
		{vacuumSegmentsSuffix, `["70"]`, "", nil, 0},
		{vacuumSegmentsSuffix, `[null]`, "", nil, 0},
		{vacuumCustomSuffix, `{"command":"clean_segment","segments":[1],"repeats":2}`, vacuumCleanSegment, []int{1}, 2},
		{vacuumCustomSuffix, `{"command":"clean_segment","segments":[1],"repeats":4}`, "", nil, 0},
		{vacuumCustomSuffix, `{"command":"clean_segment","segments":[1],"siid":6}`, "", nil, 0},
		{vacuumCustomSuffix, `{"command":"request_map"}`, vacuumRequestMap, nil, 0},
		{vacuumCustomSuffix, `{"command":"request_map"} {}`, "", nil, 0},
		{vacuumCustomSuffix, `request_map`, vacuumRequestMap, nil, 0},
		{vacuumCustomSuffix, `delete_map`, "", nil, 0},
	} {
		topic := robotTopicPrefix + "123" + tc.suffix
		robotID, cmd := robotProfiles[v50Model].parseVacuumControlCommand(topic, []byte(tc.payload), false)
		if cmd.commandName != tc.commandName || (robotID != "") != (tc.commandName != "") || !slices.Equal(cmd.rooms, tc.rooms) || (cmd.level+cmd.repeats) != tc.number {
			t.Errorf("%q: got %q %+v", tc.payload, robotID, cmd)
		}
		if robotID, _ := robotProfiles[v50Model].parseVacuumControlCommand(topic, []byte(tc.payload), true); robotID != "" {
			t.Errorf("accepted retained %q", tc.payload)
		}
	}
}

func TestLocalizedCleanUsesMatchingMapAndRobotSettings(t *testing.T) {
	hash := strings.Repeat("a", 32)
	raw := json.RawMessage(`[{"siid":6,"piid":8,"did":"123","code":0,"value":"{\"md5\":\"` + hash + `\"}"},{"siid":4,"piid":4,"value":3,"code":0},{"siid":28,"piid":1,"value":27,"code":0}]`)
	cmd := vacuumCommand{commandName: vacuumCleanSegment, rooms: []int{1, 4}, repeats: 2}
	cached := cachedSavedMap{md5: hash, rooms: map[string]string{"1": "Kitchen", "4": "Hall"}}
	if !cmd.bindRooms(cached) {
		t.Fatal("known rooms rejected")
	}
	req, err := localizedCleanRequest("123", cmd, raw)
	if err != nil || req.SIID != 4 || req.AIID != 1 || !slices.Equal(req.In, []actionInput{{PIID: 1, Value: 18}, {PIID: 10, Value: `{"selects":[[1,2,3,3,1],[4,2,3,3,1]]}`}}) {
		t.Fatalf("room request: %+v (%v)", req, err)
	}
	if _, err := localizedCleanRequest("124", cmd, raw); err == nil || !strings.Contains(err.Error(), "did not return") {
		t.Fatalf("expected missing checksum for foreign map metadata, got %v", err)
	}
	cmd.mapMD5 = strings.Repeat("b", 32)
	if _, err := localizedCleanRequest("123", cmd, raw); err == nil || !strings.Contains(err.Error(), hash) || !strings.Contains(err.Error(), cmd.mapMD5) {
		t.Fatalf("expected both checksums for stale local map, got %v", err)
	}
	cmd.rooms = []int{2}
	if cmd.bindRooms(cached) {
		t.Fatal("accepted an unknown room")
	}

	now := time.Now()
	blob := frameFixture(t, 9, 12, 8, make([]byte, 12*8), `{"origin":[-600,-400]}`)
	cached.frame, cached.angle, err = robotmap.DecodeActiveSavedMap([]byte(`{"mapstr":[{"map":"` + blob + `"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	idle := "idle"
	state := vacuumEntityState{State: &idle}
	live := liveMapState{frame: robotmap.LiveMap{Pose: robotmap.Pose{MapID: 9, X: -450, Y: -300, Heading: 10, Valid: true}}, frameAt: now}
	spot := vacuumCommand{commandName: vacuumSpot}
	if !spot.bindSpot(cached, &state, &live, now) {
		t.Fatal("fresh on-map pose rejected")
	}
	req, err = localizedCleanRequest("123", spot, raw)
	if err != nil || req.SIID != 4 || req.AIID != 1 || !slices.Equal(req.In, []actionInput{{PIID: 1, Value: 20}, {PIID: 10, Value: `{"points":[[-450,-300,1,3,3]]}`}}) {
		t.Fatalf("spot request: %+v (%v)", req, err)
	}
	if spot.bindSpot(cached, &state, &live, now.Add(time.Minute)) {
		t.Fatal("accepted old spot position")
	}
	idle = "docked"
	if spot.bindSpot(cached, &state, &live, now) {
		t.Fatal("accepted docked spot position")
	}
}

func TestMapReferenceChecksum(t *testing.T) {
	hash := strings.Repeat("a", 32)
	if got := mapReferenceMD5(json.RawMessage(`{"md5":"` + strings.ToUpper(hash) + `"}`)); got != hash {
		t.Fatalf("object checksum: %q", got)
	}
	if got := mapReferenceMD5(json.RawMessage(`{"md5":"` + strings.Repeat("z", 32) + `"}`)); got != "" {
		t.Fatalf("accepted invalid checksum %q", got)
	}
}

func TestNativeVacuumStateMergesPartialUpdates(t *testing.T) {
	const robotID = "123"
	var s vacuumEntityState
	if !s.setRooms(map[string]string{"1": "Room 1"}) || s.publication(robotID).payload != `{"state":null,"segments":{"1":"Room 1"}}` {
		t.Fatal("room metadata should not invent a state")
	}
	s.observe(robotID, publication{robotStateTopic(robotID, "suction_code"), "2", true})
	s.observe(robotID, publication{robotStateTopic(robotID, "vacuum"), `{"state":"cleaning"}`, true})
	if got := s.publication(robotID).payload; got != `{"state":"cleaning","fan_speed":"strong","segments":{"1":"Room 1"}}` {
		t.Fatal(got)
	}
	if !s.setRooms(nil) || s.publication(robotID).payload != `{"state":"cleaning","fan_speed":"strong","segments":{}}` {
		t.Fatal("stale rooms were not cleared")
	}
}
