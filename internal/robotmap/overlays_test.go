package robotmap

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"slices"
	"testing"
)

func TestValetudoExportsSavedAndLiveOverlays(t *testing.T) {
	saved := frameFixture(t, 7, 4, 4, bytes.Repeat([]byte{1}, 16), `{
		"charger":[75,75],
		"seg_inf":{"1":{"material":1,"direction":0}},
		"vw":{"rect":[[100,100,50,50,0,0],[null,0,100,100],[-450,0,-300,100]],
		      "mop":[[75,75,125,125]],"line":[[150,50,150,150]],
		      "addcpt":[[50,50,75,75]]},
		"vws":{"vwsl":[[125,50,125,150,1]]}
	}`)
	frame, err := decodeSavedMapFrame(saved)
	if err != nil {
		t.Fatal(err)
	}
	live, err := DecodeLiveMap(frameFixtureOfType(t, 'P', 99, 0, 0, nil, `{
		"curid":7, "sa":[[1]], "da2":{"areas":[[50,125,75,150]]},
		"ai_obstacle":[["75.0","100.0","1","0","not-exported"]],
		"tr":"l50,50L50,0L0,50"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	payload, segments, err := EncodeValetudo(frame, 90, live)
	if err != nil {
		t.Fatal(err)
	}
	if string(segments) != `{"1":"Room 1"}` {
		t.Fatalf("unexpected segments: %s", segments)
	}
	check := func(payload []byte) (map[string][][]int, []valetudoLayer) {
		t.Helper()
		if bytes.Contains(payload, []byte("not-exported")) {
			t.Fatal("unexpected obstacle metadata")
		}
		z, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		var value struct {
			Layers   []valetudoLayer
			Entities []struct {
				Type   string
				Points []int
				Meta   map[string]any `json:"metaData"`
			}
		}
		if err := json.NewDecoder(z).Decode(&value); err != nil {
			t.Fatal(err)
		}
		out := make(map[string][][]int)
		for _, entity := range value.Entities {
			out[entity.Type] = append(out[entity.Type], entity.Points)
			if entity.Type == "obstacle" && (len(entity.Meta) != 1 || entity.Meta["label"] != "Obstacle") {
				t.Fatal("camera obstacle should not include an ID or image reference")
			}
		}
		return out, value.Layers
	}
	entities, layers := check(payload)
	for _, kind := range []string{"charger_location", "no_go_area", "no_mop_area", "virtual_wall", "carpet", "active_zone", "obstacle", "path", "robot_position"} {
		if len(entities[kind]) != 1 {
			t.Errorf("%s: got %d entities; want one", kind, len(entities[kind]))
		}
	}
	if got := entities["no_go_area"]; len(got) == 1 && !slices.Equal(got[0], []int{15, 15, 15, 10, 10, 10, 10, 15}) {
		t.Errorf("no-go polygon rotated incorrectly: %v", got)
	}
	if layers[0].Meta.Material != "wood_vertical" || layers[0].Meta.Active != 1 {
		t.Errorf("wrong segment metadata: %+v", layers[0].Meta)
	}
	live.Pose.MapID = 8
	payload, _, err = EncodeValetudo(frame, 90, live)
	if err != nil {
		t.Fatal(err)
	}
	entities, layers = check(payload)
	for _, kind := range []string{"active_zone", "obstacle", "path", "robot_position"} {
		if len(entities[kind]) != 0 {
			t.Errorf("another floor leaked %s", kind)
		}
	}
	if layers[0].Meta.Active != 0 || len(entities["no_go_area"]) != 1 {
		t.Fatal("another floor changed saved overlays")
	}
}

func TestLivePathNeedsAbsoluteAnchor(t *testing.T) {
	for _, raw := range []string{"L1,2L3,4", "l1,2L3,4garbage", "l1,2L300000,4"} {
		if got := readLivePaths(raw); len(got) != 0 {
			t.Errorf("invalid path accepted: %s", raw)
		}
	}
}
