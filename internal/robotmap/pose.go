package robotmap

// Pose is the robot's position in millimeters and its heading in degrees.
// A zero Pose represents an unavailable position.
type Pose struct {
	MapID, X, Y, Heading int
	Valid                bool
}

type valetudoRobotPoint struct {
	Class  string         `json:"__class"`
	Type   string         `json:"type"`
	Points [2]int         `json:"points"`
	Meta   map[string]int `json:"metaData"`
}

func projectMapPose(f Frame, rotation int, p Pose) (valetudoRobotPoint, bool) {
	if !f.ContainsPose(p) {
		return valetudoRobotPoint{}, false
	}
	point, _ := projectMapPoint(f, rotation, mapPoint{p.X, p.Y})
	heading := ((90-p.Heading-rotation)%360 + 360) % 360
	return valetudoRobotPoint{"PointMapEntity", "robot_position", point, map[string]int{"angle": heading}}, true
}

func projectMapPoint(f Frame, rotation int, p mapPoint) ([2]int, bool) {
	w, h := f.width*f.gridMM, f.height*f.gridMM
	x, y := p.x-f.left, p.y-f.top
	if w < 10 || h < 10 || x < 0 || y < 0 || x > w || y > h {
		return [2]int{}, false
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
	return [2]int{min((rx+5)/10, rw/10-1), min((ry+5)/10, rh/10-1)}, true
}

// ContainsPose reports whether a valid pose belongs to this frame's grid.
func (f Frame) ContainsPose(p Pose) bool {
	if !p.Valid || p.MapID != f.id || f.gridMM <= 0 {
		return false
	}
	x, y := p.X-f.left, p.Y-f.top
	return x >= 0 && x < f.width*f.gridMM && y >= 0 && y < f.height*f.gridMM
}
