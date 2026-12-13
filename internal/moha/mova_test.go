package moha

import (
	"encoding/json"
	"log/slog"
	"slices"
	"testing"
	"time"
)

func TestMOVADiscoveryDeviceName(t *testing.T) {
	for _, tc := range []struct{ model, name string }{
		{"mova.vacuum.r2582a", "mova.vacuum.r2582a"},
		{"", "MOVA 123"},
	} {
		for _, msg := range homeAssistantDiscovery(robotIdentity{robotID: "123", model: tc.model, kind: "vacuum"}, "availability", false) {
			var config struct {
				Device struct {
					Name        string   `json:"name"`
					Identifiers []string `json:"identifiers"`
				} `json:"device"`
			}
			if err := json.Unmarshal([]byte(msg.payload), &config); err != nil {
				t.Fatal(err)
			}
			if config.Device.Name != tc.name || !slices.Equal(config.Device.Identifiers, []string{"moha_mova_123"}) {
				t.Fatalf("unexpected device metadata for %s: %+v", msg.topic, config.Device)
			}
		}
	}
}

func TestFindRobotPress(t *testing.T) {
	for _, tc := range []struct {
		name, robotID, topic, payload string
		retained, want                bool
	}{
		{"live", "123", "moha/mova/123/find_robot/set", "PRESS", false, true},
		{"retained", "123", "moha/mova/123/find_robot/set", "PRESS", true, false},
		{"wrong payload", "123", "moha/mova/123/find_robot/set", "ON", false, false},
		{"other device routed separately", "1234", "moha/mova/1234/find_robot/set", "PRESS", false, true},
		{"no device", "", "moha/mova//find_robot/set", "PRESS", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := findRobotTarget(tc.topic, []byte(tc.payload), tc.retained) == tc.robotID && tc.robotID != ""; got != tc.want {
				t.Fatalf("target matches = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseMOVATraffic(t *testing.T) {
	const (
		pair  = "/pair/123/uid/mova.vacuum.r2582a/"
		start = `{"id":0,"did":123,"data":{"method":"dev_start","params":{"ver":"4.3.9_4676"}}}`
	)
	boot, ok := parseRobotMessage(pair, []byte(start), false)
	reply, hasReply := boot.reply(time.Unix(100, 0))
	if !ok || boot.robot.robotID != "123" || !boot.robot.isVacuum() || boot.robot.firmware != "4.3.9_4676" || !hasReply || reply != (publication{"/result/123/", `{"id":0}`, false}) {
		t.Fatalf("unexpected boot: %+v, accepted: %v", boot, ok)
	}
	for _, tc := range []struct {
		name, topic, payload, kind string
		retained                   bool
	}{
		{"vacuum query", "/query/1234567890/account/mova.vacuum.r2582a/eu/", `{"id":1884,"did":1234567890,"data":{"method":"local.query_time"}}`, "vacuum", false},
		{"mower query", "/query/456/uid/mova.mower.g2529b/eu/", `{"did":"456","data":{"method":"_sync.gen_tmp_presigned_url"}}`, "mower", false},
		{"status with topic identity", "/status/123//mova.vacuum.r2582a/eu/", `{"data":{"method":"properties_changed"}}`, "vacuum", false},
		{"missing request ID", pair, `{"did":123,"data":{"method":"dev_start"}}`, "", false},
		{"missing robot ID", pair, `{"id":0,"data":{"method":"dev_start"}}`, "", false},
		{"retained startup", pair, start, "", true},
		{"ID mismatch", "/pair/1234/uid/mova.vacuum.r2582a/", start, "", false},
		{"unrelated topic", "/recv/123/uid/mova.vacuum.r2582a/eu/", start, "", false},
		{"unknown model", "/pair/123/uid/other.vacuum.a/", start, "", false},
		{"malformed JSON", pair, `{`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseRobotMessage(tc.topic, []byte(tc.payload), tc.retained)
			if ok != (tc.kind != "") || got.robot.kind != tc.kind {
				t.Fatalf("unexpected traffic: %+v, accepted: %v", got, ok)
			}
		})
	}
}

func TestMOVAQueryTimeReply(t *testing.T) {
	const topic = "/query/1234567890/account/mova.vacuum.r2582a/eu/"
	for _, tc := range []struct {
		name, payload  string
		retained, want bool
	}{
		{"observed query", `{"id":1950,"did":1234567890,"data":{"id":1950,"method":"local.query_time"}}`, false, true},
		{"nested request ID and topic robot ID", `{"data":{"id":1950,"method":"local.query_time"}}`, false, true},
		{"no ID", `{"did":1234567890,"data":{"method":"local.query_time"}}`, false, false},
		{"mismatched robot ID", `{"id":1950,"did":123,"data":{"method":"local.query_time"}}`, false, false},
		{"retained query", `{"id":1950,"did":1234567890,"data":{"method":"local.query_time"}}`, true, false},
		{"other query", `{"id":1950,"did":1234567890,"data":{"method":"_sync.gen_tmp_presigned_url"}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			traffic, _ := parseRobotMessage(topic, []byte(tc.payload), tc.retained)
			got, ok := traffic.reply(time.Unix(1797024883, 900000000))
			want := publication{"/result/1234567890/", `{"id":1950,"method":"local.time","params":1797024883}`, false}
			if ok != tc.want || ok && got != want {
				t.Fatalf("reply = %+v, present=%t; want present=%t", got, ok, tc.want)
			}
		})
	}
}

func TestMOVAStateUpdates(t *testing.T) {
	const (
		status  = "/status/123/uid/mova.vacuum.other/eu/"
		battery = `{"data":{"method":"properties_changed","params":[{"siid":7,"piid":1,"value":90},{"siid":3,"piid":1,"value":87}]}}`
	)
	for _, tc := range []struct {
		name, topic, payload string
		want                 []publication
	}{
		{"battery", status, battery, []publication{{"moha/mova/123/battery", "87", true}}},
		{"mower", "/status/1234/uid/mova.mower.g2529b/eu/", battery, nil},
		{"empty battery", status, `{"data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":0}]}}`, []publication{{"moha/mova/123/battery", "0", true}}},
		{"bad battery values", status, `{"data":{"method":"properties_changed","params":[{"siid":3,"piid":1,"value":101},{"siid":3,"piid":1,"value":null},{"siid":3,"piid":1,"value":"42"}]}}`, nil},
		{"vacuum and battery", status, `{"data":{"method":"properties_changed","params":[{"siid":2,"piid":1,"value":6},{"siid":3,"piid":1,"value":87}]}}`, []publication{
			{"moha/mova/123/vacuum", `{"state":"docked"}`, true}, {"moha/mova/123/battery", "87", true},
		}},
		{"unknown vacuum state", status, `{"data":{"method":"properties_changed","params":[{"siid":2,"piid":1,"value":999}]}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			traffic, ok := parseRobotMessage(tc.topic, []byte(tc.payload), false)
			if !ok {
				t.Fatal("unexpected parse failure")
			}
			if got := traffic.stateUpdates(&unknownLog{logger: slog.New(slog.DiscardHandler)}); !slices.Equal(got, tc.want) {
				t.Errorf("movaStateUpdates = %+v, want %+v", got, tc.want)
			}
		})
	}
}
