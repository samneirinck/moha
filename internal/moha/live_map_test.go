package moha

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProjectMapPose(t *testing.T) {
	f := savedMapFrame{id: 9, width: 12, height: 8, gridMM: 50, left: -600, top: -400}
	p := mapPose{mapID: 9, x: -450, y: -300, heading: 10, valid: true}
	for _, tc := range []struct {
		rotation int
		point    [2]int
		heading  int
	}{
		{0, [2]int{15, 30}, 80}, {90, [2]int{30, 45}, 350}, {180, [2]int{45, 10}, 260}, {270, [2]int{10, 15}, 170},
	} {
		got, ok := projectMapPose(f, tc.rotation, p)
		if !ok || got.Points != tc.point || got.Meta["angle"] != tc.heading {
			t.Errorf("rotation %d: %+v (%t)", tc.rotation, got, ok)
		}
	}
	p.mapID = 8
	if _, ok := projectMapPose(f, 0, p); ok {
		t.Fatal("displayed pose from another map")
	}
	p.mapID, p.x = 9, 999
	if _, ok := projectMapPose(f, 0, p); ok {
		t.Fatal("displayed out-of-bounds pose")
	}
}

func TestWatcherPublishesAndExpiresLivePosition(t *testing.T) {
	dir := t.TempDir()
	r := movaRobot{did: "123", model: v50Model, kind: "vacuum"}
	if err := os.Mkdir(filepath.Join(dir, r.did), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, r.did, "9"), mapFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	w := savedMapWatcher{dir: dir, valetudo: true, skipPNG: true, seen: make(map[string]os.FileInfo)}
	pubs := w.scan(r, "available")
	if len(pubs) != 4 || pubs[0].payload != "" || pubs[1].payload != "" {
		t.Fatal("old PNG should be cleared in Valetudo-only mode")
	}
	now := time.Now()
	// Live V50 P frames can omit the entire pixel grid and name the saved map
	// only in curid. Modeling this as an I frame hid the regression.
	blob := frameFixtureOfType(t, 'P', 44, 0, 0, nil, `{"curid":"9","origin":[0,0],"fsm":1}`)
	params, _ := json.Marshal([]map[string]any{{"siid": 6, "piid": 1, "did": r.did, "value": blob}})
	w.observeMapPush(movaTraffic{robot: r, method: "properties_changed", params: params}, now)
	getEntities := func(pubs []publication) []valetudoRobotPoint {
		t.Helper()
		if len(pubs) != 1 || !strings.HasSuffix(pubs[0].topic, "/MapData/map-data") {
			t.Fatalf("unexpected publications: %d", len(pubs))
		}
		z, err := zlib.NewReader(bytes.NewBufferString(pubs[0].payload))
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		var result struct{ Entities []valetudoRobotPoint }
		if err := json.NewDecoder(z).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.Entities
	}
	points := getEntities(w.refreshValetudoPose(r.did, now))
	if len(points) != 1 || points[0].Class != "PointMapEntity" || points[0].Type != "robot_position" {
		t.Fatalf("missing robot: %+v", points)
	}
	if len(w.refreshValetudoPose(r.did, now)) != 0 {
		t.Fatal("unchanged pose republished")
	}
	if points := getEntities(w.refreshValetudoPose(r.did, now.Add(liveMapPoseTTL))); len(points) != 0 {
		t.Fatal("stale pose still visible")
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
