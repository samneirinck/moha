package moha

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const liveMapPoseTTL = 25 * time.Second
const liveMapPollInterval = 10 * time.Second
const liveMapInput = `{"req_type":1,"frame_type":"I","force_type":1}`

type mapPose struct {
	mapID, x, y, heading int
	valid                bool
}

type valetudoRobotPoint struct {
	Class  string         `json:"__class"`
	Type   string         `json:"type"`
	Points [2]int         `json:"points"`
	Meta   map[string]int `json:"metaData"`
}

func projectMapPose(f savedMapFrame, rotation int, p mapPose) (valetudoRobotPoint, bool) {
	if !p.valid || p.mapID != f.id || f.gridMM <= 0 {
		return valetudoRobotPoint{}, false
	}
	w, h := f.width*f.gridMM, f.height*f.gridMM
	x, y := p.x-f.left, p.y-f.top
	if x < 0 || x >= w || y < 0 || y >= h {
		return valetudoRobotPoint{}, false
	}
	// Same rotation as rotatedPixel, using continuous millimeter coordinates
	// before converting to Valetudo's top-left, integer-centimeter space.
	var rx, ry, rw, rh int
	switch rotation {
	case 90:
		rx, ry, rw, rh = h-y, w-x, h, w
	case 180:
		rx, ry, rw, rh = w-x, y, w, h
	case 270:
		rx, ry, rw, rh = y, x, h, w
	default:
		rx, ry, rw, rh = x, h-y, w, h
	}
	points := [2]int{min((rx+5)/10, rw/10-1), min((ry+5)/10, rh/10-1)}
	heading := ((90-p.heading-rotation)%360 + 360) % 360
	return valetudoRobotPoint{"PointMapEntity", "robot_position", points, map[string]int{"angle": heading}}, true
}

type liveMapState struct {
	pose            mapPose
	poseAt          time.Time
	refAt           time.Time
	slot            string
	file            os.FileInfo
	lastPoll        time.Time
	active, polling bool
}

func (s *savedMapWatcher) liveFor(did string) *liveMapState {
	if s.live == nil {
		s.live = make(map[string]*liveMapState)
	}
	if s.live[did] == nil {
		s.live[did] = &liveMapState{}
	}
	return s.live[did]
}

func (l *liveMapState) current(now time.Time) mapPose {
	if l.poseAt.IsZero() || now.Sub(l.poseAt) >= liveMapPoseTTL {
		return mapPose{}
	}
	return l.pose
}

func (l *liveMapState) accept(encoded string, when time.Time) bool {
	if when.Before(l.poseAt) {
		return false
	}
	f, err := decodeMapFrame(encoded, false)
	if err != nil {
		return false
	}
	l.pose, l.poseAt = f.pose, when
	return true
}

// A live upload is only used when the robot actually names the slot. The
// disk path is always built from validated DID and slot, never the object key.
func liveMapSlot(did, name string) string {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "ali_dreame" || parts[2] != did || !movaDIDPattern.MatchString(did) {
		return ""
	}
	if v, err := strconv.Atoi(parts[3]); err != nil || v < 0 || v > 7 || strconv.Itoa(v) != parts[3] {
		return ""
	}
	return parts[3]
}

func (s *savedMapWatcher) readLiveUpload(did string, now time.Time) {
	l := s.live[did]
	if l == nil || l.slot == "" || now.Sub(l.refAt) >= liveMapPoseTTL {
		return
	}
	path := filepath.Join(s.dir, did, l.slot)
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

type liveMapField struct {
	propertyKey
	DID   json.Number     `json:"did"`
	Code  *int            `json:"code"`
	Value json.RawMessage `json:"value"`
}

func (s *savedMapWatcher) observeMapPush(traffic movaTraffic, now time.Time) {
	if s.dir == "" || traffic.robot.model != v50Model || traffic.method != "properties_changed" {
		return
	}
	// Decode each entry separately so a malformed property cannot hide the map.
	var fields []json.RawMessage
	if json.Unmarshal(traffic.params, &fields) != nil {
		return
	}
	for _, raw := range fields {
		var entry liveMapField
		if json.Unmarshal(raw, &entry) != nil || entry.SIID != 6 || entry.DID != "" && string(entry.DID) != traffic.robot.did || entry.Code != nil && *entry.Code != 0 {
			continue
		}
		s.observeMapField(traffic.robot.did, entry.PIID, entry.Value, now)
	}
}

func (s *savedMapWatcher) observeMapField(did string, piid uint16, raw json.RawMessage, now time.Time) {
	if piid != 1 && piid != 3 {
		return
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" {
		return
	}
	l := s.liveFor(did)
	if piid == 1 {
		l.accept(value, now)
		return
	}
	if slot := liveMapSlot(did, value); slot != "" {
		l.slot, l.refAt = slot, now
	}
}

func (s *savedMapWatcher) observeMapReply(did string, result json.RawMessage, now time.Time) {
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
		s.observeMapField(did, entry.PIID, entry.Value, now)
	}
}

type actionMapField struct {
	PIID  uint16          `json:"piid"`
	Value json.RawMessage `json:"value"`
}

func (s *savedMapWatcher) observeVacuumState(robot movaRobot, update publication) {
	if s.dir == "" || robot.model != v50Model || update.topic != movaStateTopic(robot.did, "vacuum") {
		return
	}
	l := s.liveFor(robot.did)
	l.active = update.payload == `{"state":"cleaning"}` || update.payload == `{"state":"returning"}`
	if update.payload == `{"state":"docked"}` {
		l.pose = mapPose{}
		l.poseAt = time.Time{}
		l.slot = ""
	}
}
