package moha

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	findRobotPress   = "PRESS"
	findRobotSuffix  = "/find_robot/set"
	robotTopicPrefix = "moha/mova/"
)

var movaModelPattern = regexp.MustCompile(`^(mova|dreame)\.(vacuum|mower)\.[a-zA-Z0-9_-]+(?:\.[a-zA-Z0-9_-]+)*$`)

type robotIdentity struct {
	robotID, model, kind, firmware string
}

func (r robotIdentity) isVacuum() bool { return r.kind == "vacuum" }

func robotKindFromModel(model string) string {
	if len(model) <= 128 {
		if parts := movaModelPattern.FindStringSubmatch(model); parts != nil {
			return parts[2]
		}
	}
	return ""
}

func robotStateTopic(robotID, entity string) string { return robotTopicPrefix + robotID + "/" + entity }

func findRobotCommandTopic(robotID string) string {
	return robotTopicPrefix + robotID + findRobotSuffix
}

func findRobotTarget(topic string, payload []byte, retained bool) string {
	rest, prefix := strings.CutPrefix(topic, robotTopicPrefix)
	robotID, suffix := strings.CutSuffix(rest, findRobotSuffix)
	if retained || !prefix || !suffix || !robotIDPattern.MatchString(robotID) || string(payload) != findRobotPress {
		return ""
	}
	return robotID
}

type robotMessage struct {
	robot           robotIdentity
	channel, method string
	requestID       *uint64
	params          json.RawMessage
}

func parseRobotMessage(topic string, payload []byte, retained bool) (robotMessage, bool) {
	if retained || !strings.HasPrefix(topic, "/") {
		return robotMessage{}, false
	}
	parts := strings.Split(strings.TrimSuffix(topic[1:], "/"), "/")
	if len(parts) < 4 || !robotIDPattern.MatchString(parts[1]) {
		return robotMessage{}, false
	}
	channel, robotID, model := parts[0], parts[1], parts[3]
	if !((channel == "pair" && len(parts) == 4) ||
		((channel == "status" || channel == "query") && len(parts) == 5 && parts[4] != "")) {
		return robotMessage{}, false
	}
	kind := robotKindFromModel(model)
	if kind == "" {
		return robotMessage{}, false
	}
	var message struct {
		ID      *uint64     `json:"id"`
		RobotID json.Number `json:"did"`
		Data    struct {
			ID     *uint64         `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &message); err != nil || message.Data.Method == "" ||
		(string(message.RobotID) != robotID && !(channel != "pair" && message.RobotID == "")) {
		return robotMessage{}, false
	}
	traffic := robotMessage{
		robot: robotIdentity{robotID: robotID, model: model, kind: kind}, channel: channel,
		method: message.Data.Method, requestID: message.ID, params: message.Data.Params,
	}
	if traffic.requestID == nil {
		traffic.requestID = message.Data.ID
	}
	if channel == "pair" {
		if traffic.requestID == nil || traffic.method != "dev_start" {
			return robotMessage{}, false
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
func (traffic robotMessage) reply(now time.Time) (publication, bool) {
	if traffic.requestID == nil {
		return publication{}, false
	}
	topic := "/result/" + traffic.robot.robotID + "/"
	id := strconv.FormatUint(*traffic.requestID, 10)
	switch {
	case traffic.channel == "pair" && traffic.method == "dev_start":
		return publication{topic, `{"id":` + id + `}`, false}, true
	case traffic.channel == "query" && traffic.method == "local.query_time":
		return publication{topic, `{"id":` + id + `,"method":"local.time","params":` + strconv.FormatInt(now.Unix(), 10) + `}`, false}, true
	default:
		return publication{}, false
	}
}

func (t robotMessage) stateUpdates(unknown *unknownLog) []publication {
	if t.channel != "status" || t.method != "properties_changed" {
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
		var field robotPropertyValue
		if json.Unmarshal(raw, &field) != nil || field.SIID == 0 || field.PIID == 0 {
			unknown.report(t, "invalid property", propertyKey{}, 0)
			continue
		}
		if field.RobotID != "" && string(field.RobotID) != t.robot.robotID || field.Code != nil && *field.Code != 0 {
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
