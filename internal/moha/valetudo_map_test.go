package moha

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestValetudoSavedMap(t *testing.T) {
	frame, angle, err := decodeActiveSavedMap(mapFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	frame.roomNames = mapRoomNames([]byte(`{"1":{"name":"S2l0Y2hlbg=="},"2":{"type":6,"index":1}}`))
	payload, segments, err := encodeValetudoMap(frame, angle)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Class     string `json:"__class"`
		Size      map[string]int
		PixelSize int
		Layers    []valetudoLayer
		Entities  []any
		MetaData  struct{ Version, TotalLayerArea int }
	}
	zr, err := zlib.NewReader(bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if err := json.NewDecoder(zr).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Class != "ValetudoMap" || got.Size["x"] != 10 || got.Size["y"] != 15 || got.PixelSize != 5 || got.MetaData.Version != 2 || got.MetaData.TotalLayerArea != 125 || got.Entities == nil {
		t.Fatalf("bad Valetudo header: %+v", got)
	}
	if string(segments) != `{"1":"Kitchen","2":"Bathroom 2","3":"Room 3","4":"Room 4"}` {
		t.Fatalf("bad segment names: %s", segments)
	}
	if len(got.Layers) != 5 || got.Layers[0].Meta.SegmentID != "1" || !slices.Equal(got.Layers[0].Runs, []int{1, 2, 1}) || got.Layers[4].Type != "wall" {
		t.Fatalf("bad layers: %+v", got.Layers)
	}
}

func TestValetudoDiscoveryUsesVacuumBase(t *testing.T) {
	robot := movaRobot{did: "123", model: v50Model, kind: "vacuum"}
	for _, msg := range movaDiscovery(robot, "moha/ha/availability", true) {
		if msg.topic != "homeassistant/vacuum/moha_mova_123/vacuum/config" {
			continue
		}
		var cfg struct {
			State        string `json:"state_topic"`
			Mode         string `json:"availability_mode"`
			Availability []struct{ Topic string }
			Command      string         `json:"command_topic"`
			Device       map[string]any `json:"device"`
		}
		if err := json.Unmarshal([]byte(msg.payload), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.State != "moha/mova/123/vacuum" || len(cfg.Availability) != 2 || cfg.Availability[0].Topic != "moha/mova/123/$state" || cfg.Availability[1].Topic != "moha/ha/availability" || cfg.Mode != "all" || cfg.Command != vacuumCommandTopic(robot.did) || cfg.Device["sw_version"] != "Valetudo-compatible map adapter (Moha)" || cfg.Device["manufacturer"] != "MOVA" {
			t.Fatalf("bad discovery: %+v", cfg)
		}
		return
	}
	t.Fatal("vacuum not discovered")
}

func TestValetudoSavedMapLocalSample(t *testing.T) {
	path := os.Getenv("MOHA_TEST_SAVED_MAP")
	if path == "" {
		t.Skip("no optional local saved-map file")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := readSavedMapFile(path, info)
	if err != nil {
		t.Fatal(err)
	}
	f, angle, err := decodeActiveSavedMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	payload, _, err := encodeValetudoMap(f, angle)
	if err != nil {
		t.Fatal(err)
	}
	if output := os.Getenv("MOHA_TEST_VALETUDO_OUTPUT"); output != "" {
		if err := os.WriteFile(output, payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("encoded %d-byte Valetudo map", len(payload))
}
