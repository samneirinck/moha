// Package capture writes private, bounded JSONL captures of robot messages.
package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync"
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

// Recorder owns a single capture file and a bounded queue. A nil Recorder
// discards messages, allowing the service to disable capture without branching.
type Recorder struct {
	all   bool
	queue chan capturedMessage
	done  chan struct{}

	mu      sync.Mutex
	closed  bool
	dropped uint64
}

// Open opens one capture file. Mode is off, unknown (the default), or all.
func Open(dir, mode string) (*Recorder, error) {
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
	c := &Recorder{all: mode == "all", queue: make(chan capturedMessage, 32), done: make(chan struct{})}
	slog.Warn("sensitive robot capture enabled", "mode", mode, "path", file.Name(), "max_bytes", captureLimit)
	go c.write(file, captureLimit)
	return c, nil
}

// Record queues a message without waiting for disk. In unknown mode only
// messages with a reason are recorded.
func (c *Recorder) Record(topic string, payload []byte, reason string) {
	if c == nil || (!c.all && reason == "") {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	select {
	case <-c.done:
		c.mu.Unlock()
		return
	default:
	}
	msg := capturedMessage{Time: time.Now().UTC(), Topic: topic, Reason: reason, Binary: bytes.Clone(payload)}
	firstDrop := false
	select {
	case c.queue <- msg:
	default:
		c.dropped++
		firstDrop = c.dropped == 1
	}
	c.mu.Unlock()
	if firstDrop {
		slog.Warn("robot capture queue full; dropping messages")
	}
}

func (c *Recorder) write(file *os.File, remaining int) {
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

// Close stops accepting messages and waits for the writer to finish. It is
// safe to call concurrently with Record or another Close.
func (c *Recorder) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.done
		return
	}
	c.closed = true
	close(c.queue)
	dropped := c.dropped
	c.mu.Unlock()

	<-c.done
	if dropped > 0 {
		slog.Warn("robot capture messages dropped", "count", dropped)
	}
}
