package moha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// propertyKey identifies a property by its service ID and property ID (SIID.PIID).
type propertyKey struct {
	SIID uint16 `json:"siid"`
	PIID uint16 `json:"piid"`
}

type propertyRequest struct {
	RobotID string `json:"did"`
	propertyKey
}

// robotPropertyValue is an entry in a property read reply or a properties_changed message.
// A change message may omit the result code; a read reply must report success explicitly.
type robotPropertyValue struct {
	propertyKey
	RobotID json.Number     `json:"did"`
	Code    *int            `json:"code"`
	Value   json.RawMessage `json:"value"`
}

func (p robotPropertyValue) belongsTo(robotID string) bool {
	return p.RobotID == "" || string(p.RobotID) == robotID
}

func (p robotPropertyValue) isReadSuccessFor(robotID string) bool {
	return p.belongsTo(robotID) && p.Code != nil && *p.Code == 0
}

func (p robotPropertyValue) isChangeFor(robotID string) bool {
	return p.belongsTo(robotID) && (p.Code == nil || *p.Code == 0)
}

func readMOVAProperties(ctx context.Context, cfg config, keys []propertyKey) (json.RawMessage, error) {
	if len(keys) == 0 || len(keys) > 12 {
		return nil, errors.New("properties read requires 1–12 properties")
	}
	params := make([]propertyRequest, len(keys))
	for i, key := range keys {
		params[i] = propertyRequest{cfg.RobotID, key}
	}
	result, err := callMOVA(ctx, cfg, "get_properties", params)
	if err != nil {
		return nil, err
	}
	return result, checkPropertyResults(result, len(keys))
}

func (robot robotIdentity) writeVacuumProperty(ctx context.Context, cfg config, key propertyKey, value any, entity string) (publication, error) {
	params := []struct {
		propertyRequest
		Value any `json:"value"`
	}{{propertyRequest{cfg.RobotID, key}, value}}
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
	updates := propertyReadStateUpdates(robot, raw)
	if len(updates) != 1 || updates[0].topic != robotStateTopic(cfg.RobotID, entity) {
		return publication{}, errors.New("robot did not confirm the requested property")
	}
	return updates[0], nil
}

func checkPropertyResults(result json.RawMessage, expected int) error {
	var items []struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(result, &items); err != nil || items == nil {
		return errors.New("robot reply did not contain a property result array")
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
		return fmt.Errorf("%d of %d property results did not report success", failed, len(items))
	}
	return nil
}
