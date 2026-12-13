package moha

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"time"

	"moha/internal/jsonvalue"
	"moha/internal/robotmap"
)

var vacuumFanSpeeds = []string{"quiet", "standard", "strong", "turbo"}

const (
	vacuumFanSuffix      = "/vacuum/fan_speed/set"
	vacuumSegmentsSuffix = "/vacuum/segments/set"
	vacuumCustomSuffix   = "/vacuum/send_command"
	vacuumLocate         = "locate"
	vacuumSpot           = "clean_spot"
	vacuumRequestMap     = "request_map"
	vacuumCleanSegment   = "clean_segment"
	vacuumFan            = "fan_speed"
)

// Select the command allowlist from the registered robot, never the payload.
func (registry *robotRegistry) vacuumTarget(topic string, payload []byte, retained bool) (string, vacuumCommand) {
	rest, ok := strings.CutPrefix(topic, robotTopicPrefix)
	if !ok {
		return "", vacuumCommand{}
	}
	robotID, _, _ := strings.Cut(rest, "/")
	robot, known := registry.robots[robotID]
	if !known || !robot.isVacuum() {
		return "", vacuumCommand{}
	}
	return robot.profile().parseVacuumControlCommand(topic, payload, retained)
}

func (profile robotProfile) parseVacuumControlCommand(topic string, payload []byte, retained bool) (string, vacuumCommand) {
	if retained || len(payload) > 2048 {
		return "", vacuumCommand{}
	}
	if robotID, commandName := vacuumCommandTarget(topic, payload, retained); robotID != "" && profile.vacuumEntityControls && (commandName != vacuumSpot || profile.maps) {
		return robotID, vacuumCommand{commandName: commandName}
	}
	if robotID, cmd := profile.appSettingTarget(topic, payload, retained); robotID != "" {
		return robotID, cmd
	}
	if robotID, bits := cleaningModeTarget(topic, payload, retained); profile.packedCleaningMode && robotID != "" {
		return robotID, vacuumCommand{commandName: vacuumCleaningMode, level: bits}
	}
	if !profile.vacuumEntityControls {
		return "", vacuumCommand{}
	}
	for _, suffix := range []string{vacuumFanSuffix, vacuumSegmentsSuffix, vacuumCustomSuffix} {
		rest, prefix := strings.CutPrefix(topic, robotTopicPrefix)
		robotID, ok := strings.CutSuffix(rest, suffix)
		if !prefix || !ok || !robotIDPattern.MatchString(robotID) {
			continue
		}
		if suffix != vacuumFanSuffix && !profile.maps {
			break
		}
		switch suffix {
		case vacuumFanSuffix:
			for level, name := range vacuumFanSpeeds {
				if string(payload) == name {
					return robotID, vacuumCommand{commandName: vacuumFan, level: level}
				}
			}
		case vacuumSegmentsSuffix:
			if ids := parseRoomIDs(payload); ids != nil {
				return robotID, vacuumCommand{commandName: vacuumCleanSegment, rooms: ids, repeats: 1}
			}
		case vacuumCustomSuffix:
			if string(payload) == vacuumRequestMap {
				return robotID, vacuumCommand{commandName: vacuumRequestMap}
			}
			var req struct {
				Command  string          `json:"command"`
				Segments json.RawMessage `json:"segments"`
				Repeats  *int            `json:"repeats"`
			}
			if !strictJSON(payload, &req) {
				break
			}
			if req.Command == vacuumRequestMap && req.Segments == nil && req.Repeats == nil {
				return robotID, vacuumCommand{commandName: vacuumRequestMap}
			}
			if req.Command == vacuumCleanSegment {
				repeats := 1
				if req.Repeats != nil {
					repeats = *req.Repeats
				}
				if ids := parseRoomIDs(req.Segments); ids != nil && repeats >= 1 && repeats <= 3 {
					return robotID, vacuumCommand{commandName: vacuumCleanSegment, rooms: ids, repeats: repeats}
				}
			}
		}
		break
	}
	return "", vacuumCommand{}
}

func strictJSON(raw []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(json.RawMessage)) == io.EOF
}

