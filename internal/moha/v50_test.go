package moha

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func TestV50AlternateWireTypes(t *testing.T) {
	r := robotIdentity{robotID: "123", model: v50Model}
	for _, tc := range []struct {
		k         propertyKey
		raw, want string
	}{
		{propertyKey{5, 1}, `false`, "0"}, {propertyKey{5, 1}, `true`, "1"},
		{propertyKey{4, 18}, `"0"`, "0"}, {propertyKey{4, 18}, `"17"`, "17"},
		{propertyKey{4, 18}, `"107, 12"`, "107,12"}, {propertyKey{4, 18}, `"107,bad"`, ""},
		{propertyKey{4, 18}, `"unknown"`, ""}, {propertyKey{4, 18}, `null`, ""},
		{propertyKey{11, 1}, `"99"`, ""}, {propertyKey{11, 1}, `false`, ""},
	} {
		got, ok := r.propertyUpdate(tc.k, []byte(tc.raw))
		if ok != (tc.want != "") || got.payload != tc.want {
			t.Errorf("%v %s: got %q (%t), want %q", tc.k, tc.raw, got.payload, ok, tc.want)
		}
	}
}

func TestV50LabelDiscovery(t *testing.T) {
	for _, s := range v50Sensors {
		if strings.HasSuffix(s.name, " code") && len(v50Labels[s.key]) == 0 {
			t.Errorf("missing labels for %s", s.key)
		}
	}
	for _, model := range []string{v50Model, "mova.vacuum.other"} {
		for _, pub := range homeAssistantDiscovery(robotIdentity{robotID: "123", model: model, kind: "vacuum"}, "availability", false) {
			var d struct {
				Topic    string `json:"state_topic"`
				Template string `json:"value_template"`
				Attrs    string `json:"json_attributes_topic"`
				Name     string `json:"name"`
			}
			if err := json.Unmarshal([]byte(pub.payload), &d); err != nil {
				t.Fatal(err)
			}
			key := strings.TrimPrefix(d.Topic, "moha/mova/123/")
			if model == v50Model && v50Labels[key] != nil {
				if d.Attrs != d.Topic || !strings.Contains(d.Template, "Unrecognized") || strings.HasSuffix(strings.ToLower(d.Name), " code") {
					t.Errorf("invalid label discovery for %s", key)
				}
				if key == "clean_tank_status" && !strings.Contains(d.Template, `"2":"Low water"`) {
					t.Fatal("missing low water label")
				}
			} else if d.Template != "" {
				t.Errorf("unexpected translation for %s/%s", model, key)
			}
		}
	}
}

func TestV50LocalTelemetry(t *testing.T) {
	robot := robotIdentity{robotID: "123", model: v50Model, kind: "vacuum"}
	items := `[{"siid":4,"piid":3,"value":1.5,"code":0},{"siid":11,"piid":1,"value":101,"code":0},{"siid":11,"piid":2,"value":95,"code":0},{"siid":27,"piid":3,"value":-1,"code":0},{"siid":12,"piid":1,"value":1704067200,"code":0},{"siid":4,"piid":2,"value":90,"code":-1}]`
	want := []publication{{robotStateTopic("123", "cleaned_area"), "1.5", true}, {robotStateTopic("123", "filter_hours"), "95", true}, {robotStateTopic("123", "first_clean"), "2024-01-01T00:00:00Z", true}}
	for _, r := range []robotIdentity{robot, {robotID: "123", model: "mova.vacuum.other", kind: "vacuum"}} {
		expected := want
		if r.model != v50Model {
			expected = nil
		}
		traffic := robotMessage{robot: r, channel: "status", method: "properties_changed", params: json.RawMessage(items)}
		for _, got := range [][]publication{propertyReadStateUpdates(r, []byte(items)), traffic.stateUpdates(&unknownLog{logger: slog.New(slog.DiscardHandler)})} {
			if !slices.Equal(got, expected) {
				t.Fatalf("%s updates: %+v", r.model, got)
			}
		}
	}
}
