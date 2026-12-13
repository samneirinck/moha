package moha

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	mapFrameHeader  = 27
	maxMapPixels    = 4_000_000
	maxMapTail      = 2 << 20
	maxMapImageSide = 1200
)

type savedMapFrame struct {
	id, width, height, gridMM int
	left, top                 int
	pose                      mapPose
	kind                      byte
	pixels                    []byte
	layout                    byte
	roomNames                 map[int]string
}

// v108 map format: base64 + zlib, a 27-byte header, the pixel grid, and a
// JSON tail. Layouts follow the MOVA Local mapimg.py/Tasshack format notes.
func decodeSavedMapFrame(encoded string) (savedMapFrame, error) {
	return decodeMapFrame(encoded, true)
}

func decodeMapFrame(encoded string, saved bool) (savedMapFrame, error) {
	var f savedMapFrame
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
	s16 := func(i int) int { return int(int16(u16(i))) }
	f.left, f.top = s16(23), s16(25)
	f.pose = mapPose{mapID: f.id, x: s16(5), y: s16(7), heading: s16(9), valid: true}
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
		if id, ok := mapInteger(meta["curid"]); ok && !saved {
			f.pose.mapID = id
		}
		var origin []int
		if json.Unmarshal(meta["origin"], &origin) == nil && len(origin) >= 2 && origin[0] >= -32768 && origin[0] <= 32767 && origin[1] >= -32768 && origin[1] <= 32767 {
			f.left, f.top = origin[0], origin[1]
		}
		var absent bool
		if n, ok := mapInteger(meta["nr"]); ok && n != 0 {
			absent = true
		}
		if string(meta["nr"]) == "true" {
			absent = true
		}
		if absent {
			f.pose.valid = false
		}
		if saved {
			f.roomNames = mapRoomNames(meta["seg_inf"])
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
	if f.pose.x == 32767 || f.pose.y == 32767 || f.pose.heading == 32767 {
		f.pose.valid = false
	}
	return f, nil
}

func mapInteger(raw json.RawMessage) (int, bool) {
	var n *int
	if json.Unmarshal(raw, &n) == nil && n != nil {
		return *n, true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return 0, false
	}
	i, err := strconv.Atoi(s)
	return i, err == nil
}

func decodeActiveSavedMap(raw []byte) (frame savedMapFrame, rotation int, err error) {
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
	id, hasID := mapInteger(doc.Current)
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
		angle, ok := mapInteger(entry.Angle)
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

func savedMapPNG(raw []byte) ([]byte, error) {
	f, angle, err := decodeActiveSavedMap(raw)
	if err != nil {
		return nil, err
	}
	return encodeSavedMapPNG(f, angle)
}
func encodeSavedMapPNG(f savedMapFrame, angle int) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, renderSavedMap(f, angle)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var savedMapPalette = color.Palette{
	color.NRGBA{}, color.NRGBA{49, 62, 81, 255}, color.NRGBA{209, 222, 230, 255},
	color.NRGBA{128, 184, 235, 255}, color.NRGBA{246, 188, 138, 255}, color.NRGBA{145, 204, 165, 255},
	color.NRGBA{198, 168, 228, 255}, color.NRGBA{238, 166, 181, 255}, color.NRGBA{123, 200, 196, 255}, color.NRGBA{236, 216, 133, 255},
}

const (
	mapWall  byte = 255
	mapFloor byte = 254
)

// Cell classes share the original segment IDs between PNG and Valetudo.
func mapCell(pixel, layout byte) byte {
	var room byte
	switch layout {
	case 'B':
		room = pixel >> 2
		switch room {
		case 63:
			return mapWall
		case 62:
			return mapFloor
		case 61:
			return 0
		case 0:
			if pixel == 2 {
				return mapWall
			}
			if pixel != 0 {
				return mapFloor
			}
		}
	case 'C':
		room = pixel & 31
		wall := (pixel >> 5) & 3
		if room != 0 && wall != 0 {
			return mapWall
		}
		if room == 31 {
			return mapFloor
		}
	default:
		if pixel&128 != 0 {
			return mapWall
		}
		room = pixel & 63
	}
	return room
}

func mapColorIndex(pixel, layout byte) uint8 {
	switch cell := mapCell(pixel, layout); cell {
	case 0:
		return 0
	case mapWall:
		return 1
	case mapFloor:
		return 2
	default:
		return 3 + (cell-1)%7
	}
}

func (f savedMapFrame) rotatedSize(angle int) (int, int) {
	if angle == 90 || angle == 270 {
		return f.height, f.width
	}
	return f.width, f.height
}

// Return a source pixel from top-left, rotated output grid coordinates.
func (f savedMapFrame) rotatedPixel(x, y, height, angle int) byte {
	ry := height - 1 - y
	sx, sy := x, ry
	switch angle {
	case 90:
		sx, sy = ry, f.height-1-x
	case 180:
		sx, sy = f.width-1-x, f.height-1-ry
	case 270:
		sx, sy = f.width-1-ry, x
	}
	return f.pixels[sy*f.width+sx]
}

func renderSavedMap(f savedMapFrame, angle int) *image.Paletted {
	rw, rh := f.rotatedSize(angle)
	// Keep the published image bounded, using the original aspect ratio.
	w, h := rw*2, rh*2
	if side := max(w, h); side > maxMapImageSide {
		w = max(1, w*maxMapImageSide/side)
		h = max(1, h*maxMapImageSide/side)
	}
	img := image.NewPaletted(image.Rect(0, 0, w, h), savedMapPalette)
	var colors [256]uint8
	for p := range colors {
		colors[p] = mapColorIndex(byte(p), f.layout)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Pix[y*img.Stride+x] = colors[f.rotatedPixel(x*rw/w, y*rh/h, rh, angle)]
		}
	}
	return img
}

func savedMapConfigTopic(did string) string {
	return "homeassistant/image/moha_mova_" + did + "/saved_map/config"
}
func savedMapImageTopic(did string) string { return movaStateTopic(did, "saved_map/image") }

func savedMapClear(did string) []publication {
	return []publication{{savedMapConfigTopic(did), "", true}, {savedMapImageTopic(did), "", true}}
}

func savedMapPublications(robot movaRobot, availability string, pngData []byte, valetudo bool) []publication {
	did := robot.did
	device := "moha_mova_" + did
	attrs := map[string]any{"name": "Saved map", "unique_id": device + "_saved_map", "image_topic": savedMapImageTopic(did), "content_type": "image/png", "image_encoding": "raw", "availability_topic": availability, "icon": "mdi:floor-plan",
		"device": movaDeviceInfo(robot, valetudo)}
	payload, err := json.Marshal(attrs)
	if err != nil {
		panic(err)
	}
	return []publication{{savedMapConfigTopic(did), string(payload), true}, {savedMapImageTopic(did), string(pngData), true}}
}

// Session-local file identities prevent needless rendering and republishing.
// A new broker session republishes the current image from disk.
type savedMapWatcher struct {
	dir               string
	valetudo, skipPNG bool
	seen              map[string]os.FileInfo
	live              map[string]*liveMapState
	cached            map[string]cachedSavedMap
}

type cachedSavedMap struct {
	frame    savedMapFrame
	angle    int
	lastPose mapPose
	rooms    map[string]string
	md5      string
}

func sameMapFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

func (s *savedMapWatcher) scan(robot movaRobot, availability string) []publication {
	if s.dir == "" || robot.model != v50Model || !movaDIDPattern.MatchString(robot.did) {
		return nil
	}
	did := robot.did
	path := filepath.Join(s.dir, did, "9")
	info, err := os.Stat(path)
	prev, known := s.seen[did]
	now := time.Now()
	if errors.Is(err, os.ErrNotExist) {
		if known && prev == nil {
			return nil
		}
		s.seen[did] = nil
		delete(s.cached, did)
		var pubs []publication
		if !s.skipPNG || s.valetudo {
			pubs = savedMapClear(did)
		}
		if s.valetudo {
			pubs = append(pubs, valetudoMapPublications(did, nil, nil)...)
		}
		return pubs
	}
	if err != nil {
		return nil
	}
	s.readLiveUpload(did, now)
	if sameMapFile(info, prev) {
		if s.valetudo {
			return s.refreshValetudoPose(did, now)
		}
		return nil
	}
	// Reject oversized/non-regular objects and bound the read even if the file
	// changes after stat. Keep the last good retained image on invalid input.
	s.seen[did] = info
	delete(s.cached, did) // Never advertise or command rooms from a failed replacement.
	raw, err := readSavedMapFile(path, info)
	if err != nil {
		slog.Warn("saved map could not be read", "device_id", did, "error", err)
		return nil
	}
	frame, angle, err := decodeActiveSavedMap(raw)
	if err != nil {
		slog.Warn("saved map not decoded", "device_id", did, "error", err)
		return nil
	}
	if s.cached == nil {
		s.cached = make(map[string]cachedSavedMap)
	}
	cached := cachedSavedMap{frame: frame, angle: angle, rooms: roomNamesForFrame(frame), md5: savedMapMD5(raw)}
	s.cached[did] = cached
	var pubs []publication
	if !s.skipPNG {
		if img, err := encodeSavedMapPNG(frame, angle); err == nil {
			pubs = savedMapPublications(robot, availability, img, s.valetudo)
		} else {
			slog.Warn("saved map not rendered", "device_id", did, "error", err)
		}
	} else if !known && s.valetudo {
		pubs = savedMapClear(did) // Remove the previous PNG entity in Valetudo-only mode.
	}
	if s.valetudo {
		pose := s.projectablePose(did, frame, angle, now)
		if payload, segments, err := encodeValetudoMapWithPose(frame, angle, pose); err == nil {
			cached.lastPose = pose
			s.cached[did] = cached
			pubs = append(pubs, valetudoMapPublications(did, payload, segments)...)
		} else {
			slog.Warn("saved map not exported as Valetudo", "device_id", did, "error", err)
		}
	}
	return pubs
}

func (s *savedMapWatcher) projectablePose(did string, f savedMapFrame, angle int, now time.Time) mapPose {
	if l := s.live[did]; l != nil {
		pose := l.current(now)
		if _, ok := projectMapPose(f, angle, pose); ok {
			return pose
		}
	}
	return mapPose{}
}

func (s *savedMapWatcher) refreshValetudoPose(did string, now time.Time) []publication {
	c, ok := s.cached[did]
	if !ok {
		return nil
	}
	pose := s.projectablePose(did, c.frame, c.angle, now)
	if pose == c.lastPose {
		return nil
	}
	payload, _, err := encodeValetudoMapWithPose(c.frame, c.angle, pose)
	if err != nil {
		slog.Warn("live position not exported", "device_id", did, "error", err)
		return nil
	}
	c.lastPose = pose
	s.cached[did] = c
	return []publication{{movaStateTopic(did, "MapData/map-data"), string(payload), true}}
}

func readSavedMapFile(path string, info os.FileInfo) ([]byte, error) {
	if !info.Mode().IsRegular() || info.Size() > maxUploadBytes {
		return nil, errors.New("invalid saved-map file size or type")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxUploadBytes {
		return nil, fmt.Errorf("saved-map file exceeds %d bytes", maxUploadBytes)
	}
	return raw, nil
}