func parseRoomIDs(raw []byte) []int {
	var fields []json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 || len(fields) > 32 {
		return nil
	}
	ids := make([]int, 0, len(fields))
	var seen [64]bool
	for _, f := range fields {
		id, ok := jsonvalue.Int(f)
		if !ok || id < 1 || id > 63 || seen[id] {
			return nil
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

type vacuumCommand struct {
	commandName string
	level       int
	setting     int
	rooms       []int
	repeats     int
	mapMD5      string
	pose        robotmap.Pose
}

func (cmd *vacuumCommand) bindRooms(saved cachedSavedMap) bool {
	if saved.md5 == "" {
		return false
	}
	for _, id := range cmd.rooms {
		if _, ok := saved.rooms[strconv.Itoa(id)]; !ok {
			return false
		}
	}
	cmd.mapMD5 = saved.md5
	return true
}

func savedMapMD5(raw []byte) string {
	sum := md5.Sum(raw) // Compare the robot's map version, not an authentication check.
	return hex.EncodeToString(sum[:])
}

func (cmd *vacuumCommand) bindSpot(saved cachedSavedMap, state *vacuumEntityState, live *liveMapState, now time.Time) bool {
	if saved.md5 == "" || state.State == nil || (*state.State != "idle" && *state.State != "paused") ||
		live == nil || now.Sub(live.poseAt) > 8*time.Second {
		return false
	}
	if !saved.frame.ContainsPose(live.pose) {
		return false
	}
	cmd.mapMD5, cmd.pose = saved.md5, live.pose
	return true
}

// Check the robot's active map reference before an action that names room IDs or coordinates.
// A locally cached floor plan may outlive a map switch or edit on the robot.
func localizedCleanRequest(robotID string, cmd vacuumCommand, raw json.RawMessage) (actionRequest, error) {
	var fields []robotPropertyValue
	if json.Unmarshal(raw, &fields) != nil {
		return actionRequest{}, errors.New("active map metadata not available")
	}
	var activeMD5 string
	suction, water := 1, 2
	for _, field := range fields {
		if field.Code == nil || *field.Code != 0 || field.RobotID != "" && string(field.RobotID) != robotID {
			continue
		}
		switch field.propertyKey {
		case propertyKey{6, 8}:
			if hash := mapReferenceMD5(field.Value); hash != "" {
				if activeMD5 != "" && activeMD5 != hash {
					return actionRequest{}, errors.New("robot returned conflicting active map checksums")
				}
				activeMD5 = hash
			}
		case propertyKey{4, 4}:
			if val, ok := jsonvalue.Int(field.Value); ok && val >= 0 && val < len(vacuumFanSpeeds) {
				suction = val
			}
		case propertyKey{28, 1}:
			if val, ok := jsonvalue.Int(field.Value); ok && val >= 0 {
				switch {
				case val < 6:
					water = 1
				case val > 26:
					water = 3
				}
			}
		}
	}
	if activeMD5 == "" {
		return actionRequest{}, errors.New("robot property 6.8 did not return a valid active map checksum")
	}
	if !strings.EqualFold(activeMD5, cmd.mapMD5) {
		return actionRequest{}, fmt.Errorf("local /9 checksum %s differs from robot 6.8 checksum %s; refresh the local copy before cleaning", cmd.mapMD5, activeMD5)
	}
	if cmd.commandName == vacuumSpot {
		data, err := json.Marshal(map[string][][5]int{"points": {{cmd.pose.X, cmd.pose.Y, 1, suction, water}}})
		if err != nil {
			return actionRequest{}, err
		}
		return actionRequest{RobotID: robotID, SIID: 4, AIID: 1, In: []actionInput{{PIID: 1, Value: 20}, {PIID: 10, Value: string(data)}}}, nil
	}
	selects := make([][5]int, 0, len(cmd.rooms))
	for _, id := range cmd.rooms {
		selects = append(selects, [5]int{id, cmd.repeats, suction, water, 1})
	}
	data, err := json.Marshal(map[string][][5]int{"selects": selects})
	if err != nil {
		return actionRequest{}, err
	}
	return actionRequest{RobotID: robotID, SIID: 4, AIID: 1, In: []actionInput{{PIID: 1, Value: 18}, {PIID: 10, Value: string(data)}}}, nil
}

func mapReferenceMD5(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		raw = json.RawMessage(text)
	}
	var ref struct {
		MD5 string `json:"md5"`
	}
	if json.Unmarshal(raw, &ref) != nil || len(ref.MD5) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(ref.MD5); err != nil {
		return ""
	}
	return strings.ToLower(ref.MD5)
}

func (robot robotIdentity) applyVacuumCommand(ctx context.Context, cfg config, cmd vacuumCommand) (publication, json.RawMessage, error) {
	switch cmd.commandName {
	case vacuumFan:
		update, err := robot.writeVacuumProperty(ctx, cfg, propertyKey{4, 4}, int64(cmd.level), "suction_code")
		return update, nil, err
	case vacuumAppSetting:
		update, err := robot.setAppSetting(ctx, cfg, cmd)
		return update, nil, err
	case vacuumCleaningMode:
		update, err := robot.setCleaningMode(ctx, cfg, cmd.level)
		return update, nil, err
	case vacuumRequestMap:
		result, err := sendMapRequest(ctx, cfg, liveMapInput)
		if err == nil {
			err = checkActionResult(result)
		}
		return publication{}, result, err
	case vacuumCleanSegment, vacuumSpot:
		raw, err := readMOVAProperties(ctx, cfg, []propertyKey{{6, 8}, {4, 4}, {28, 1}})
		if raw == nil {
			return publication{}, nil, err
		}
		req, err := localizedCleanRequest(cfg.RobotID, cmd, raw)
		if err != nil {
			return publication{}, nil, err
		}
		result, err := callMOVA(ctx, cfg, "action", req)
		if err == nil {
			err = checkActionResult(result)
		}
		return publication{}, nil, err
	default:
		return publication{}, nil, sendVacuumCommand(ctx, cfg, cmd.commandName)
	}
}

type vacuumEntityState struct {
	State    *string           `json:"state"`
	FanSpeed string            `json:"fan_speed,omitempty"`
	Segments map[string]string `json:"segments"`
}

func (s *vacuumEntityState) observe(robotID string, p publication) bool {
	switch p.topic {
	case robotStateTopic(robotID, "vacuum"):
		var state struct {
			State *string `json:"state"`
		}
		if json.Unmarshal([]byte(p.payload), &state) != nil {
			return false
		}
		s.State = state.State
	case robotStateTopic(robotID, "suction_code"):
		level, err := strconv.Atoi(p.payload)
		if err != nil || level < 0 || level >= len(vacuumFanSpeeds) {
			return false
		}
		s.FanSpeed = vacuumFanSpeeds[level]
	default:
		return false
	}
	return true
}

func (s *vacuumEntityState) setRooms(rooms map[string]string) bool {
	if maps.Equal(s.Segments, rooms) {
		return false
	}
	s.Segments = rooms
	return true
}

func (s *vacuumEntityState) publication(robotID string) publication {
	if s.Segments == nil {
		s.Segments = make(map[string]string)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return publication{robotStateTopic(robotID, "vacuum"), string(raw), true}
}
