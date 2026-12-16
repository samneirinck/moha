package robotmap

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"testing"
)

func frameFixture(t *testing.T, id, width, height uint16, pixels []byte, tail string) string {
	t.Helper()
	return frameFixtureOfType(t, 'I', id, width, height, pixels, tail)
}

func frameFixtureOfType(t *testing.T, kind byte, id, width, height uint16, pixels []byte, tail string) string {
	t.Helper()
	return frameFixtureWithSequence(t, kind, id, 0, width, height, pixels, tail)
}

func frameFixtureWithSequence(t *testing.T, kind byte, id, sequence, width, height uint16, pixels []byte, tail string) string {
	t.Helper()
	var b [mapFrameHeader]byte
	binary.LittleEndian.PutUint16(b[:2], id)
	binary.LittleEndian.PutUint16(b[2:4], sequence)
	b[4] = kind
	binary.LittleEndian.PutUint16(b[17:19], 50)
	binary.LittleEndian.PutUint16(b[19:21], width)
	binary.LittleEndian.PutUint16(b[21:23], height)
	var dst bytes.Buffer
	z := zlib.NewWriter(&dst)
	for _, p := range [][]byte{b[:], pixels, []byte(tail)} {
		if _, err := z.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(dst.Bytes())
}

func mapFixture(t *testing.T) []byte {
	t.Helper()
	other := frameFixture(t, 8, 2, 1, []byte{1, 1}, `{}`)
	selected := frameFixture(t, 9, 3, 2, []byte{1, 0, 131, 2, 3, 4}, `{}`)
	data, err := json.Marshal(map[string]any{"curr_id": "9", "mapstr": []map[string]any{{"id": 9, "map": other}, {"id": 0, "map": selected, "angle": "90"}}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSavedMapPNG(t *testing.T) {
	frame, angle, err := DecodeActiveSavedMap(mapFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	data, err := EncodePNG(frame, angle)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 4 || img.Bounds().Dy() != 6 {
		t.Fatalf("unexpected rotated dimensions: %v", img.Bounds())
	}
	for _, pt := range []struct{ x, y, idx int }{{0, 0, 6}, {3, 0, 1}, {0, 5, 4}, {3, 5, 3}, {3, 2, 0}} {
		r, g, b, a := img.At(pt.x, pt.y).RGBA()
		rr, gg, bb, aa := savedMapPalette[pt.idx].RGBA()
		if r != rr || g != gg || b != bb || a != aa {
			t.Errorf("wrong pixel at %d,%d", pt.x, pt.y)
		}
	}
}

func TestSavedMapRejectsUnsupportedFrames(t *testing.T) {
	for _, tc := range []struct {
		frame   string
		wantErr bool
	}{
		{frameFixture(t, 9, 1, 1, []byte{252}, `{"fsm":1}`), false},
		{frameFixture(t, 9, 1, 1, []byte{33}, `{"cover":null}`), false},
		{frameFixture(t, 9, 65535, 65535, nil, `{}`), true},
		{frameFixture(t, 9, 2, 1, []byte{1}, ``), true},
		{"abc,key", true},
	} {
		if _, err := decodeSavedMapFrame(tc.frame); (err != nil) != tc.wantErr {
			t.Fatalf("decode error: %v", err)
		}
	}
	for _, tc := range []struct{ pixel, layout, want byte }{{252, 'B', 1}, {248, 'B', 2}, {244, 'B', 0}, {33, 'C', 1}, {31, 'C', 2}, {129, 'A', 1}} {
		if got := mapColorIndex(tc.pixel, tc.layout); got != tc.want {
			t.Errorf("pixel %d layout %c: %d want %d", tc.pixel, tc.layout, got, tc.want)
		}
	}
}
