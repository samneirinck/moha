package moha

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestValetudoCameraRenderContract exercises the actual MQTT Vacuum Camera
// renderer without Home Assistant, a broker, or a real robot map.
func TestValetudoCameraRenderContract(t *testing.T) {
	python := os.Getenv("MOHA_TEST_CAMERA_PYTHON")
	if python == "" {
		t.Skip("set MOHA_TEST_CAMERA_PYTHON to run the upstream camera renderer")
	}
	script, err := filepath.Abs("testdata/render_valetudo_fixture.py")
	if err != nil {
		t.Fatal(err)
	}
	const robotID = "123"
	robot := robotIdentity{robotID: robotID, model: v50Model, kind: "vacuum"}
	const width, height = 80, 80
	pixels := make([]byte, width*height)
	for y := 10; y < 70; y++ {
		for x := 10; x < 70; x++ {
			switch {
			case x == 10 || x == 69 || y == 10 || y == 69:
				pixels[y*width+x] = 128 // Layout A wall.
			case x < 40:
				pixels[y*width+x] = 1
			default:
				pixels[y*width+x] = 2
			}
		}
	}
	frame := frameFixture(t, 9, width, height, pixels, `{"origin":[-1200,-1300],"charger":[750,750],"vw":{"rect":[[800,800,1000,1100]]}}`)
	for _, tc := range []struct {
		name, state string
		withTrail   bool
	}{
		{"docked without a robot marker", "docked", false},
		{"cleaning with a trail and obstacle", "cleaning", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, robotID), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, robotID, "9"), []byte(`{"mapstr":[{"map":"`+frame+`"}]}`), 0600); err != nil {
				t.Fatal(err)
			}
			watcher := savedMapWatcher{dir: dir, valetudo: true, skipPNG: true, seen: make(map[string]os.FileInfo)}
			now := time.Now()
			state := publication{robotStateTopic(robotID, "vacuum"), `{"state":"` + tc.state + `"}`, true}
			watcher.observeVacuumState(robot, state, now)
			if tc.withTrail {
				// The fixture's (0, 0) pose is inside the saved map.
				live := frameFixtureOfType(t, 'P', 44, 0, 0, nil, `{"curid":9,"tr":"l100,100L100,0L0,100","ai_obstacle":[[300,300]],"sa":[[1]]}`)
				if !watcher.liveFor(robotID).accept(live, now) {
					t.Fatal("live fixture was not accepted")
				}
			}
			mapTopic := "moha-map/123/MapData/map-data"
			var payload []byte
			for _, msg := range watcher.scan(robot, "available") {
				if msg.topic == mapTopic && msg.retained {
					payload = []byte(msg.payload)
				}
			}
			cameraState, ok := valetudoTelemetry(robotID, state)
			if len(payload) == 0 || !ok || cameraState.topic != "moha-map/123/StatusStateAttribute/status" {
				t.Fatal("camera map or status publication missing")
			}
			input, err := json.Marshal(struct {
				Map    []byte `json:"map"`
				Status string `json:"status"`
				Trail  bool   `json:"trail"`
			}{payload, cameraState.payload, tc.withTrail})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, python, script)
			cmd.Dir = dir
			cmd.Stdin = bytes.NewReader(input)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("upstream camera renderer failed: %v\n%s", err, output)
			}
		})
	}
}
