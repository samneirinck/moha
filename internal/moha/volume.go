package moha

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// The V50 v108 VoiceAssistantPage slider writes Audio.PropVolume (7.1),
// min 1, max 100, step 1. Do not expose a generic property writer.
const volumeMin, volumeMax = 1, 100

func volumeCommandTopic(did string) string { return movaStateTopic(did, "volume/set") }
func volumeTarget(topic string, payload []byte, retained bool) (string, int) {
	rest, ok := strings.CutPrefix(topic, movaTopicPrefix)
	did, ok2 := strings.CutSuffix(rest, "/volume/set")
	if retained || !ok || !ok2 || !movaDIDPattern.MatchString(did) || len(payload) > 3 {
		return "", 0
	}
	n, err := strconv.ParseUint(string(payload), 10, 8)
	if err != nil || n < volumeMin || n > volumeMax {
		return "", 0
	}
	return did, int(n)
}

type volumeResult struct {
	did    string
	update publication
	err    error
}

func writeVolume(ctx context.Context, cfg config, level int) (publication, error) {
	if level < volumeMin || level > volumeMax {
		return publication{}, errors.New("volume out of range")
	}
	return writeVacuumIntProperty(ctx, cfg, propertyKey{7, 1}, int64(level), "volume")
}

func writeVacuumIntProperty(ctx context.Context, cfg config, key propertyKey, value int64, entity string) (publication, error) {
	return writeVacuumProperty(ctx, cfg, key, value, entity)
}

func writeVacuumProperty(ctx context.Context, cfg config, key propertyKey, value any, entity string) (publication, error) {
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
	updates := initialVacuumUpdates(movaRobot{did: cfg.MOVADeviceID, model: v50Model}, raw)
	if len(updates) != 1 || updates[0].topic != movaStateTopic(cfg.MOVADeviceID, entity) {
		return publication{}, errors.New("robot did not confirm the requested property")
	}
	return updates[0], nil
}
