package moha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	findRobotAction     = "find-robot"
	playTestSoundAction = "play-test-sound"
)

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
