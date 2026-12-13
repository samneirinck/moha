package moha

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// Read-only scalar properties from the v108 plugin models. Keep MQTT codes numeric;
// discovery supplies the HA labels. Never publish the plugin's defaults.
type scalarSensor struct {
	siid, piid      uint16
	key, name, unit string
}

func (s scalarSensor) attributes() map[string]any {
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

func (s scalarSensor) decode(raw json.RawMessage) (string, bool) {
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
