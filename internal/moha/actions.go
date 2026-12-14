package moha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	findRobotAction     = "find-robot"
	playTestSoundAction = "play-test-sound"
	findRobotPress      = "PRESS"
	findRobotSuffix     = "/find_robot/set"
	findRobotCooldown   = 3 * time.Second
)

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

// findRobotRequests suppresses repeats per robot, without blocking the MQTT loop.
type findRobotRequests map[string]findRobotRequest

type findRobotRequest struct {
	started time.Time
	done    chan struct{}
}

func (requests findRobotRequests) begin(robotID string, now time.Time) (chan struct{}, bool) {
	if previous, exists := requests[robotID]; exists {
		if now.Sub(previous.started) < findRobotCooldown {
			return nil, false
		}
		select {
		case <-previous.done:
		default:
			return nil, false
		}
	}
	done := make(chan struct{})
	requests[robotID] = findRobotRequest{started: now, done: done}
	return done, true
}

// Use the same one-shot request as the CLI without blocking the discovery and status loop.
func runFindRobotPress(ctx context.Context, cfg config, done chan<- struct{}) {
	defer close(done)
	requestCtx, cancel := context.WithTimeout(ctx, movaCommandTimeout)
	defer cancel()
	if _, err := findRobot(requestCtx, cfg); err != nil {
		if ctx.Err() == nil {
			slog.Warn("Find Robot request failed", "device_id", cfg.RobotID, "error", err)
		}
		return
	}
	slog.Info("Find Robot accepted", "device_id", cfg.RobotID)
}

type actionInput struct {
	PIID  uint16 `json:"piid"`
	Value any    `json:"value"`
}

type actionRequest struct {
	RobotID string        `json:"did"`
	SIID    uint16        `json:"siid"`
	AIID    uint16        `json:"aiid"`
	In      []actionInput `json:"in,omitempty"`
}

func findRobot(ctx context.Context, cfg config) (json.RawMessage, error) {
	return callAudioAction(ctx, cfg, 1)
}

func playTestSound(ctx context.Context, cfg config) (json.RawMessage, error) {
	return callAudioAction(ctx, cfg, 2)
}

func callAudioAction(ctx context.Context, cfg config, aiid uint16) (json.RawMessage, error) {
	result, err := callMOVA(ctx, cfg, "action", actionRequest{
		RobotID: cfg.RobotID, SIID: 7, AIID: aiid,
	})
	if err != nil {
		return nil, err
	}
	return result, checkActionResult(result)
}

func checkActionResult(result json.RawMessage) error {
	var reply struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(result, &reply); err != nil || reply.Code == nil {
		return errors.New("robot reply did not contain an action result code")
	}
	if *reply.Code != 0 {
		return fmt.Errorf("robot rejected the action (code %d)", *reply.Code)
	}
	return nil
}
