package moha

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"time"
)

var baseVacuumPropertyKeys = []propertyKey{{2, 1}, {2, 2}, {3, 1}, {3, 2}, {4, 7}, {4, 25}}

var mopPadAttachmentKey = propertyKey{4, 53}

const startupReadDelay = 4 * time.Second // Give the robot time to subscribe to /ctrl/ after connecting.

type startupPropertyRead struct {
	robotID string
	updates []publication
}

// startupReads tracks which state topics received newer updates while a
// startup snapshot was in flight. A nil entry marks a completed read.
type startupReads map[string]map[string]bool

func (reads startupReads) begin(robot robotIdentity) bool {
	if _, attempted := reads[robot.robotID]; attempted || !robot.isVacuum() {
		return false
	}
	reads[robot.robotID] = make(map[string]bool)
	return true
}

func (reads startupReads) recordUpdate(robotID, topic string) {
	if newer := reads[robotID]; newer != nil {
		newer[topic] = true
	}
}

func (reads startupReads) finish(read startupPropertyRead) []publication {
	newer, attempted := reads[read.robotID]
	if !attempted || newer == nil {
		return nil
	}
	reads[read.robotID] = nil
	return slices.DeleteFunc(read.updates, func(update publication) bool {
		return newer[update.topic]
	})
}

func readStartupProperties(ctx context.Context, cfg config, robot robotIdentity, results chan<- startupPropertyRead) {
	timer := time.NewTimer(startupReadDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	var updates []publication
	for batch := range slices.Chunk(startupPropertyKeys(robot), 12) {
		requestCtx, cancel := context.WithTimeout(ctx, movaCommandTimeout)
		result, err := readMOVAProperties(requestCtx, cfg, batch)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("startup property read incomplete", "device_id", robot.robotID, "error", err)
		}
		updates = append(updates, propertyReadStateUpdates(robot, result)...)
		if len(result) == 0 || ctx.Err() != nil {
			break
		}
	}
	select {
	case results <- startupPropertyRead{cfg.RobotID, updates}:
	case <-ctx.Done():
	}
}

func startupPropertyKeys(robot robotIdentity) []propertyKey {
	keys := slices.Clone(baseVacuumPropertyKeys)
	profile := robot.profile()
	for _, s := range profile.sensors {
		keys = append(keys, propertyKey{s.siid, s.piid})
	}
	if profile.packedCleaningMode {
		keys = append(keys, cleaningGroupKey)
	}
	if profile.mopPadAttachment {
		keys = append(keys, mopPadAttachmentKey)
	}
	for _, setting := range profile.settings {
		keys = append(keys, setting.property)
	}
	return keys
}

func propertyReadStateUpdates(robot robotIdentity, result json.RawMessage) []publication {
	// Decode each entry separately so one unsupported property cannot hide the others.
	var rawItems []json.RawMessage
	if json.Unmarshal(result, &rawItems) != nil {
		return nil
	}
	var updates []publication
	for _, raw := range rawItems {
		var item robotPropertyValue
		if json.Unmarshal(raw, &item) != nil || !item.isReadSuccessFor(robot.robotID) || item.Value == nil {
			continue
		}
		if update, ok := robot.propertyUpdate(item.propertyKey, item.Value); ok {
			updates = append(updates, update)
		}
	}
	return updates
}

func (robot robotIdentity) propertyUpdate(key propertyKey, raw json.RawMessage) (publication, bool) {
	profile := robot.profile()
	if profile.mopPadAttachment && key == mopPadAttachmentKey {
		var attachment *int
		if json.Unmarshal(raw, &attachment) != nil || attachment == nil || *attachment < 0 {
			return publication{}, false
		}
		return publication{robotStateTopic(robot.robotID, "mop_pad_attached"), strconv.FormatBool(*attachment == 0), true}, true
	}
	for _, setting := range profile.settings {
		if key == setting.property {
			label, ok := setting.value(raw)
			if !ok {
				return publication{}, false
			}
			return publication{robotStateTopic(robot.robotID, setting.key), label, true}, true
		}
	}
	if profile.packedCleaningMode && key == cleaningGroupKey {
		group, ok := decodeCleaningGroup(raw)
		if !ok {
			return publication{}, false
		}
		return publication{robotStateTopic(robot.robotID, vacuumCleaningMode), v50CleaningModes[group&3], true}, true
	}
	for _, s := range profile.sensors {
		if key == (propertyKey{s.siid, s.piid}) {
			v, ok := s.decode(raw)
			if !ok {
				return publication{}, false
			}
			return publication{robotStateTopic(robot.robotID, s.key), v, true}, true
		}
	}
	var value *int
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return publication{}, false
	}
	return vacuumPropertyUpdate(robot.robotID, key, *value)
}

func vacuumPropertyUpdate(robotID string, key propertyKey, value int) (publication, bool) {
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
	return publication{robotStateTopic(robotID, entity), payload, true}, true
}
