package moha

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const captureLimit = 32 << 20

type capturedMessage struct {
	Time    time.Time       `json:"time"`
	Topic   string          `json:"topic"`
	Reason  string          `json:"reason,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Binary  []byte          `json:"payload_base64,omitempty"`
}

// One private file per service run, shared across MQTT reconnects. A slow
// disk must not stall robot replies or cause an unbounded in-memory backlog.
type robotCapture struct {
	all     bool
	queue   chan capturedMessage
	done    chan struct{}
	dropped atomic.Uint64
}

func startCapture(dir, mode string) (*robotCapture, error) {
	switch mode {
	case "off":
		return nil, nil
	case "":
		mode = "unknown"
	case "unknown", "all":
	default:
		return nil, errors.New("MOHA_CAPTURE must be off, unknown or all")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(dir, "moha-robots-*.jsonl")
	if err != nil {
		return nil, err
	}
	c := &robotCapture{all: mode == "all", queue: make(chan capturedMessage, 32), done: make(chan struct{})}
	slog.Warn("sensitive robot capture enabled", "mode", mode, "path", file.Name(), "max_bytes", captureLimit)
	go c.write(file, captureLimit)
	return c, nil
}

func (c *robotCapture) record(topic string, payload []byte, reason string) {
	if c == nil || (!c.all && reason == "") {
		return
	}
	select {
	case <-c.done:
		return
	default:
	}
	msg := capturedMessage{Time: time.Now().UTC(), Topic: topic, Reason: reason, Binary: bytes.Clone(payload)}
	select {
	case c.queue <- msg:
	default:
		if c.dropped.Add(1) == 1 {
			slog.Warn("robot capture queue full; dropping messages")
		}
	}
}

func (c *robotCapture) write(file *os.File, remaining int) {
	defer close(c.done)
	defer func() {
		if err := file.Close(); err != nil {
			slog.Error("closing robot capture", "error", err)
		}
	}()
	for msg := range c.queue {
		if utf8.Valid(msg.Binary) && json.Valid(msg.Binary) {
			msg.Payload, msg.Binary = msg.Binary, nil
		}
		line, err := json.Marshal(msg)
		if err != nil {
			slog.Error("encoding robot capture", "error", err)
			return
		}
		if len(line)+1 > remaining {
			slog.Warn("robot capture stopped at size limit")
			return
		}
		if _, err = file.Write(append(line, '\n')); err != nil {
			slog.Error("writing robot capture", "error", err)
			return
		}
		remaining -= len(line) + 1
	}
}

func (c *robotCapture) close() {
	if c == nil {
		return
	}
	close(c.queue)
	<-c.done
	if n := c.dropped.Load(); n > 0 {
		slog.Warn("robot capture messages dropped", "count", n)
	}
}
