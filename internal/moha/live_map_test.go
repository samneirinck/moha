package moha

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"moha/internal/robotmap"
)

func TestWatcherPublishesAndExpiresLiveOverlays(t *testing.T) {
	dir := t.TempDir()
	r := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	if err := os.Mkdir(filepath.Join(dir, r.robotID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, r.robotID, "9"), mapFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	w := savedMapWatcher{dir: dir, valetudo: true, skipPNG: true, seen: make(map[string]os.FileInfo)}
	pubs := w.scan(r, "available")
	if len(pubs) != 4 || pubs[0].payload != "" || pubs[1].payload != "" {
		t.Fatal("old PNG should be cleared in Valetudo-only mode")
	}
	if pubs[2].topic != "moha-map/123/MapData/segments" || pubs[3].topic != "moha-map/123/MapData/map-data" {
		t.Fatal("segments and map must use the same camera base")
	}
	now := time.Now()
	// Live V50 P frames can omit the entire pixel grid and name the saved map
	// only in curid. Modeling this as an I frame hid the regression.
	blob := frameFixtureOfType(t, 'P', 44, 0, 0, nil, `{"curid":"9","origin":[0,0],"fsm":1,"ai_obstacle":[["25","25"]],"tr":"l25,25L25,0"}`)
	params, _ := json.Marshal([]map[string]any{{"siid": 6, "piid": 1, "did": r.robotID, "value": blob}})
	w.observeMapPush(robotMessage{robot: r, method: "properties_changed", params: params}, now)
	type robotPoint struct {
		Class string `json:"__class"`
		Type  string `json:"type"`
	}
	getEntities := func(pubs []publication) []robotPoint {
		t.Helper()
		if len(pubs) != 1 || pubs[0].topic != "moha-map/123/MapData/map-data" {
			t.Fatalf("unexpected publications: %d", len(pubs))
		}
		z, err := zlib.NewReader(bytes.NewBufferString(pubs[0].payload))
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		var result struct{ Entities []robotPoint }
		if err := json.NewDecoder(z).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.Entities
	}
	points := getEntities(w.refreshValetudoLiveMap(r.robotID, now))
	if len(points) != 3 || points[0].Type != "obstacle" || points[1].Type != "path" || points[2].Class != "PointMapEntity" || points[2].Type != "robot_position" {
		t.Fatalf("missing live map overlays: %+v", points)
	}
	if len(w.refreshValetudoLiveMap(r.robotID, now)) != 0 {
		t.Fatal("unchanged pose republished")
	}
	if points := getEntities(w.refreshValetudoLiveMap(r.robotID, now.Add(liveMapTTL))); len(points) != 0 {
		t.Fatal("stale overlays still visible")
	}
	next := frameFixtureOfType(t, 'P', 44, 0, 0, nil, `{"curid":"9"}`)
	live := w.liveFor(r.robotID)
	live.accept(next, now.Add(liveMapTTL+time.Second))
	if points := getEntities(w.refreshValetudoLiveMap(r.robotID, now.Add(liveMapTTL+time.Second))); len(points) != 2 || points[0].Type != "path" {
		t.Fatalf("fresh pose-only frame did not restore the run's trail: %+v", points)
	}
	w.observeVacuumState(r, publication{robotStateTopic(r.robotID, "vacuum"), `{"state":"docked"}`, true}, now.Add(liveMapTTL+2*time.Second))
	if points := getEntities(w.refreshValetudoLiveMap(r.robotID, now.Add(liveMapTTL+2*time.Second))); len(points) != 0 {
		t.Fatal("docking did not clear the live trail")
	}
}

func TestLiveMapPollingWaitsForPushesAndInFlightRequests(t *testing.T) {
	now := time.Now()
	live := liveMapState{}
	if live.beginPoll(now) {
		t.Fatal("polled while idle")
	}
	live.active = true
	live.frame.Pose, live.frameAt = robotmap.Pose{Valid: true}, now
	if live.beginPoll(now) {
		t.Fatal("polled with a recent pose push")
	}
	now = now.Add(liveMapPollInterval)
	if !live.beginPoll(now) || live.beginPoll(now.Add(liveMapPollInterval)) {
		t.Fatal("expected exactly one poll while a request is in flight")
	}
	live.polling = false
	if live.beginPoll(now.Add(time.Second)) {
		t.Fatal("polled before cooldown elapsed")
	}
}

func TestLiveMapRejectsReplyOlderThanDockedState(t *testing.T) {
	now := time.Now()
	robot := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	watcher := savedMapWatcher{dir: t.TempDir()}
	live := watcher.liveFor(robot.robotID)
	docked := publication{robotStateTopic(robot.robotID, "vacuum"), `{"state":"docked"}`, true}
	watcher.observeVacuumState(robot, docked, now.Add(time.Second))
	if live.canApplyReply(now) || !live.canApplyReply(now.Add(2*time.Second)) {
		t.Fatal("dock transition should invalidate older replies but allow new requests")
	}
}

func TestLiveMapObjectNameValidation(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"ali_dreame//123/0", "0"}, {"ali_dreame/account/123/7", "7"},
		{"ali_dreame//123/9", ""}, {"ali_dreame//124/0", ""}, {"../ali_dreame//123/0", ""},
	} {
		if got := liveMapSlot("123", tc.name); got != tc.want {
			t.Errorf("object %q: %q, want %q", tc.name, got, tc.want)
		}
	}
}
