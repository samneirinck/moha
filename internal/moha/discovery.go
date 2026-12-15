package moha

import (
	"encoding/json"
	"strings"
)

func homeAssistantDeviceInfo(robot robotIdentity, valetudo bool) map[string]any {
	robotID := robot.robotID
	device := "moha_mova_" + robotID
	manufacturer := "MOVA"
	if strings.HasPrefix(robot.model, "dreame.") {
		manufacturer = "Dreame"
	}
	name := robot.model
	if name == "" {
		name = manufacturer + " " + robotID
	}
	deviceInfo := map[string]any{"identifiers": []string{device}, "name": name, "manufacturer": manufacturer}
	if robot.model != "" {
		deviceInfo["model"] = robot.model
	}
	if robot.profile().maps {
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

func homeAssistantDiscovery(robot robotIdentity, availability string, valetudo bool) []publication {
	robotID := robot.robotID
	device := "moha_mova_" + robotID
	var messages []publication
	profile := robot.profile()
	valetudo = valetudo && profile.maps
	if valetudo {
		messages = append(messages, legacyValetudoClear(robotID)...)
		messages = append(messages, publication{valetudoStateTopic(robotID), "ready", true})
	}
	deviceInfo := homeAssistantDeviceInfo(robot, valetudo)
	type entityConfig struct {
		component, key string
		attrs          map[string]any
	}
	// Identity and firmware are shared; do not assume vacuum properties or actions on a mower.
	entities := []entityConfig{{"sensor", "firmware", map[string]any{"name": "Firmware", "entity_category": "diagnostic"}}}
	if robot.isVacuum() {
		vacuumAttrs := map[string]any{"name": nil, "supported_features": []string{}}
		if profile.vacuumEntityControls {
			features := []string{"start", "pause", "stop", "return_home", "locate", "status", "fan_speed"}
			if profile.maps {
				features = append(features, "send_command", "clean_spot")
				vacuumAttrs["payload_clean_spot"] = vacuumSpot
				vacuumAttrs["clean_segments_command_topic"] = robotTopicPrefix + robotID + vacuumSegmentsSuffix
				vacuumAttrs["send_command_topic"] = robotTopicPrefix + robotID + vacuumCustomSuffix
			}
			vacuumAttrs["supported_features"] = features
			vacuumAttrs["command_topic"] = vacuumCommandTopic(robotID)
			vacuumAttrs["payload_start"] = vacuumStart
			vacuumAttrs["payload_pause"] = vacuumPause
			vacuumAttrs["payload_stop"] = vacuumStop
			vacuumAttrs["payload_locate"] = vacuumLocate
			vacuumAttrs["fan_speed_list"] = vacuumFanSpeeds
			vacuumAttrs["set_fan_speed_topic"] = robotTopicPrefix + robotID + vacuumFanSuffix
			vacuumAttrs["payload_return_to_base"] = vacuumDock
			vacuumAttrs["retain"] = false
		}
		entities = append(entities, entityConfig{"vacuum", "vacuum", vacuumAttrs},
			entityConfig{"sensor", "battery", map[string]any{
				"name": "Battery", "device_class": "battery", "state_class": "measurement", "unit_of_measurement": "%",
			}},
			entityConfig{"button", "find_robot", map[string]any{
				"name": "Find Robot", "device_class": "identify", "command_topic": findRobotCommandTopic(robotID),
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
	if profile.packedCleaningMode {
		entities = append(entities, entityConfig{"select", vacuumCleaningMode, map[string]any{
			"name": "Cleaning mode", "options": v50CleaningModes, "entity_category": "config",
			"command_topic": robotTopicPrefix + robotID + cleaningModeSuffix, "retain": false, "optimistic": false,
		}})
	}
	for _, setting := range profile.settings {
		component, attrs := setting.discovery(robotID)
		entities = append(entities, entityConfig{component, setting.key, attrs})
	}
	if profile.speakerVolume {
		// Keep sensor.volume for existing dashboards. The number reads the same
		// confirmed state and has its own discovery identity.
		entities = append(entities, entityConfig{"number", "speaker_volume", map[string]any{
			"name": "Speaker volume", "icon": "mdi:volume-high", "min": volumeMin, "max": volumeMax, "step": 1, "mode": "slider", "unit_of_measurement": "%",
			"command_topic": volumeCommandTopic(robotID), "command_template": "{{ value | int }}", "retain": false, "optimistic": false, "state_topic": robotStateTopic(robotID, "volume"),
		}})
	}
	for _, s := range profile.sensors {
		entities = append(entities, entityConfig{"sensor", s.key, s.attributes()})
	}
	for _, entity := range entities {
		if labels := profile.labels[entity.key]; labels != nil {
			name := strings.TrimSuffix(strings.TrimSuffix(entity.attrs["name"].(string), " code"), " Code")
			entity.attrs["name"] = name
			entity.attrs["value_template"] = labels.valueTemplate(entity.key == "extended_fault")
			entity.attrs["json_attributes_topic"] = robotStateTopic(robotID, entity.key)
			entity.attrs["json_attributes_template"] = "{{ {'raw_code': value | string} | to_json }}"
		}
		entity.attrs["unique_id"] = device + "_" + entity.key
		if entity.component != "button" && entity.attrs["state_topic"] == nil {
			entity.attrs["state_topic"] = robotStateTopic(robotID, entity.key)
		}
		if valetudo && entity.key == "vacuum" {
			// MQTT Vacuum Camera derives the map prefix from the vacuum's
			// first subscription. Keep the existing service LWT as well.
			entity.attrs["availability_mode"] = "all"
			entity.attrs["availability"] = []map[string]string{
				{"topic": valetudoStateTopic(robotID), "payload_available": "ready", "payload_not_available": "lost"},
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
