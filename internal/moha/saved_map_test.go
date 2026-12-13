package moha

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"moha/internal/robotmap"
)

func frameFixture(t *testing.T, id, width, height uint16, pixels []byte, tail string) string {
	t.Helper()
	return frameFixtureOfType(t, 'I', id, width, height, pixels, tail)
}

func frameFixtureOfType(t *testing.T, kind byte, id, width, height uint16, pixels []byte, tail string) string {
	t.Helper()
	var b [27]byte
	binary.LittleEndian.PutUint16(b[:2], id)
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

func TestSavedMapWatcher(t *testing.T) {
	root := t.TempDir()
	s := savedMapWatcher{dir: root, seen: make(map[string]os.FileInfo)}
	r := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	if got := s.scan(r, "available"); len(got) != 2 || got[0].payload != "" {
		t.Fatalf("missing-file cleanup: %+v", got)
	}
	if got := s.scan(r, "available"); len(got) != 0 {
		t.Fatal("unchanged missing file")
	}
	dir := filepath.Join(root, r.robotID)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "9")
	if err := os.WriteFile(path, mapFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	got := s.scan(r, "available")
	if len(got) != 2 || got[0].topic != savedMapConfigTopic(r.robotID) || got[1].topic != savedMapImageTopic(r.robotID) || !got[1].retained {
		t.Fatal("missing discovery or image")
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(got[0].payload), &cfg); err != nil || cfg["image_topic"] != got[1].topic || cfg["content_type"] != "image/png" || cfg["image_encoding"] != "raw" {
		t.Fatalf("invalid MQTT image config: %v (%v)", cfg, err)
	}
	if _, err := png.Decode(bytes.NewBufferString(got[1].payload)); err != nil {
		t.Fatal(err)
	}
	if len(s.scan(r, "available")) != 0 {
		t.Fatal("unchanged image republished")
	}
	if len(s.scan(robotIdentity{robotID: r.robotID, model: "mova.mower.x"}, "available")) != 0 {
		t.Fatal("published map for mower")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := s.scan(r, "available"); len(got) != 2 || got[1].payload != "" {
		t.Fatal("missing map was not cleared")
	}
}

func TestSavedMapLocalSample(t *testing.T) {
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
	frame, angle, err := robotmap.DecodeActiveSavedMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	data, err := robotmap.EncodePNG(frame, angle)
	if err != nil {
		t.Fatal(err)
	}
	infoPNG, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rendered %dx%d PNG (%d bytes)", infoPNG.Width, infoPNG.Height, len(data))
}
