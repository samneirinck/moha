package moha

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

const v50Model = "mova.vacuum.r2582a"

// Read-only scalar properties from the v108 plugin models. Keep MQTT codes numeric;
// discovery supplies the HA labels. Never publish the plugin's defaults.
type v50Sensor struct {
	siid, piid      uint16
	key, name, unit string
}

var v50Sensors = []v50Sensor{
	{4, 1, "work_mode_code", "Work mode code", ""},
	{4, 2, "cleaning_time", "Cleaning time", "min"}, {4, 3, "cleaned_area", "Cleaned area", "m²"},
	{4, 4, "suction_code", "Suction level code", ""}, {4, 6, "water_box_status", "Water box status code", ""},
	{4, 18, "extended_fault", "Extended fault code", ""}, {4, 20, "relocation_status", "Relocation status code", ""},
	{4, 35, "warning_code", "Warning code", ""}, {4, 41, "low_water_warning", "Low water warning code", ""},
	{5, 1, "dnd_status", "Do not disturb status code", ""}, {7, 1, "volume", "Volume", "%"},
	{6, 7, "multi_map_state", "Multi-map state code", ""},
	{9, 1, "main_brush_hours", "Main brush time left", "h"}, {9, 2, "main_brush_life", "Main brush life", "%"},
	{10, 1, "side_brush_hours", "Side brush time left", "h"}, {10, 2, "side_brush_life", "Side brush life", "%"},
	{11, 1, "filter_life", "Filter life", "%"}, {11, 2, "filter_hours", "Filter time left", "h"},
	{16, 1, "sensor_life", "Sensor maintenance life", "%"}, {16, 2, "sensor_hours", "Sensor maintenance time left", "h"},
	{30, 1, "wheel_hours", "Wheel maintenance time left", "h"}, {30, 2, "wheel_life", "Wheel maintenance life", "%"},
	{12, 1, "first_clean", "First clean", "timestamp"}, {12, 2, "total_cleaning_time", "Total cleaning time", "min"},
	{12, 3, "cleaning_count", "Cleaning count", ""}, {12, 4, "total_cleaned_area", "Total cleaned area", "m²"},
	{15, 5, "dust_collection_status", "Dust collection status code", ""},
	{27, 1, "clean_tank_status", "Clean water tank status code", ""}, {27, 2, "dirty_tank_status", "Dirty water tank status code", ""},
	{27, 3, "dust_bag_status", "Dust bag status code", ""}, {27, 4, "detergent_status", "Detergent status code", ""},
	{27, 5, "drain_status", "Water drain status code", ""}, {27, 9, "tank_install_status", "Tank installation status code", ""},
	{27, 15, "hot_water_status", "Hot water status code", ""}, {27, 17, "bag_drying_time_left", "Dust bag drying time left (raw)", ""},
	{27, 18, "bag_drying_status", "Dust bag drying status code", ""},
}

func (s v50Sensor) attributes() map[string]any {
	a := map[string]any{"name": s.name}
	switch s.unit {
	case "timestamp":
		a["device_class"] = "timestamp"
	case "":
	default:
		a["unit_of_measurement"] = s.unit
		a["state_class"] = "measurement"
		if s.unit == "min" || s.unit == "h" {
			a["device_class"] = "duration"
		}
	}
	return a
}

func (s v50Sensor) decode(raw json.RawMessage) (string, bool) {
	// These two properties have alternate wire types on the V50. Keep
	// publishing numeric codes so existing HA sensors and automations agree.
	switch s.key {
	case "dnd_status":
		switch string(raw) {
		case "false":
			return "0", true
		case "true":
			return "1", true
		}
	case "extended_fault":
		if len(raw) > 0 && raw[0] == '"' {
			var code string
			if json.Unmarshal(raw, &code) != nil {
				return "", false
			}
			// MessageHelperView splits simultaneous faults on commas.
			if len(code) > 255 {
				return "", false
			}
			parts := strings.Split(code, ",")
			for i, part := range parts {
				n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 63)
				if err != nil {
					return "", false
				}
				parts[i] = strconv.FormatUint(n, 10)
			}
			return strings.Join(parts, ","), true
		}
	}
	if s.unit == "m²" {
		var n *float64
		if json.Unmarshal(raw, &n) != nil || n == nil || *n < 0 || math.IsInf(*n, 0) {
			return "", false
		}
		return strconv.FormatFloat(*n, 'f', -1, 64), true
	}
	var n *int64
	if json.Unmarshal(raw, &n) != nil || n == nil || *n < 0 || (s.unit == "%" && *n > 100) {
		return "", false
	}
	if s.unit == "timestamp" {
		if *n == 0 || *n > 253402300799 {
			return "", false
		}
		return time.Unix(*n, 0).UTC().Format(time.RFC3339), true
	}
	return strconv.FormatInt(*n, 10), true
}
