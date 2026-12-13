package moha

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestUnknownRobotMessages(t *testing.T) {
	var out bytes.Buffer
	log := &unknownLog{logger: slog.New(slog.NewTextHandler(&out, nil))}
	robot := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	traffic := robotMessage{robot: robot, channel: "status", method: "properties_changed", params: json.RawMessage(`[
		{"siid":6,"piid":1,"value":"private-map"},
		{"siid":6,"piid":3,"value":"private-url"},
		{"siid":91,"piid":7,"value":"private-property"},
		{"siid":91,"piid":8,"did":456,"value":1},
		{"siid":91,"piid":9,"code":-1},
		{"siid":3,"piid":1,"value":71}
	]`)}
	for range 2 {
		updates := traffic.stateUpdates(log)
		if len(updates) != 1 || updates[0].payload != "71" {
			t.Fatalf("updates: %+v", updates)
		}
	}
	for _, msg := range []robotMessage{
		{robot: robot, channel: "pair", method: "dev_start"},
		{robot: robot, channel: "query", method: "local.query_time"},
		{robot: robot, channel: "query", method: tmpUploadMethod},
		{robot: robot, channel: "query", method: "local.new_method", params: json.RawMessage(`{"token":"private-token"}`)},
		{robot: robot, channel: "status", method: "event_occured", params: json.RawMessage(`{"siid":4,"eiid":25,"arguments":["private-event"]}`)},
		{robot: robotIdentity{robotID: "456", model: lidax800Model, kind: "mower"}, channel: "status", method: "properties_changed", params: json.RawMessage(`[{"siid":3,"piid":1,"value":71}]`)},
	} {
		msg.stateUpdates(log)
	}
	got := out.String()
	if strings.Count(got, "unknown robot message") != 4 || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	for _, want := range []string{"device_id=123", "model=" + v50Model, "siid=91 piid=7", "channel=query method=local.new_method", "siid=4 eiid=25", "model=" + lidax800Model, "siid=3 piid=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestRejectedRobotMessages(t *testing.T) {
	var out bytes.Buffer
	log := &unknownLog{logger: slog.New(slog.NewTextHandler(&out, nil))}
	topic := "/pair/123/private-account/" + v50Model + "/"
	log.inspect(topic, nil, true, nil, nil)
	log.inspect(volumeCommandTopic("123"), nil, false, nil, nil)
	log.inspect("/other/123/private-account", nil, false, nil, nil)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	log.inspect(topic, []byte(`{"data":{"method":"new_pair"}}`), false, nil, nil)
	log.inspect(topic, []byte(`{"data":{"method":"https://private-url"}}`), false, nil, nil)
	log.inspect(topic, []byte(`{private-broken`), false, nil, nil)
	if !strings.Contains(out.String(), "method=new_pair") || !strings.Contains(out.String(), "method=unknown") || strings.Contains(out.String(), "private") {
		t.Fatal(out.String())
	}
}

func TestUnknownLogLimit(t *testing.T) {
	log := &unknownLog{logger: slog.New(slog.DiscardHandler)}
	for i := 1; i <= unknownLimit+1; i++ {
		log.report(robotMessage{}, "test", propertyKey{1, uint16(i)}, 0)
	}
	if len(log.seen) != unknownLimit {
		t.Fatal(len(log.seen))
	}
	log.reset = time.Time{}
	log.report(robotMessage{}, "test", propertyKey{1, 1}, 0)
	if len(log.seen) != 1 {
		t.Fatal("log did not reset")
	}
}
