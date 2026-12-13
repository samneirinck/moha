// Package jsonvalue decodes field values used by the robot protocol.
package jsonvalue

import (
	"encoding/json"
	"strconv"
)

// Int accepts either a JSON integer or a decimal string.
func Int(raw json.RawMessage) (int, bool) {
	var n *int
	if json.Unmarshal(raw, &n) == nil && n != nil {
		return *n, true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return 0, false
	}
	i, err := strconv.Atoi(s)
	return i, err == nil
}
