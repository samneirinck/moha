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

func movaDeviceInfo(robot movaRobot, valetudo bool) map[string]any {
	did := robot.did
	device := "moha_mova_" + did
	manufacturer := "MOVA"
	if strings.HasPrefix(robot.model, "dreame.") {
		manufacturer = "Dreame"
	}
	name := robot.model
	if name == "" {
		name = manufacturer + " " + did
	}
	deviceInfo := map[string]any{"identifiers": []string{device}, "name": name, "manufacturer": manufacturer}
	if robot.model != "" {
		deviceInfo["model"] = robot.model
	}
	if robot.model == v50Model {
		if valetudo {
			// MQTT Vacuum Camera defaults to Rand256 unless this registry
			// field starts with Valetudo. Identify the adapter, not firmware.
			deviceInfo["sw_version"] = "Valetudo-compatible map adapter (Moha)"
		} else if robot.firmware != "" {
			deviceInfo["sw_version"] = robot.firmware
		} else {
			deviceInfo["sw_version"] = "MOVA stock"
		}
	}
	return deviceInfo
}

func movaDiscovery(robot movaRobot, availability string, valetudo bool) []publication {
	did := robot.did
	device := "moha_mova_" + did
	var messages []publication
	valetudo = valetudo && robot.model == v50Model
	if valetudo {
		messages = append(messages, publication{valetudoStateTopic(did), "ready", true})
	}
	deviceInfo := movaDeviceInfo(robot, valetudo)
	type entityConfig struct {
		component, key string
		attrs          map[string]any
	}
	// Identity and firmware are shared; do not assume vacuum properties or actions on a mower.
	entities := []entityConfig{{"sensor", "firmware", map[string]any{"name": "Firmware", "entity_category": "diagnostic"}}}
	if robot.isVacuum() {
		vacuumAttrs := map[string]any{"name": nil, "supported_features": []string{}}
		if robot.model == v50Model {
			vacuumAttrs["supported_features"] = []string{"start", "pause", "stop", "return_home", "locate", "status", "fan_speed", "send_command", "clean_spot"}
			vacuumAttrs["command_topic"] = vacuumCommandTopic(did)
			vacuumAttrs["payload_start"] = vacuumStart
			vacuumAttrs["payload_pause"] = vacuumPause
			vacuumAttrs["payload_stop"] = vacuumStop
			vacuumAttrs["payload_locate"] = vacuumLocate
			vacuumAttrs["payload_clean_spot"] = vacuumSpot
			vacuumAttrs["fan_speed_list"] = vacuumFanSpeeds
			vacuumAttrs["set_fan_speed_topic"] = movaTopicPrefix + did + vacuumFanSuffix
			vacuumAttrs["clean_segments_command_topic"] = movaTopicPrefix + did + vacuumSegmentsSuffix
			vacuumAttrs["send_command_topic"] = movaTopicPrefix + did + vacuumCustomSuffix
			vacuumAttrs["payload_return_to_base"] = vacuumDock
			vacuumAttrs["retain"] = false
		}
		entities = append(entities, entityConfig{"vacuum", "vacuum", vacuumAttrs},
			entityConfig{"sensor", "battery", map[string]any{
				"name": "Battery", "device_class": "battery", "state_class": "measurement", "unit_of_measurement": "%",
			}},
			entityConfig{"button", "find_robot", map[string]any{
				"name": "Find Robot", "device_class": "identify", "command_topic": findRobotCommandTopic(did),
				"payload_press": findRobotPress, "retain": false, "qos": 0,
			}})
		for _, sensor := range []struct{ key, name string }{
			{"fault_code", "Fault Code"}, {"charging_status", "Charging Status"},
			{"task_status_code", "Task Status Code"}, {"dock_status", "Dock Status"},
		} {
			entities = append(entities, entityConfig{"sensor", sensor.key, map[string]any{
				"name": sensor.name, "entity_category": "diagnostic",
			}})
		}
	}
	if robot.model == v50Model {
		entities = append(entities, entityConfig{"select", vacuumCleaningMode, map[string]any{
			"name": "Cleaning mode", "options": v50CleaningModes, "entity_category": "config",
			"command_topic": movaTopicPrefix + did + cleaningModeSuffix, "retain": false, "optimistic": false,
		}})
		for _, setting := range v50AppSettings {
			component, attrs := setting.discovery(did)
			entities = append(entities, entityConfig{component, setting.key, attrs})
		}
		// Keep sensor.volume for existing dashboards. The number reads the same
		// confirmed state and has its own discovery identity.
		entities = append(entities, entityConfig{"number", "speaker_volume", map[string]any{
			"name": "Speaker volume", "icon": "mdi:volume-high", "min": volumeMin, "max": volumeMax, "step": 1, "mode": "slider", "unit_of_measurement": "%",
			"command_topic": volumeCommandTopic(did), "command_template": "{{ value | int }}", "retain": false, "optimistic": false, "state_topic": movaStateTopic(did, "volume"),
		}})
		for _, s := range v50Sensors {
			entities = append(entities, entityConfig{"sensor", s.key, s.attributes()})
		}
	}
	for _, entity := range entities {
		if labels := v50Labels[entity.key]; robot.model == v50Model && labels != nil {
			name := strings.TrimSuffix(strings.TrimSuffix(entity.attrs["name"].(string), " code"), " Code")
			entity.attrs["name"] = name
			entity.attrs["value_template"] = labels.valueTemplate(entity.key == "extended_fault")
			entity.attrs["json_attributes_topic"] = movaStateTopic(did, entity.key)
			entity.attrs["json_attributes_template"] = "{{ {'raw_code': value | string} | to_json }}"
		}
		entity.attrs["unique_id"] = device + "_" + entity.key
		if entity.component != "button" && entity.attrs["state_topic"] == nil {
			entity.attrs["state_topic"] = movaStateTopic(did, entity.key)
		}
		if valetudo && entity.key == "vacuum" {
			// MQTT Vacuum Camera derives the map prefix from the vacuum's
			// first subscription. Keep the existing service LWT as well.
			entity.attrs["availability_mode"] = "all"
			entity.attrs["availability"] = []map[string]string{
				{"topic": valetudoStateTopic(did), "payload_available": "ready", "payload_not_available": "lost"},
				{"topic": availability},
			}
		} else {
			entity.attrs["availability_topic"] = availability
		}
		entity.attrs["device"] = deviceInfo
		payload, err := json.Marshal(entity.attrs)
		if err != nil {
			panic(err) // The discovery payload only contains JSON-compatible values.
		}
		topic := "homeassistant/" + entity.component + "/" + device + "/" + entity.key + "/config"
		messages = append(messages, publication{topic, string(payload), true})
	}
	return messages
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

func movaStateUpdates(robot movaRobot, topic string, payload []byte) []publication {
	did := robot.did
	if did == "" || !strings.HasPrefix(topic, "/status/"+did+"/") {
		return nil
	}
	var message struct {
		Data struct {
			Method string `json:"method"`
			Params []struct {
				propertyKey
				DID   json.Number     `json:"did"`
				Code  *int            `json:"code"`
				Value json.RawMessage `json:"value"`
			} `json:"params"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &message); err != nil || message.Data.Method != "properties_changed" {
		return nil
	}
	var updates []publication
	for _, property := range message.Data.Params {
		if property.DID != "" && property.DID != json.Number(did) || property.Code != nil && *property.Code != 0 {
			continue
		}
		if update, ok := robot.propertyUpdate(property.propertyKey, property.Value); ok {
			updates = append(updates, update)
		}
	}
	return updates
}

func movaVacuumState(value int) string {
	// Common states from MOVA Local's entity spec and State enum. Leave
	// unrecognized values alone rather than assuming the robot is idle.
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
