package robotmap

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"slices"
	"testing"
)

func TestValetudoSavedMap(t *testing.T) {
	frame, angle, err := DecodeActiveSavedMap(mapFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	frame.roomNames = mapRoomNames([]byte(`{"1":{"name":"S2l0Y2hlbg=="},"2":{"type":6,"index":1}}`))
	payload, segments, err := EncodeValetudo(frame, angle, LiveMap{})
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
