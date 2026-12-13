package moha

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"moha/internal/jsonvalue"
)

const cleaningModeSuffix = "/cleaning_mode/set"
const vacuumCleaningMode = "cleaning_mode"

var cleaningGroupKey = propertyKey{4, 23}

// V50 mop-lift layout: the low two bits select the mode. Other bits hold
// wash and water settings and must not be changed by this control.
var v50CleaningModes = []string{"Vacuum and mop", "Mop", "Vacuum", "Mop after vacuuming"}

func cleaningModeTarget(topic string, payload []byte, retained bool) (string, int) {
	rest, prefix := strings.CutPrefix(topic, robotTopicPrefix)
	robotID, suffix := strings.CutSuffix(rest, cleaningModeSuffix)
	if retained || !prefix || !suffix || !robotIDPattern.MatchString(robotID) || len(payload) > 32 {
		return "", 0
	}
	for bits, name := range v50CleaningModes {
		if string(payload) == name {
			return robotID, bits
		}
	}
	return "", 0
}

func decodeCleaningGroup(raw json.RawMessage) (uint32, bool) {
	var group *uint32
	if json.Unmarshal(raw, &group) != nil || group == nil {
		return 0, false
	}
	return *group, true
}

func cleaningModeWrite(robotID string, result json.RawMessage, bits int) (uint32, error) {
	if bits < 0 || bits >= len(v50CleaningModes) {
		return 0, errors.New("invalid cleaning mode")
	}
	var fields []robotPropertyValue
	if json.Unmarshal(result, &fields) != nil {
		return 0, errors.New("cleaning mode settings unavailable")
	}
	var group uint32
	var haveGroup, idle, manual, notCustom bool
	for _, field := range fields {
		if field.Code == nil || *field.Code != 0 || field.RobotID != "" && string(field.RobotID) != robotID {
			continue
		}
		switch field.propertyKey {
		case cleaningGroupKey:
			group, haveGroup = decodeCleaningGroup(field.Value)
		case propertyKey{4, 7}:
			n, ok := jsonvalue.Int(field.Value)
			idle = ok && n == 0
		case propertyKey{4, 26}:
			n, ok := jsonvalue.Int(field.Value)
			notCustom = ok && n == 0 || string(field.Value) == "false"
		case propertyKey{4, 50}:
			mode, ok := smartHostMode(field.Value)
			manual = ok && mode == 0
		}
	}
	if !haveGroup {
		return 0, errors.New("could not read packed cleaning settings")
	}
	if !idle {
		return 0, errors.New("change cleaning mode only when no task is active")
	}
	if !manual || !notCustom {
		return 0, errors.New("manual cleaning mode requires CleanGenius and customized room cleaning to be off")
	}
	return (group &^ 3) | uint32(bits), nil
}

func (robot robotIdentity) setCleaningMode(ctx context.Context, cfg config, bits int) (publication, error) {
	result, err := readMOVAProperties(ctx, cfg, []propertyKey{cleaningGroupKey, {4, 7}, {4, 26}, {4, 50}})
	if result == nil && err != nil {
		return publication{}, err
	}
	value, err := cleaningModeWrite(cfg.RobotID, result, bits)
	if err != nil {
		return publication{}, err
	}
	return robot.writeVacuumProperty(ctx, cfg, cleaningGroupKey, int64(value), vacuumCleaningMode)
}
