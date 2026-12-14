package moha

import (
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"moha/internal/capture"
)

// Only the MQTT session loop writes this cache. Never retain raw topics,
// parameters or values: they can contain account IDs, URLs, maps or media.
type unknownLog struct {
	logger *slog.Logger
	seen   map[unknownMessage]bool
	reset  time.Time
	reason string // first unhandled part of the current message, before log suppression
}

type unknownMessage struct {
	robotID, model, channel, method, reason string
	siid, piid, eiid                        uint16
}

const unknownLimit = 256

var methodName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,95}$`)

func (l *unknownLog) report(t robotMessage, reason string, key propertyKey, eiid uint16) {
	if l.reason == "" {
		l.reason = reason
	}
	now := time.Now()
	if !now.Before(l.reset) {
		l.seen = make(map[unknownMessage]bool)
		l.reset = now.Add(10 * time.Minute)
	}
	if len(l.seen) >= unknownLimit {
		return
	}
	method := t.method
	if !methodName.MatchString(method) {
		method = "unknown"
	}
	m := unknownMessage{t.robot.robotID, t.robot.model, t.channel, method, reason, key.SIID, key.PIID, eiid}
	if l.seen[m] {
		return
	}
	l.seen[m] = true
	attrs := []any{"device_id", m.robotID, "model", m.model, "channel", m.channel, "method", method, "reason", reason}
	if m.siid != 0 {
		attrs = append(attrs, "siid", m.siid)
	}
	if m.piid != 0 {
		attrs = append(attrs, "piid", m.piid)
	}
	if m.eiid != 0 {
		attrs = append(attrs, "eiid", m.eiid)
	}
	l.logger.Info("unknown robot message", attrs...)
	if len(l.seen) == unknownLimit {
		l.logger.Warn("unknown robot message log limit reached", "reset_at", l.reset)
	}
}

// Inspect once per incoming robot message. Capture the full envelope only
// once, even if several properties in it are unsupported.
func (l *unknownLog) inspect(topic string, payload []byte, retained bool, robots map[string]robotIdentity, recorder *capture.Recorder) (robotMessage, []publication, bool) {
	if retained || !(strings.HasPrefix(topic, "/pair/") || strings.HasPrefix(topic, "/query/") || strings.HasPrefix(topic, "/status/")) {
		return robotMessage{}, nil, false
	}
	l.reason = ""
	t, ok := parseRobotMessage(topic, payload, false)
	var updates []publication
	switch {
	case !ok:
		l.rejected(topic, payload)
	case robots[t.robot.robotID].model != "" && robots[t.robot.robotID].model != t.robot.model:
		l.report(t, "conflicting model", propertyKey{}, 0)
		ok = false
	default:
		updates = t.stateUpdates(l)
	}
	recorder.Record(topic, payload, l.reason)
	return t, updates, ok
}

// Log rejected robot envelopes without treating them as evidence of identity.
func (l *unknownLog) rejected(topic string, payload []byte) {
	parts := strings.SplitN(topic[1:], "/", 5)
	t := robotMessage{channel: parts[0]}
	if len(parts) > 1 && robotIDPattern.MatchString(parts[1]) {
		t.robot.robotID = parts[1]
	}
	if len(parts) >= 4 && robotKindFromModel(parts[3]) != "" {
		t.robot.model = parts[3]
	}
	var envelope struct {
		Data struct {
			Method string `json:"method"`
		} `json:"data"`
	}
	if json.Unmarshal(payload, &envelope) == nil {
		t.method = envelope.Data.Method
	}
	l.report(t, "unrecognized envelope", propertyKey{}, 0)
}

func (l *unknownLog) method(t robotMessage) {
	if t.channel == "pair" && t.method == "dev_start" ||
		t.channel == "query" && (t.method == "local.query_time" || t.method == tmpUploadMethod && t.robot.profile().maps) {
		return
	}
	var event struct {
		SIID uint16 `json:"siid"`
		EIID uint16 `json:"eiid"`
	}
	if json.Unmarshal(t.params, &event) == nil && event.EIID != 0 {
		l.report(t, "unsupported event", propertyKey{SIID: event.SIID}, event.EIID)
		return
	}
	l.report(t, "unsupported method", propertyKey{}, 0)
}
