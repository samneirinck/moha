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

func (robot movaRobot) writeVolume(ctx context.Context, cfg config, level int) (publication, error) {
	if level < volumeMin || level > volumeMax {
		return publication{}, errors.New("volume out of range")
	}
	return robot.writeVacuumProperty(ctx, cfg, propertyKey{7, 1}, int64(level), "volume")
}
