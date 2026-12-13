package moha

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	findRobotPress  = "PRESS"
	findRobotSuffix = "/find_robot/set"
	movaTopicPrefix = "moha/mova/"
)

var movaModelPattern = regexp.MustCompile(`^(mova|dreame)\.(vacuum|mower)\.[a-zA-Z0-9_-]+(?:\.[a-zA-Z0-9_-]+)*$`)

type movaRobot struct {
	did, model, kind, firmware string
}

func (r movaRobot) isVacuum() bool { return r.kind == "vacuum" }

func movaModelKind(model string) string {
	if len(model) <= 128 {
		if parts := movaModelPattern.FindStringSubmatch(model); parts != nil {
			return parts[2]
		}
	}
	return ""
}

func movaStateTopic(did, entity string) string { return movaTopicPrefix + did + "/" + entity }

func findRobotCommandTopic(did string) string { return movaTopicPrefix + did + findRobotSuffix }

func findRobotTarget(topic string, payload []byte, retained bool) string {
	rest, prefix := strings.CutPrefix(topic, movaTopicPrefix)
	did, suffix := strings.CutSuffix(rest, findRobotSuffix)
	if retained || !prefix || !suffix || !movaDIDPattern.MatchString(did) || string(payload) != findRobotPress {
		return ""
	}
	return did
}

type movaTraffic struct {
	robot             movaRobot
	topicKind, method string
	requestID         *uint64
	params            json.RawMessage
}

func parseMOVATraffic(topic string, payload []byte, retained bool) (movaTraffic, bool) {
	if retained || !strings.HasPrefix(topic, "/") {
		return movaTraffic{}, false
	}
	parts := strings.Split(strings.TrimSuffix(topic[1:], "/"), "/")
	if len(parts) < 4 || !movaDIDPattern.MatchString(parts[1]) {
		return movaTraffic{}, false
	}
	topicKind, did, model := parts[0], parts[1], parts[3]
	if !((topicKind == "pair" && len(parts) == 4) ||
		((topicKind == "status" || topicKind == "query") && len(parts) == 5 && parts[4] != "")) {
		return movaTraffic{}, false
	}
	kind := movaModelKind(model)
	if kind == "" {
		return movaTraffic{}, false
	}
	var message struct {
		ID   *uint64     `json:"id"`
		DID  json.Number `json:"did"`
		Data struct {
			ID     *uint64         `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &message); err != nil || message.Data.Method == "" ||
		(string(message.DID) != did && !(topicKind != "pair" && message.DID == "")) {
		return movaTraffic{}, false
	}
	traffic := movaTraffic{
		robot: movaRobot{did: did, model: model, kind: kind}, topicKind: topicKind,
		method: message.Data.Method, requestID: message.ID, params: message.Data.Params,
	}
	if traffic.requestID == nil {
		traffic.requestID = message.Data.ID
	}
	if topicKind == "pair" {
		if traffic.requestID == nil || traffic.method != "dev_start" {
			return movaTraffic{}, false
		}
		var params struct {
			Version string `json:"ver"`
		}
		if err := json.Unmarshal(message.Data.Params, &params); err == nil && len(params.Version) <= 128 {
			traffic.robot.firmware = strings.TrimSpace(params.Version)
		}
	}
	return traffic, true
}

// reply handles only known local protocol requests, not arbitrary cloud queries.
func (traffic movaTraffic) reply(now time.Time) (publication, bool) {
	if traffic.requestID == nil {
		return publication{}, false
	}
	topic := "/result/" + traffic.robot.did + "/"
	id := strconv.FormatUint(*traffic.requestID, 10)
	switch {
	case traffic.topicKind == "pair" && traffic.method == "dev_start":
		return publication{topic, `{"id":` + id + `}`, false}, true
	case traffic.topicKind == "query" && traffic.method == "local.query_time":
		return publication{topic, `{"id":` + id + `,"method":"local.time","params":` + strconv.FormatInt(now.Unix(), 10) + `}`, false}, true
	default:
		return publication{}, false
	}
}

func (t movaTraffic) stateUpdates(unknown *unknownLog) []publication {
	if t.topicKind != "status" || t.method != "properties_changed" {
		unknown.method(t)
		return nil
	}
	var fields []json.RawMessage
	if json.Unmarshal(t.params, &fields) != nil || fields == nil {
		unknown.report(t, "invalid property list", propertyKey{}, 0)
		return nil
	}
	var updates []publication
	for _, raw := range fields {
		var field liveMapField
		if json.Unmarshal(raw, &field) != nil || field.SIID == 0 || field.PIID == 0 {
			unknown.report(t, "invalid property", propertyKey{}, 0)
			continue
		}
		if field.DID != "" && string(field.DID) != t.robot.did || field.Code != nil && *field.Code != 0 {
			continue
		}
		if t.robot.isVacuum() {
			if update, ok := t.robot.propertyUpdate(field.propertyKey, field.Value); ok {
				updates = append(updates, update)
				continue
			}
			if t.robot.profile().maps && field.SIID == 6 && (field.PIID == 1 || field.PIID == 3) {
				continue // Live map frame or upload reference.
			}
		}
		unknown.report(t, "unhandled property", field.propertyKey, 0)
	}
	return updates
}

func movaVacuumState(value int) string {
	// Leave unrecognized values alone rather than assuming the robot is idle.
	switch value {
	case 1, 7, 9, 12: // Sweeping, mopping, washing, sweeping and mopping.
		return "cleaning"
	case 2:
		return "idle"
	case 3:
		return "paused"
	case 4:
		return "error"
	case 5, 10: // Returning, returning to wash.
		return "returning"
	case 6, 8, 11, 13: // Charging, drying, building map, charging complete.
		return "docked"
	default:
		return ""
	}
}
