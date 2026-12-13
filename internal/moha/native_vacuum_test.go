package moha

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNativeVacuumTargets(t *testing.T) {
	for _, tc := range []struct {
		suffix, payload, word string
		rooms                 []int
		number                int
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
		topic := movaTopicPrefix + "123" + tc.suffix
		did, cmd := robotProfiles[v50Model].nativeVacuumTarget(topic, []byte(tc.payload), false)
		if cmd.word != tc.word || (did != "") != (tc.word != "") || !slices.Equal(cmd.rooms, tc.rooms) || (cmd.level+cmd.repeats) != tc.number {
			t.Errorf("%q: got %q %+v", tc.payload, did, cmd)
		}
		if did, _ := robotProfiles[v50Model].nativeVacuumTarget(topic, []byte(tc.payload), true); did != "" {
			t.Errorf("accepted retained %q", tc.payload)
		}
	}
}

func TestLocalizedCleanUsesMatchingMapAndRobotSettings(t *testing.T) {
	hash := strings.Repeat("a", 32)
	raw := json.RawMessage(`[{"siid":6,"piid":8,"did":"123","code":0,"value":"{\"md5\":\"` + hash + `\"}"},{"siid":4,"piid":4,"value":3,"code":0},{"siid":28,"piid":1,"value":27,"code":0}]`)
	cmd := nativeVacuumCommand{word: vacuumCleanSegment, rooms: []int{1, 4}, repeats: 2}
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
	cached.frame = savedMapFrame{id: 9, width: 12, height: 8, gridMM: 50, left: -600, top: -400}
	idle := "idle"
	state := nativeVacuumState{State: &idle}
	live := liveMapState{pose: mapPose{mapID: 9, x: -450, y: -300, heading: 10, valid: true}, poseAt: now}
	spot := nativeVacuumCommand{word: vacuumSpot}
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
	const did = "123"
	var s nativeVacuumState
	if !s.setRooms(map[string]string{"1": "Room 1"}) || s.publication(did).payload != `{"state":null,"segments":{"1":"Room 1"}}` {
		t.Fatal("room metadata should not invent a state")
	}
	s.observe(did, publication{movaStateTopic(did, "suction_code"), "2", true})
	s.observe(did, publication{movaStateTopic(did, "vacuum"), `{"state":"cleaning"}`, true})
	if got := s.publication(did).payload; got != `{"state":"cleaning","fan_speed":"strong","segments":{"1":"Room 1"}}` {
		t.Fatal(got)
	}
	if !s.setRooms(nil) || s.publication(did).payload != `{"state":"cleaning","fan_speed":"strong","segments":{}}` {
		t.Fatal("stale rooms were not cleared")
	}
}
