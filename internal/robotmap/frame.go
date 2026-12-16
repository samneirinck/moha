// Package robotmap decodes robot maps and renders their grids and poses.
package robotmap

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"moha/internal/jsonvalue"
)

const (
	mapFrameHeader = 27
	maxMapPixels   = 4_000_000
	maxMapTail     = 2 << 20
)

// Frame is a decoded floor-plan grid with its origin and room metadata.
type Frame struct {
	id, width, height, gridMM int
	left, top                 int
	pose                      Pose
	kind                      byte
	pixels                    []byte
	layout                    byte
	roomNames                 map[int]string
	materials                 map[int]string
	shapes                    []mapShape
	live                      LiveMap
}

// The v108 map format is base64 + zlib, a 27-byte header, the pixel grid, and a
// JSON tail. See the Tasshack format notes for the frame layout.
func decodeSavedMapFrame(encoded string) (Frame, error) {
	return decodeMapFrame(encoded, true)
}

func decodeMapFrame(encoded string, saved bool) (Frame, error) {
	var f Frame
	encoded = strings.TrimSpace(encoded)
	if strings.Contains(encoded, ",") {
		return f, errors.New("encrypted map frame is not supported")
	}
	normalized := strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimRight(encoded, "="))
	decoded := base64.NewDecoder(base64.RawStdEncoding, strings.NewReader(normalized))
	zr, err := zlib.NewReader(decoded)
	if err != nil {
		return f, errors.New("invalid compressed map frame")
	}
	defer zr.Close()
	var header [mapFrameHeader]byte
	if _, err := io.ReadFull(zr, header[:]); err != nil {
		return f, errors.New("short map header")
	}
	f.kind = header[4]
	if f.kind != 'I' && (saved || f.kind != 'P') {
		return f, errors.New("unsupported map frame type")
	}
	u16 := func(i int) int { return int(binary.LittleEndian.Uint16(header[i : i+2])) }
	f.id, f.gridMM, f.width, f.height = u16(0), u16(17), u16(19), u16(21)
	if !saved {
		f.live.trailFrame.stream = uint16(f.id)
		f.live.trailFrame.sequence = uint16(u16(2))
	}
	s16 := func(i int) int { return int(int16(u16(i))) }
	f.left, f.top = s16(23), s16(25)
	f.pose = Pose{MapID: f.id, X: s16(5), Y: s16(7), Heading: s16(9), Valid: true}
	// V50 P frames may be pose-only: a 0x0 grid followed by JSON.
	// Keep rejecting empty I frames and half-zero dimensions.
	if f.width == 0 || f.height == 0 {
		if f.kind != 'P' || f.width != 0 || f.height != 0 {
			return f, errors.New("invalid map dimensions")
		}
	} else if f.width > maxMapPixels/f.height {
		return f, errors.New("invalid map dimensions")
	}
	f.pixels = make([]byte, f.width*f.height)
	if _, err := io.ReadFull(zr, f.pixels); err != nil {
		return f, errors.New("short map pixel grid")
	}
	tail, err := io.ReadAll(io.LimitReader(zr, maxMapTail+1))
	if err != nil || len(tail) > maxMapTail {
		return f, errors.New("invalid or oversized map metadata")
	}
	tail = bytes.Trim(tail, " \t\r\n\x00")
	f.layout = 'A'
	if len(tail) > 0 {
		var meta map[string]json.RawMessage
		if json.Unmarshal(tail, &meta) != nil {
			return f, errors.New("invalid map metadata")
		}
		if id, ok := jsonvalue.Int(meta["curid"]); ok && !saved {
			f.pose.MapID = id
		}
		var origin []int
		if json.Unmarshal(meta["origin"], &origin) == nil && len(origin) >= 2 && origin[0] >= -32768 && origin[0] <= 32767 && origin[1] >= -32768 && origin[1] <= 32767 {
			f.left, f.top = origin[0], origin[1]
		}
		var absent bool
		if n, ok := jsonvalue.Int(meta["nr"]); ok && n != 0 {
			absent = true
		}
		if string(meta["nr"]) == "true" {
			absent = true
		}
		if absent {
			f.pose.Valid = false
		}
		if saved {
			f.roomNames = mapRoomNames(meta["seg_inf"])
			f.materials = roomMaterials(meta["seg_inf"])
			f.shapes = savedShapes(meta)
		} else {
			readLiveOverlays(&f.live, meta)
		}
		if string(meta["fsm"]) == "1" {
			f.layout = 'B'
		} else {
			for _, key := range []string{"saveMapId", "cover", "diff", "curtain"} {
				if _, ok := meta[key]; ok {
					f.layout = 'C'
					break
				}
			}
		}
	}
	if f.pose.X == 32767 || f.pose.Y == 32767 || f.pose.Heading == 32767 {
		f.pose.Valid = false
	}
	return f, nil
}

// DecodeActiveSavedMap selects the active frame and its clockwise rotation in degrees.
func DecodeActiveSavedMap(raw []byte) (frame Frame, rotation int, err error) {
	var doc struct {
		Current json.RawMessage `json:"curr_id"`
		Maps    []struct {
			Map   string          `json:"map"`
			Angle json.RawMessage `json:"angle"`
		} `json:"mapstr"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Maps) == 0 || len(doc.Maps) > 16 {
		return frame, 0, errors.New("invalid saved-map list")
	}
	id, hasID := jsonvalue.Int(doc.Current)
	if !hasID && len(doc.Maps) != 1 {
		return frame, 0, errors.New("no active map ID")
	}
	for _, entry := range doc.Maps {
		f, err := decodeSavedMapFrame(entry.Map)
		if err != nil {
			if len(doc.Maps) == 1 {
				return frame, 0, err
			}
			continue
		}
		if hasID && f.id != id {
			continue
		}
		angle, ok := jsonvalue.Int(entry.Angle)
		if !ok && len(entry.Angle) > 0 && string(entry.Angle) != "null" {
			return frame, 0, errors.New("invalid saved-map rotation")
		}
		if angle%90 != 0 {
			return frame, 0, errors.New("unsupported saved-map rotation")
		}
		return f, (angle%360 + 360) % 360, nil
	}
	return frame, 0, errors.New("active saved map not found or not decodable")
}

// DecodeLiveMap extracts position and overlays from a live I or P frame.
func DecodeLiveMap(encoded string) (LiveMap, error) {
	frame, err := decodeMapFrame(encoded, false)
	frame.live.Pose = frame.pose
	return frame.live, err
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

// Rooms returns the names of occupied room segments by ID.
func (f Frame) Rooms() map[string]string {
	out := make(map[string]string)
	var seen [256]bool
	for _, pixel := range f.pixels {
		id := mapCell(pixel, f.layout)
		if id == 0 || id >= mapFloor || seen[id] {
			continue
		}
		seen[id] = true
		key := strconv.Itoa(int(id))
		name := f.roomNames[int(id)]
		if name == "" {
			name = "Room " + key
		}
		out[key] = name
	}
	return out
}
