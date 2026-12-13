package moha

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestRobotCapture(t *testing.T) {
	for _, mode := range []string{"", "unknown", "all", "off"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			c, err := startCapture(dir, mode)
			if err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			l := unknownLog{logger: slog.New(slog.NewTextHandler(&logs, nil))}
			topic := "/status/123/private-account/mova.vacuum.r2582a/eu/"
			known := []byte(`{"data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":92}]}}`)
			mixed := []byte(`{"data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":91},{"siid":90,"piid":1,"value":"private-text"},{"siid":90,"piid":2,"value":9}]}}`)
			for range 2 {
				_, updates, ok := l.inspect(topic, mixed, false, nil, c)
				if !ok || len(updates) != 1 || updates[0].payload != "91" {
					t.Error("capture changed telemetry")
				}
			}
			l.inspect(topic, known, false, nil, c)
			l.inspect(topic, mixed, true, nil, c)
			l.inspect(volumeCommandTopic("123"), mixed, false, nil, c)
			bad := []byte{0xff, '\n', '{'}
			l.inspect(topic, bad, false, nil, c)
			c.close()
			if bytes.Contains(logs.Bytes(), []byte("private")) {
				t.Fatal("sensitive data in service logs")
			}
			files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "off" {
				if len(files) != 0 {
					t.Fatal("capture not disabled")
				}
				return
			}
			if len(files) != 1 {
				t.Fatal(files)
			}
			info, err := os.Stat(files[0])
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("capture not private")
			}
			data, err := os.ReadFile(files[0])
			if err != nil {
				t.Fatal(err)
			}
			lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
			want := 3
			if mode == "all" {
				want++
			}
			if len(lines) != want {
				t.Fatalf("got %d lines, want %d", len(lines), want)
			}
			for i, line := range lines {
				var record capturedMessage
				if json.Unmarshal(line, &record) != nil || record.Topic != topic || record.Time.IsZero() {
					t.Fatalf("bad record %d", i)
				}
				switch {
				case i < 2:
					if !bytes.Equal(record.Payload, mixed) || record.Reason != "unhandled property" {
						t.Error("missing mixed message")
					}
				case i == want-1:
					if !bytes.Equal(record.Binary, bad) {
						t.Error("malformed payload did not round-trip")
					}
				default:
					if !bytes.Equal(record.Payload, known) || record.Reason != "" {
						t.Error("known message was misclassified")
					}
				}
			}
		})
	}
}

func TestCaptureLimit(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "limit")
	if err != nil {
		t.Fatal(err)
	}
	c := &robotCapture{queue: make(chan capturedMessage, 2), done: make(chan struct{})}
	c.record("/status/123", []byte(`{}`), "test")
	c.record("/status/123", bytes.Repeat([]byte("x"), 512), "test")
	go c.write(f, 256)
	c.close()
	data, err := os.ReadFile(f.Name())
	if err != nil || !json.Valid(data) || len(data) > 256 || !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("expected one complete line")
	}
}
