package moha

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"moha/internal/robotmap"
)

const liveMapPoseTTL = 25 * time.Second
const liveMapPollInterval = 10 * time.Second
const liveMapInput = `{"req_type":1,"frame_type":"I","force_type":1}`

type liveMapState struct {
	pose            robotmap.Pose
	poseAt          time.Time
	poseClearedAt   time.Time
	refAt           time.Time
	slot            string
	file            os.FileInfo
	lastPoll        time.Time
	active, polling bool
}

func (s *savedMapWatcher) liveFor(robotID string) *liveMapState {
	if s.live == nil {
		s.live = make(map[string]*liveMapState)
	}
	if s.live[robotID] == nil {
		s.live[robotID] = &liveMapState{}
	}
	return s.live[robotID]
}

// beginPoll schedules at most one poll at a time and prefers recent pushes.
func (l *liveMapState) beginPoll(now time.Time) bool {
	if l == nil || !l.active || l.polling || now.Sub(l.lastPoll) < liveMapPollInterval {
		return false
	}
	if l.current(now).Valid && now.Sub(l.poseAt) < liveMapPollInterval {
		return false
	}
	l.lastPoll, l.polling = now, true
	return true
}

// canApplyReply prevents a solicited reply from replacing a newer pose or upload reference.
func (l *liveMapState) canApplyReply(requestStarted time.Time) bool {
	return !l.poseAt.After(requestStarted) && !l.refAt.After(requestStarted) &&
		!l.poseClearedAt.After(requestStarted)
}

func (l *liveMapState) current(now time.Time) robotmap.Pose {
	if l.poseAt.IsZero() || now.Sub(l.poseAt) >= liveMapPoseTTL {
		return robotmap.Pose{}
	}
	return l.pose
}

func (l *liveMapState) accept(encoded string, when time.Time) bool {
	if when.Before(l.poseAt) {
		return false
	}
	pose, err := robotmap.DecodeLivePose(encoded)
	if err != nil {
		return false
	}
	l.pose, l.poseAt = pose, when
	return true
}

// A live upload is only used when the robot actually names the slot. The
// disk path is built from the validated robot ID and slot, never the object key.
func liveMapSlot(robotID, name string) string {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "ali_dreame" || parts[2] != robotID || !robotIDPattern.MatchString(robotID) {
		return ""
	}
	if v, err := strconv.Atoi(parts[3]); err != nil || v < 0 || v > 7 || strconv.Itoa(v) != parts[3] {
		return ""
	}
	return parts[3]
}

func (s *savedMapWatcher) readLiveUpload(robotID string, now time.Time) {
	l := s.live[robotID]
	if l == nil || l.slot == "" || now.Sub(l.refAt) >= liveMapPoseTTL {
		return
	}
	path := filepath.Join(s.dir, robotID, l.slot)
	info, err := os.Stat(path)
	if err != nil || info.ModTime().Before(l.refAt.Add(-5*time.Second)) || !info.ModTime().After(now.Add(-liveMapPoseTTL)) || sameMapFile(info, l.file) {
		return
	}
	l.file = info
	raw, err := readSavedMapFile(path, info)
	if err == nil {
		l.accept(string(raw), info.ModTime())
	}
}

func (s *savedMapWatcher) observeMapPush(traffic robotMessage, now time.Time) {
	if s.dir == "" || !traffic.robot.profile().maps || traffic.method != "properties_changed" {
		return
	}
	// Decode each entry separately so a malformed property cannot hide the map.
	var fields []json.RawMessage
	if json.Unmarshal(traffic.params, &fields) != nil {
		return
	}
	for _, raw := range fields {
		var entry robotPropertyValue
		if json.Unmarshal(raw, &entry) != nil || entry.SIID != 6 || !entry.isChangeFor(traffic.robot.robotID) {
			continue
		}
		s.observeMapField(traffic.robot.robotID, entry.PIID, entry.Value, now)
	}
}

func (s *savedMapWatcher) observeMapField(robotID string, piid uint16, raw json.RawMessage, now time.Time) {
	if piid != 1 && piid != 3 {
		return
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" {
		return
	}
	l := s.liveFor(robotID)
	if piid == 1 {
		l.accept(value, now)
		return
	}
	if slot := liveMapSlot(robotID, value); slot != "" {
		l.slot, l.refAt = slot, now
	}
}

func (s *savedMapWatcher) observeMapReply(robotID string, result json.RawMessage, now time.Time) {
	if checkActionResult(result) != nil {
		return
	}
	var reply struct {
		Out []actionMapField `json:"out"`
	}
	if json.Unmarshal(result, &reply) != nil {
		return
	}
	for _, entry := range reply.Out {
		s.observeMapField(robotID, entry.PIID, entry.Value, now)
	}
}

type actionMapField struct {
	PIID  uint16          `json:"piid"`
	Value json.RawMessage `json:"value"`
}

func (s *savedMapWatcher) observeVacuumState(robot robotIdentity, update publication, now time.Time) {
	if s.dir == "" || !robot.profile().maps || update.topic != robotStateTopic(robot.robotID, "vacuum") {
		return
	}
	l := s.liveFor(robot.robotID)
	l.active = update.payload == `{"state":"cleaning"}` || update.payload == `{"state":"returning"}`
	if update.payload == `{"state":"docked"}` {
		l.pose = robotmap.Pose{}
		l.poseAt = time.Time{}
		l.poseClearedAt = now
		l.slot = ""
	}
}
