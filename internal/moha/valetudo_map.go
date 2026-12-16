package moha

import (
	"encoding/json"
	"strconv"
)

// MQTT Vacuum Camera uses the second topic component as its room-store
// key and the last as its settings key. A two-component base keeps them equal.
func valetudoTopic(robotID, property string) string {
	return "moha-map/" + robotID + "/" + property
}

func valetudoStateTopic(robotID string) string { return valetudoTopic(robotID, "$state") }

func valetudoMapPublication(robotID string, payload []byte) publication {
	return publication{valetudoTopic(robotID, "MapData/map-data"), string(payload), true}
}

func valetudoMapPublications(robotID string, payload, segments []byte) []publication {
	return []publication{
		{valetudoTopic(robotID, "MapData/segments"), string(segments), true},
		valetudoMapPublication(robotID, payload),
	}
}

// Mirror confirmed robot telemetry for the camera's status overlay.
func valetudoTelemetry(robotID string, update publication) (publication, bool) {
	var property, payload string
	switch update.topic {
	case robotStateTopic(robotID, "vacuum"):
		var state struct {
			State string `json:"state"`
		}
		if json.Unmarshal([]byte(update.payload), &state) == nil && state.State != "" {
			property, payload = "StatusStateAttribute/status", state.State
			// MQTT Vacuum Camera's renderer rotates the robot marker when
			// docked, even if the frame has no marker. Send idle on the
			// camera feed so it can render Moha's marker-free docked map.
			if payload == "docked" {
				payload = "idle"
			}
		}
	case robotStateTopic(robotID, "battery"):
		property, payload = "BatteryStateAttribute/level", update.payload
	case robotStateTopic(robotID, "fault_code"):
		if code, err := strconv.Atoi(update.payload); err == nil {
			property = "StatusStateAttribute/error_description"
			if code != 0 {
				payload = v50Faults[code]
				if payload == "" {
					payload = "Robot fault " + update.payload
				}
			}
		}
	case robotStateTopic(robotID, "mop_pad_attached"):
		property, payload = "AttachmentStateAttribute/mop", update.payload
	case robotStateTopic(robotID, vacuumCleaningMode):
		switch update.payload {
		case "Vacuum":
			payload = "vacuum"
		case "Mop":
			payload = "mop"
		case "Vacuum and mop":
			payload = "vacuum_and_mop"
		case "Mop after vacuuming":
			payload = "vacuum_then_mop"
		}
		if payload != "" {
			property = "OperationModeControlCapability/preset"
		}
	case robotStateTopic(robotID, "dock_status"):
		property, payload = "DockStatusStateAttribute/status", update.payload
		if payload == "washing" {
			payload = "cleaning" // Valetudo's status for washing mop pads.
		}
	}
	if property == "" {
		return publication{}, false
	}
	return publication{valetudoTopic(robotID, property), payload, true}, true
}

// Remove retained data from the old three-component camera base on upgrade.
func legacyValetudoClear(robotID string) []publication {
	return []publication{
		{robotStateTopic(robotID, "$state"), "", true},
		{robotStateTopic(robotID, "MapData/segments"), "", true},
		{robotStateTopic(robotID, "MapData/map-data"), "", true},
	}
}
