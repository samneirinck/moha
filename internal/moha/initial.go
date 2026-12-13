package moha

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"time"
)

var vacuumInitialKeys = []propertyKey{{2, 1}, {2, 2}, {3, 1}, {3, 2}, {4, 7}, {4, 25}}

const initialReadDelay = 4 * time.Second // Give the robot time to subscribe to /ctrl/ after connecting.

type initialProperties struct {
	did     string
	updates []publication
}

func readInitialVacuum(ctx context.Context, cfg config, robot movaRobot, results chan<- initialProperties) {
	timer := time.NewTimer(initialReadDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	var updates []publication
	for batch := range slices.Chunk(initialKeys(robot), 12) {
		requestCtx, cancel := context.WithTimeout(ctx, movaCommandTimeout)
		result, err := readMOVAProperties(requestCtx, cfg, batch)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("initial vacuum property read incomplete", "device_id", robot.did, "error", err)
		}
		updates = append(updates, initialVacuumUpdates(robot, result)...)
		if len(result) == 0 || ctx.Err() != nil {
			break
		}
	}
	select {
	case results <- initialProperties{cfg.MOVADeviceID, updates}:
	case <-ctx.Done():
	}
}

func initialKeys(robot movaRobot) []propertyKey {
	keys := slices.Clone(vacuumInitialKeys)
	profile := robot.profile()
	for _, s := range profile.sensors {
		keys = append(keys, propertyKey{s.siid, s.piid})
	}
	if profile.packedCleaningMode {
		keys = append(keys, cleaningGroupKey)
	}
	for _, setting := range profile.settings {
		keys = append(keys, setting.property)
	}
	return keys
}

func initialVacuumUpdates(robot movaRobot, result json.RawMessage) []publication {
	// Decode each entry separately so one unsupported property cannot hide the others.
	var rawItems []json.RawMessage
	if json.Unmarshal(result, &rawItems) != nil {
		return nil
	}
	var updates []publication
	for _, raw := range rawItems {
		var item struct {
			propertyKey
			DID   json.Number     `json:"did"`
			Value json.RawMessage `json:"value"`
			Code  *int            `json:"code"`
		}
		if json.Unmarshal(raw, &item) != nil || item.Code == nil || *item.Code != 0 || item.Value == nil ||
			(item.DID != "" && item.DID != json.Number(robot.did)) {
			continue
		}
		if update, ok := robot.propertyUpdate(item.propertyKey, item.Value); ok {
			updates = append(updates, update)
		}
	}
	return updates
}

func (robot movaRobot) propertyUpdate(key propertyKey, raw json.RawMessage) (publication, bool) {
	profile := robot.profile()
	for _, setting := range profile.settings {
		if key == setting.property {
			label, ok := setting.value(raw)
			if !ok {
				return publication{}, false
			}
			return publication{movaStateTopic(robot.did, setting.key), label, true}, true
		}
	}
	if profile.packedCleaningMode && key == cleaningGroupKey {
		group, ok := decodeCleaningGroup(raw)
		if !ok {
			return publication{}, false
		}
		return publication{movaStateTopic(robot.did, vacuumCleaningMode), v50CleaningModes[group&3], true}, true
	}
	for _, s := range profile.sensors {
		if key == (propertyKey{s.siid, s.piid}) {
			v, ok := s.decode(raw)
			if !ok {
				return publication{}, false
			}
			return publication{movaStateTopic(robot.did, s.key), v, true}, true
		}
	}
	var value *int
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return publication{}, false
	}
	return vacuumPropertyUpdate(robot.did, key, *value)
}

func vacuumPropertyUpdate(did string, key propertyKey, value int) (publication, bool) {
	var entity, payload string
	switch key {
	case propertyKey{2, 1}:
		if state := movaVacuumState(value); state != "" {
			entity, payload = "vacuum", `{"state":"`+state+`"}`
		}
	case propertyKey{2, 2}:
		if value >= 0 {
			entity, payload = "fault_code", strconv.Itoa(value)
		}
	case propertyKey{3, 1}:
		if value >= 0 && value <= 100 {
			entity, payload = "battery", strconv.Itoa(value)
		}
	case propertyKey{3, 2}:
		entity, payload = "charging_status", map[int]string{1: "charging", 2: "not_charging", 3: "charging_completed", 5: "returning_to_charge"}[value]
	case propertyKey{4, 7}:
		if value >= 0 {
			entity, payload = "task_status_code", strconv.Itoa(value)
		}
	case propertyKey{4, 25}:
		states := [...]string{"idle", "washing", "drying", "returning", "paused", "adding_water", "returning_to_drain", "returning_to_dry_mop"}
		if value >= 0 && value < len(states) {
			entity, payload = "dock_status", states[value]
		}
	}
	if payload == "" {
		return publication{}, false
	}
	return publication{movaStateTopic(did, entity), payload, true}, true
}
