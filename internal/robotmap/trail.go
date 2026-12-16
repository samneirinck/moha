package robotmap

import "slices"

const (
	maxTrailRuns   = 512
	maxTrailPoints = 8192
	maxTrailJoinMM = 250
)

// trailFrame identifies the robot's live frame, not the saved floor plan.
type trailFrame struct {
	stream, sequence uint16
	timestampMS      int64
	continues        bool
}

// Trail keeps a bounded history for one robot and floor. Its zero value is empty.
// Outputs from Observe are snapshots and are not mutated by later calls.
type Trail struct {
	runs      [][]mapPoint
	mapID     int
	last      trailFrame
	lastPaths [][]mapPoint
}

// Observe adds verified pieces of the traveled path and returns the frame
// with the buffered trail. A jump or missing frame starts a separate line.
func (t *Trail) Observe(frame LiveMap) LiveMap {
	if t.mapID != frame.Pose.MapID {
		*t = Trail{mapID: frame.Pose.MapID}
	}
	if len(frame.paths) > 0 {
		t.appendFrame(frame)
	}
	frame.paths = t.runs
	return frame
}

func (t *Trail) appendFrame(frame LiveMap) {
	next := frame.trailFrame
	if len(t.lastPaths) > 0 {
		if next.stream == t.last.stream && next.timestampMS > 0 && t.last.timestampMS > next.timestampMS {
			return
		}
		if next.stream == t.last.stream && next.sequence == t.last.sequence &&
			slices.EqualFunc(frame.paths, t.lastPaths, slices.Equal[[]mapPoint]) {
			return
		}
	}

	runs := slices.Clone(t.runs)
	incoming := frame.paths
	if i := len(runs) - 1; i >= 0 && next.continues && next.stream == t.last.stream && next.sequence == t.last.sequence+1 {
		tail, head := runs[i], incoming[0]
		last := tail[len(tail)-1]
		if nearbyTrailPoints(last, head[0]) {
			if last == head[0] {
				head = head[1:]
			}
			runs[i] = append(slices.Clone(tail), head...)
			incoming = incoming[1:]
		}
	}
	t.runs = trimTrail(append(runs, incoming...))
	t.last, t.lastPaths = next, frame.paths
}

func nearbyTrailPoints(a, b mapPoint) bool {
	dx, dy := int64(a.x)-int64(b.x), int64(a.y)-int64(b.y)
	return dx*dx+dy*dy <= maxTrailJoinMM*maxTrailJoinMM
}

func trimTrail(runs [][]mapPoint) [][]mapPoint {
	if len(runs) > maxTrailRuns {
		runs = slices.Clone(runs[len(runs)-maxTrailRuns:])
	}
	remaining := maxTrailPoints
	for i := len(runs) - 1; i >= 0; i-- {
		if len(runs[i]) > remaining {
			if remaining == 0 {
				return slices.Clone(runs[i+1:])
			}
			runs[i] = slices.Clone(runs[i][len(runs[i])-remaining:])
			return slices.Clone(runs[i:])
		}
		remaining -= len(runs[i])
	}
	return runs
}

// WithoutTrail drops path data without affecting position or other overlays.
func (l LiveMap) WithoutTrail() LiveMap {
	l.paths = nil
	return l
}
