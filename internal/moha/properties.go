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
