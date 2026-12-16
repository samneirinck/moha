package robotmap

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"

	"moha/internal/jsonvalue"
)

const maxOverlayEntries = 256

type mapPoint struct{ x, y int }

type mapShape struct {
	class, kind string
	points      [4]mapPoint
	count       int
}

// LiveMap is the transient geometry reported by a single live map frame.
// It is not a newer copy of the saved floor plan.
type LiveMap struct {
	Pose        Pose
	shapes      []mapShape
	paths       [][]mapPoint
	activeRooms [64]bool
	trailFrame  trailFrame
}

func (l LiveMap) Equal(other LiveMap) bool {
	return l.Pose == other.Pose && l.activeRooms == other.activeRooms &&
		slices.Equal(l.shapes, other.shapes) && slices.EqualFunc(l.paths, other.paths, slices.Equal[[]mapPoint])
}

// ForFrame drops a live frame for another floor and excludes an off-map marker.
func (l LiveMap) ForFrame(f Frame) LiveMap {
	if l.Pose.MapID != f.id {
		return LiveMap{}
	}
	if !f.ContainsPose(l.Pose) {
		l.Pose = Pose{MapID: f.id}
	}
	return l
}

// roomMaterials translates the known seg_inf material codes. Leave
// unknown codes unmarked rather than guessing a floor texture.
func roomMaterials(raw json.RawMessage) map[int]string {
	var rooms map[string]struct {
		Material  int  `json:"material"`
		Direction *int `json:"direction"`
	}
	if json.Unmarshal(raw, &rooms) != nil {
		return nil
	}
	out := make(map[int]string)
	for key, room := range rooms {
		id, err := strconv.Atoi(key)
		if err != nil || id < 1 || id > 63 {
			continue
		}
		switch room.Material {
		case 1:
			out[id] = "wood"
			if room.Direction != nil {
				switch *room.Direction {
				case 0:
					out[id] = "wood_horizontal"
				case 90:
					out[id] = "wood_vertical"
				}
			}
		case 2:
			out[id] = "tile"
		case 3:
			out[id] = "wood_vertical"
		case 4:
			out[id] = "wood_horizontal"
		case 5, 6, 7:
			out[id] = "carpet"
		}
	}
	return out
}

// Saved overlay field names are documented by the Dreame map decoder:
// vw.rect (no-go), vw.mop (no-mop), vw.line (wall), vw.addcpt (carpet).
func savedShapes(meta map[string]json.RawMessage) []mapShape {
	var shapes []mapShape
	if p, ok := readPoint(meta["charger"]); ok {
		shapes = append(shapes, mapShape{class: "PointMapEntity", kind: "charger_location", points: [4]mapPoint{p}, count: 1})
	}
	var vw map[string]json.RawMessage
	if json.Unmarshal(meta["vw"], &vw) != nil {
		return shapes
	}
	for _, field := range []struct{ key, kind string }{
		{"rect", "no_go_area"}, {"mop", "no_mop_area"}, {"addcpt", "carpet"},
	} {
		shapes = appendRectangles(shapes, vw[field.key], field.kind)
	}
	return appendShapes(shapes, vw["line"], func(v []json.RawMessage) (mapShape, bool) {
		a, b, ok := endpoints(v)
		return mapShape{class: "LineMapEntity", kind: "virtual_wall", points: [4]mapPoint{a, b}, count: 2}, ok && a != b
	})
}

