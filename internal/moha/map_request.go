package moha

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const (
	requestMapAction      = "request-map"
	requestSavedMapAction = "request-saved-map"
	mapPollDelay          = 5 * time.Second // v108 home screen refresh interval.
	mapPollLimit          = 3               // Follow-ups, not counting the initial request.
	mapCommandTimeout     = 25 * time.Second
)

// Request a full map frame, without starting cleaning or mapping.
func requestMap(ctx context.Context, cfg config) (json.RawMessage, error) {
	return pollMap(ctx, mapPollDelay, func(ctx context.Context, robotTime int64) (json.RawMessage, error) {
		input, err := json.Marshal(struct {
			RequestType int    `json:"req_type"`
			FrameType   string `json:"frame_type"`
			ForceType   int    `json:"force_type"`
			Time        int64  `json:"time,omitempty"`
		}{1, "I", 1, robotTime})
		if err != nil {
			return nil, err
		}
		// Bound each MQTT round trip as well as the entire CLI command.
		ctx, cancel := context.WithTimeout(ctx, movaCommandTimeout)
		defer cancel()
		return sendMapRequest(ctx, cfg, string(input))
	})
}

// The Android saved-map page requests a T frame once and waits separately
// for map metadata. An acknowledgement does not confirm upload delivery.
func requestSavedMap(ctx context.Context, cfg config) (json.RawMessage, error) {
	result, err := sendMapRequest(ctx, cfg, `{"frame_type":"T"}`)
	if err != nil {
		return nil, err
	}
	return result, checkActionResult(result)
}

func sendMapRequest(ctx context.Context, cfg config, input string) (json.RawMessage, error) {
	return callMOVA(ctx, cfg, "action", actionRequest{DID: cfg.MOVADeviceID, SIID: 6, AIID: 1, In: []actionInput{{PIID: 2, Value: input}}})
}

func pollMap(ctx context.Context, delay time.Duration, send func(context.Context, int64) (json.RawMessage, error)) (json.RawMessage, error) {
	var robotTime int64
	var last json.RawMessage
	for attempt := 0; attempt <= mapPollLimit; attempt++ {
		result, err := send(ctx, robotTime)
		if len(result) > 0 {
			last = result
		}
		if err != nil {
			return last, err
		}
		if err := checkActionResult(result); err != nil {
			return last, err
		}
		ready, stamp := mapOutput(result)
		if ready {
			return last, nil
		}
		if attempt == 0 {
			robotTime = stamp
		}
		if robotTime <= 0 {
			return last, errors.New("no map in reply and no robot timestamp to poll")
		}
		if attempt == mapPollLimit {
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return last, context.Cause(ctx)
		case <-timer.C:
		}
	}
	return last, errors.New("no inline map or object reference after follow-ups; check for a separate MQTT or HTTP delivery")
}

func mapOutput(result json.RawMessage) (ready bool, timestamp int64) {
	var reply struct {
		Out []struct {
			PIID  uint16          `json:"piid"`
			Value json.RawMessage `json:"value"`
		} `json:"out"`
	}
	if json.Unmarshal(result, &reply) != nil {
		return false, 0
	}
	for _, item := range reply.Out {
		switch item.PIID {
		case 1, 3: // Inline map data or uploaded object name.
			var text string
			if json.Unmarshal(item.Value, &text) == nil && text != "" {
				ready = true
			}
		case 5: // Use the robot's timestamp, not the host clock.
			if json.Unmarshal(item.Value, &timestamp) != nil {
				var text string
				if json.Unmarshal(item.Value, &text) == nil {
					timestamp, _ = strconv.ParseInt(text, 10, 64)
				}
			}
		}
	}
	return ready, timestamp
}
