package moha

import (
	"context"
	"errors"
	"strings"
)

const (
	vacuumStart         = "start"
	vacuumPause         = "pause"
	vacuumStop          = "stop"
	vacuumDock          = "return_to_base"
	vacuumCommandSuffix = "/vacuum/set"
)

func vacuumCommandTopic(robotID string) string {
	return robotTopicPrefix + robotID + vacuumCommandSuffix
}

func vacuumCommandTarget(topic string, payload []byte, retained bool) (string, string) {
	rest, ok := strings.CutPrefix(topic, robotTopicPrefix)
	robotID, hasSuffix := strings.CutSuffix(rest, vacuumCommandSuffix)
	if retained || !ok || !hasSuffix || !robotIDPattern.MatchString(robotID) || len(payload) > len(vacuumDock) {
		return "", ""
	}
	switch commandName := string(payload); commandName {
	case vacuumStart, vacuumPause, vacuumStop, vacuumDock, vacuumLocate, vacuumSpot:
		return robotID, commandName
	default:
		return "", ""
	}
}

// Fixed V50 commands. Never accept arbitrary action IDs, inputs or map edits.
func vacuumAction(robotID, commandName string) (actionRequest, bool) {
	req := actionRequest{RobotID: robotID}
	switch commandName {
	case vacuumStart:
		req.SIID, req.AIID = 2, 1
	case vacuumPause:
		req.SIID, req.AIID = 2, 2
	case vacuumStop:
		req.SIID, req.AIID = 4, 2
	case vacuumDock:
		req.SIID, req.AIID = 3, 1
	case vacuumLocate:
		req.SIID, req.AIID = 7, 1
	default:
		return actionRequest{}, false
	}
	return req, true
}

func sendVacuumCommand(ctx context.Context, cfg config, commandName string) error {
	req, ok := vacuumAction(cfg.RobotID, commandName)
	if !ok {
		return errors.New("unsupported vacuum command")
	}
	result, err := callMOVA(ctx, cfg, "action", req)
	if err != nil {
		return err
	}
	return checkActionResult(result)
}

// One in-flight command per robot. Don't queue movement starts.
// A pending stop takes precedence over dock, which takes precedence over pause.
func queueVacuumCommand(pending, commandName string) string {
	if commandName == vacuumStop || (commandName == vacuumDock && (pending == "" || pending == vacuumPause)) || (commandName == vacuumPause && pending == "") {
		return commandName
	}
	return pending
}