func readLiveOverlays(l *LiveMap, meta map[string]json.RawMessage) {
	var path string
	if json.Unmarshal(meta["tr"], &path) == nil {
		l.paths = readLivePaths(path)
		l.trailFrame.continues = len(path) > 0 && path[0] == 'l'
	}
	var stamp json.Number
	if json.Unmarshal(meta["timestamp_ms"], &stamp) == nil {
		l.trailFrame.timestampMS, _ = stamp.Int64()
	}
	var zones struct {
		Areas json.RawMessage `json:"areas"`
	}
	if json.Unmarshal(meta["da2"], &zones) == nil {
		l.shapes = appendRectangles(l.shapes, zones.Areas, "active_zone")
	}
	for _, key := range []string{"ai_obstacle", "laser_obstacle"} {
		l.shapes = appendShapes(l.shapes, meta[key], func(v []json.RawMessage) (mapShape, bool) {
			p, ok := pointAt(v, 0)
			return mapShape{class: "PointMapEntity", kind: "obstacle", points: [4]mapPoint{p}, count: 1}, ok
		})
	}
	var rooms [][]json.RawMessage
	if json.Unmarshal(meta["sa"], &rooms) == nil {
		for _, entry := range rooms {
			if len(entry) == 0 {
				continue
			}
			id, ok := jsonvalue.Int(entry[0])
			if ok && id > 0 && id < len(l.activeRooms) {
				l.activeRooms[id] = true
			}
		}
	}
}

var pathToken = regexp.MustCompile(`([MWSLl])(-?\d+),(-?\d+)`)

// A reported path starts at an absolute move or P-frame anchor. Only
// display runs anchored in this frame, never guess at missing history.
func readLivePaths(text string) [][]mapPoint {
	if len(text) > 32<<10 {
		return nil
	}
	var paths [][]mapPoint
	var run []mapPoint
	offset := 0
	flush := func() {
		if len(run) > 0 {
			paths = append(paths, run)
		}
		run = nil
	}
	for _, match := range pathToken.FindAllStringSubmatchIndex(text, -1) {
		if match[0] != offset {
			return nil
		}
		offset = match[1]
		x, xErr := strconv.ParseInt(text[match[4]:match[5]], 10, 16)
		y, yErr := strconv.ParseInt(text[match[6]:match[7]], 10, 16)
		if xErr != nil || yErr != nil {
			return nil
		}
		p := mapPoint{int(x), int(y)}
		if text[match[2]] != 'L' {
			flush()
			run = []mapPoint{p}
		} else if len(run) > 0 {
			last := run[len(run)-1]
			run = append(run, mapPoint{last.x + p.x, last.y + p.y})
		}
	}
	if offset != len(text) {
		return nil
	}
	flush()
	return paths
}

func appendRectangles(shapes []mapShape, raw json.RawMessage, kind string) []mapShape {
	return appendShapes(shapes, raw, func(v []json.RawMessage) (mapShape, bool) {
		a, b, ok := endpoints(v)
		if !ok || a.x == b.x || a.y == b.y {
			return mapShape{}, false
		}
		left, right := min(a.x, b.x), max(a.x, b.x)
		bottom, top := min(a.y, b.y), max(a.y, b.y)
		return mapShape{class: "PolygonMapEntity", kind: kind, points: [4]mapPoint{{left, bottom}, {right, bottom}, {right, top}, {left, top}}, count: 4}, true
	})
}

func appendShapes(shapes []mapShape, raw json.RawMessage, decode func([]json.RawMessage) (mapShape, bool)) []mapShape {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return shapes
	}
	for _, entry := range entries {
		if len(shapes) >= maxOverlayEntries {
			break
		}
		var coords []json.RawMessage
		if json.Unmarshal(entry, &coords) == nil {
			if shape, ok := decode(coords); ok {
				shapes = append(shapes, shape)
			}
		}
	}
	return shapes
}

func readPoint(raw json.RawMessage) (mapPoint, bool) {
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return mapPoint{}, false
	}
	return pointAt(values, 0)
}

func endpoints(v []json.RawMessage) (mapPoint, mapPoint, bool) {
	a, aOK := pointAt(v, 0)
	b, bOK := pointAt(v, 2)
	return a, b, aOK && bOK
}

func pointAt(v []json.RawMessage, i int) (mapPoint, bool) {
	if len(v) < i+2 {
		return mapPoint{}, false
	}
	x, xOK := mapCoordinate(v[i])
	y, yOK := mapCoordinate(v[i+1])
	return mapPoint{x, y}, xOK && yOK
}

func mapCoordinate(raw json.RawMessage) (int, bool) {
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(string(n), 64)
	if err != nil || math.IsNaN(v) || v < -32768 || v >= 32767 {
		return 0, false
	}
	return int(math.Round(v)), true
}
