package capture

import (
	"bytes"
	"encoding/json"
	"os"
	"sync"
	"testing"
)

func TestCaptureLimit(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "limit")
	if err != nil {
		t.Fatal(err)
	}
	c := &Recorder{queue: make(chan capturedMessage, 2), done: make(chan struct{})}
	c.Record("/status/123", []byte(`{}`), "test")
	c.Record("/status/123", bytes.Repeat([]byte("x"), 512), "test")
	go c.write(f, 256)
	c.Close()
	data, err := os.ReadFile(f.Name())
	if err != nil || !json.Valid(data) || len(data) > 256 || !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("expected one complete line")
	}
}

func TestRecorderAcceptsConcurrentRecordAndClose(t *testing.T) {
	recorder, err := Open(t.TempDir(), "all")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(recorder.Close)
	var workers sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		workers.Go(func() {
			<-start
			for range 16 {
				recorder.Record("/status/123", []byte(`{}`), "")
			}
		})
	}
	workers.Go(func() {
		<-start
		recorder.Close()
	})
	close(start)
	workers.Wait()
}
