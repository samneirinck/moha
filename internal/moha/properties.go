package moha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

type propertyKey struct {
	SIID uint16 `json:"siid"`
	PIID uint16 `json:"piid"`
}

type propertyRequest struct {
	DID string `json:"did"`
	propertyKey
}

func readMOVAProperties(ctx context.Context, cfg config, keys []propertyKey) (json.RawMessage, error) {
	if len(keys) == 0 || len(keys) > 12 {
		return nil, errors.New("properties read requires 1–12 properties")
	}
	params := make([]propertyRequest, len(keys))
	for i, key := range keys {
		params[i] = propertyRequest{cfg.MOVADeviceID, key}
	}
	result, err := callMOVA(ctx, cfg, "get_properties", params)
	if err != nil {
		return nil, err
	}
	return result, checkPropertyResults(result, len(keys))
}

func (robot movaRobot) writeVacuumProperty(ctx context.Context, cfg config, key propertyKey, value any, entity string) (publication, error) {
	params := []struct {
		propertyRequest
		Value any `json:"value"`
	}{{propertyRequest{cfg.MOVADeviceID, key}, value}}
	result, err := callMOVA(ctx, cfg, "set_properties", params)
	if err != nil {
		return publication{}, err
	}
	if err := checkPropertyResults(result, 1); err != nil {
		return publication{}, err
	}
	// The write reply is only an acknowledgement. Display the actual setting.
	raw, err := readMOVAProperties(ctx, cfg, []propertyKey{key})
	if err != nil {
		return publication{}, err
	}
	updates := initialVacuumUpdates(robot, raw)
	if len(updates) != 1 || updates[0].topic != movaStateTopic(cfg.MOVADeviceID, entity) {
		return publication{}, errors.New("robot did not confirm the requested property")
	}
	return updates[0], nil
}

func checkPropertyResults(result json.RawMessage, expected int) error {
	var items []struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(result, &items); err != nil || items == nil {
		return errors.New("robot reply did not contain a get_properties result array")
	}
	if len(items) != expected {
		return fmt.Errorf("robot returned %d property results, expected %d", len(items), expected)
	}
	failed := 0
	for _, item := range items {
		if item.Code == nil || *item.Code != 0 {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d property reads did not succeed", failed, len(items))
	}
	return nil
}
