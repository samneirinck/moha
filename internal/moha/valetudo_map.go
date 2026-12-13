package moha

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"
)

// Valetudo v2 wire format: coordinates in cm, layer runs [x,y,length]
// in grid cells, JSON wrapped in zlib (not gzip or base64).
type valetudoAxis struct {
	Min int `json:"min"`
	Max int `json:"max"`
	Mid int `json:"mid"`
	Avg int `json:"avg"`
	sum int64
}

type valetudoLayer struct {
	Class  string `json:"__class"`
	Type   string `json:"type"`
	Pixels []int  `json:"pixels"`
	Runs   []int  `json:"compressedPixels"`
	Meta   struct {
		Area      int    `json:"area"`
		SegmentID string `json:"segmentId,omitempty"`
		Name      string `json:"name,omitempty"`
	} `json:"metaData"`
	Dimensions struct {
		X     valetudoAxis `json:"x"`
		Y     valetudoAxis `json:"y"`
		Count int          `json:"pixelCount"`
	} `json:"dimensions"`
}

func (l *valetudoLayer) addRun(x, y, n int) {
	l.Runs = append(l.Runs, x, y, n)
	d := &l.Dimensions
	if d.Count == 0 {
		d.X.Min = x
		d.X.Max = x + n - 1
		d.Y.Min = y
		d.Y.Max = y
	}
	d.X.Min = min(d.X.Min, x)
	d.X.Max = max(d.X.Max, x+n-1)
	d.Y.Min = min(d.Y.Min, y)
	d.Y.Max = max(d.Y.Max, y)
	d.X.sum += int64(n) * int64(2*x+n-1) / 2
	d.Y.sum += int64(n) * int64(y)
	d.Count += n
}

func (l *valetudoLayer) finish(pixelSize int) {
	for _, axis := range []*valetudoAxis{&l.Dimensions.X, &l.Dimensions.Y} {
		axis.Mid = (axis.Min + axis.Max + 1) / 2
		n := int64(l.Dimensions.Count)
		axis.Avg = int((2*axis.sum + n) / (2 * n))
	}
	l.Meta.Area = l.Dimensions.Count * pixelSize * pixelSize
}

func mapRoomNames(raw json.RawMessage) map[int]string {
	var rooms map[string]struct {
		Name  string `json:"name"`
		Type  int    `json:"type"`
		Index int    `json:"index"`
	}
	if json.Unmarshal(raw, &rooms) != nil {
		return nil
	}
	names := make(map[int]string)
	types := [...]string{"", "Living Room", "Primary Bedroom", "Study", "Kitchen", "Dining Hall", "Bathroom", "Balcony", "Corridor", "Utility Room", "Closet", "Meeting Room", "Office", "Fitness Area", "Recreation Area", "Secondary Bedroom"}
	for key, r := range rooms {
		id, err := strconv.Atoi(key)
		if err != nil || id < 1 || id > 63 {
			continue
		}
		if name, err := base64.StdEncoding.DecodeString(r.Name); err == nil && len(name) > 0 && len(name) <= 128 && utf8.Valid(name) {
			names[id] = string(name)
			continue
		}
		if r.Type > 0 && r.Type < len(types) {
			names[id] = types[r.Type]
			if r.Index > 0 && r.Index < 1000 {
				names[id] += fmt.Sprintf(" %d", r.Index+1)
			}
		}
	}
	return names
}

func encodeValetudoMap(f savedMapFrame, angle int) ([]byte, []byte, error) {
	return encodeValetudoMapWithPose(f, angle, mapPose{})
}

func encodeValetudoMapWithPose(f savedMapFrame, angle int, pose mapPose) (payload, segments []byte, err error) {
	w, h := f.rotatedSize(angle)
	px := f.gridMM / 10
	// Leave out grids which cannot be expressed as integer centimeters or
	// would allocate an impractically large canvas in the consumer.
	if px < 1 || f.gridMM%10 != 0 || w*px > 6000 || h*px > 6000 || w*h*px*px > 24_000_000 {
		return nil, nil, errors.New("unsupported Valetudo map grid size")
	}
	var layers [256]*valetudoLayer
	names := make(map[string]string)
	var class [256]byte
	for p := range class {
		class[p] = mapCell(byte(p), f.layout)
	}
	runs := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; {
			cell := class[f.rotatedPixel(x, y, h, angle)]
			n := 1
			for x+n < w && class[f.rotatedPixel(x+n, y, h, angle)] == cell {
				n++
			}
			if cell != 0 {
				runs++
				if runs > 150_000 {
					return nil, nil, errors.New("Valetudo map has too many pixel runs")
				}
				if layers[cell] == nil {
					layer := &valetudoLayer{Class: "MapLayer", Pixels: []int{}}
					switch cell {
					case mapWall:
						layer.Type = "wall"
					case mapFloor:
						layer.Type = "floor"
					default:
						layer.Type = "segment"
						id := strconv.Itoa(int(cell))
						name := f.roomNames[int(cell)]
						if name == "" {
							name = "Room " + id
						}
						layer.Meta.SegmentID, layer.Meta.Name = id, name
						names[id] = name
					}
					layers[cell] = layer
				}
				layers[cell].addRun(x, y, n)
			}
			x += n
		}
	}
	active := make([]*valetudoLayer, 0)
	total := 0
	for _, l := range layers {
		if l != nil {
			l.finish(px)
			active = append(active, l)
			total += l.Meta.Area
		}
	}
	if len(active) == 0 {
		return nil, nil, errors.New("Valetudo map has no occupied cells")
	}
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	entities := make([]valetudoRobotPoint, 0, 1)
	if point, ok := projectMapPose(f, angle, pose); ok {
		entities = append(entities, point)
	}
	m := map[string]any{"__class": "ValetudoMap", "size": map[string]int{"x": w * px, "y": h * px}, "pixelSize": px, "layers": active, "entities": entities,
		"metaData": map[string]any{"version": 2, "nonce": uploadUUID(), "totalLayerArea": total}}
	err = errors.Join(json.NewEncoder(zw).Encode(m), zw.Close())
	if err != nil {
		return nil, nil, err
	}
	if buf.Len() > 1<<20 {
		return nil, nil, errors.New("Valetudo map payload too large")
	}
	segments, err = json.Marshal(names)
	return buf.Bytes(), segments, err
}

func valetudoStateTopic(did string) string { return movaStateTopic(did, "$state") }

func valetudoMapPublications(did string, payload, segments []byte) []publication {
	return []publication{
		{movaStateTopic(did, "MapData/segments"), string(segments), true},
		{movaStateTopic(did, "MapData/map-data"), string(payload), true},
	}
}
