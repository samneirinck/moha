package moha

import (
	"encoding/json"
	"fmt"
	"testing"
)

// fakeRobot models just the wire behavior needed by tests. Keep the fixtures
// independent of discovery and command builders so a changed ID fails a test.
// A single worker owns each robot's state.
type fakeRobot struct {
	did, model string
	values     map[propertyKey]int
}

func fakeV50(did string) *fakeRobot {
	return &fakeRobot{did, "mova.vacuum.r2582a", map[propertyKey]int{
		{2, 1}: 2, {2, 2}: 0, {3, 1}: 82, {3, 2}: 2, {4, 4}: 1, {4, 7}: 0, {7, 1}: 35,
	}}
}

func fakeLiDAX(did string) *fakeRobot {
	// Identity and unsolicited status only. No verified mower commands yet.
	return &fakeRobot{did, "mova.mower.g2529b", nil}
}

func (r *fakeRobot) boot() publication {
	return publication{topic: "/pair/" + r.did + "/uid/" + r.model + "/", payload: fmt.Sprintf(`{"id":1,"did":%q,"data":{"method":"dev_start","params":{"ver":"test-1"}}}`, r.did)}
}

func (r *fakeRobot) status(key propertyKey, value int) publication {
	return publication{topic: "/status/" + r.did + "/uid/" + r.model + "/eu/", payload: fmt.Sprintf(`{"data":{"method":"properties_changed","params":[{"siid":%d,"piid":%d,"value":%d}]}}`, key.SIID, key.PIID, value)}
}

// handle returns the correlated RPC response followed by any unsolicited push.
func (r *fakeRobot) handle(body []byte) ([]publication, error) {
	var req movaEnvelope[json.RawMessage]
	if json.Unmarshal(body, &req) != nil || req.DID != r.did || req.ID == 0 || r.values == nil {
		return nil, fmt.Errorf("unexpected request for %s: %s", r.did, body)
	}
	var result any
	var push publication
	switch req.Method {
	case "get_properties", "set_properties":
		var fields []struct {
			propertyRequest
			Value *int `json:"value"`
		}
		if json.Unmarshal(req.Params, &fields) != nil || len(fields) == 0 || len(fields) > 12 || req.Method == "set_properties" && len(fields) != 1 {
			return nil, fmt.Errorf("invalid property batch: %s", body)
		}
		var items []map[string]any
		for _, f := range fields {
			if f.DID != r.did {
				return nil, fmt.Errorf("wrong property target %q", f.DID)
			}
			item := map[string]any{"siid": f.SIID, "piid": f.PIID, "did": r.did, "code": -1}
			if req.Method == "get_properties" {
				if v, ok := r.values[f.propertyKey]; ok {
					item["code"], item["value"] = 0, v
				}
			} else if f.Value != nil {
				v := *f.Value
				switch f.propertyKey {
				case propertyKey{7, 1}:
					if v >= 1 && v <= 100 {
						r.values[f.propertyKey], item["code"] = v, 0
					}
				case propertyKey{4, 4}:
					if v >= 0 && v <= 3 {
						r.values[f.propertyKey], item["code"] = v, 0
					}
				}
			}
			items = append(items, item)
		}
		result = items
	case "action":
		var action actionRequest
		if json.Unmarshal(req.Params, &action) != nil || action.DID != r.did || len(action.In) != 0 {
			return nil, fmt.Errorf("unexpected action: %s", body)
		}
		code := 0
		switch [2]uint16{action.SIID, action.AIID} {
		case [2]uint16{2, 1}:
			push = r.transition(1)
		case [2]uint16{2, 2}:
			push = r.transition(3)
		case [2]uint16{4, 2}:
			push = r.transition(2)
		case [2]uint16{3, 1}:
			push = r.transition(5)
		case [2]uint16{7, 1}: // Locate doesn't change cleaning state.
		default:
			code = -1
		}
		result = map[string]any{"siid": action.SIID, "aiid": action.AIID, "code": code}
	default:
		return nil, fmt.Errorf("unexpected method %q", req.Method)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	reply := publication{topic: "/recv/" + r.did + "/uid/" + r.model + "/eu/", payload: fmt.Sprintf(`{"id":%d,"data":{"result":%s}}`, req.ID, raw)}
	messages := []publication{reply}
	if push.topic != "" {
		messages = append(messages, push)
	}
	return messages, nil
}

func (r *fakeRobot) transition(state int) publication {
	key := propertyKey{2, 1}
	r.values[key] = state
	if state == 1 {
		r.values[propertyKey{4, 7}] = 1
	} else if state == 2 {
		r.values[propertyKey{4, 7}] = 0
	}
	return r.status(key, state)
}

func TestFakeRobotIsolation(t *testing.T) {
	a, b, mower := fakeV50("101"), fakeV50("102"), fakeLiDAX("103")
	for _, r := range []*fakeRobot{a, b, mower} {
		msg := r.boot()
		traffic, ok := parseMOVATraffic(msg.topic, []byte(msg.payload), false)
		if !ok || traffic.robot.did != r.did || traffic.robot.model != r.model {
			t.Fatal(msg)
		}
	}
	cmd := []byte(`{"did":"101","id":42,"method":"action","params":{"did":"101","siid":2,"aiid":1}}`)
	for _, r := range []*fakeRobot{b, mower} {
		if _, err := r.handle(cmd); err == nil {
			t.Fatalf("%s accepted another robot's command", r.did)
		}
	}
	messages, err := a.handle(cmd)
	if err != nil || len(messages) != 2 || a.values[propertyKey{2, 1}] != 1 || b.values[propertyKey{2, 1}] != 2 {
		t.Fatalf("start: %v %v", messages, err)
	}
}
