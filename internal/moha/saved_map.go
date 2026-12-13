package moha

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"moha/internal/robotmap"
)

func savedMapConfigTopic(robotID string) string {
	return "homeassistant/image/moha_mova_" + robotID + "/saved_map/config"
}
func savedMapImageTopic(robotID string) string { return robotStateTopic(robotID, "saved_map/image") }

func savedMapClear(robotID string) []publication {
	return []publication{{savedMapConfigTopic(robotID), "", true}, {savedMapImageTopic(robotID), "", true}}
}

func savedMapPublications(robot robotIdentity, availability string, pngData []byte, valetudo bool) []publication {
	robotID := robot.robotID
	device := "moha_mova_" + robotID
	attrs := map[string]any{"name": "Saved map", "unique_id": device + "_saved_map", "image_topic": savedMapImageTopic(robotID), "content_type": "image/png", "image_encoding": "raw", "availability_topic": availability, "icon": "mdi:floor-plan",
		"device": homeAssistantDeviceInfo(robot, valetudo)}
	payload, err := json.Marshal(attrs)
	if err != nil {
		panic(err)
	}
	return []publication{{savedMapConfigTopic(robotID), string(payload), true}, {savedMapImageTopic(robotID), string(pngData), true}}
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
	frame    robotmap.Frame
	angle    int
	lastPose robotmap.Pose
	rooms    map[string]string
	md5      string
}

func sameMapFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

func (s *savedMapWatcher) scan(robot robotIdentity, availability string) []publication {
	if s.dir == "" || !robot.profile().maps || !robotIDPattern.MatchString(robot.robotID) {
		return nil
	}
	robotID := robot.robotID
	path := filepath.Join(s.dir, robotID, "9")
	info, err := os.Stat(path)
	prev, known := s.seen[robotID]
	now := time.Now()
	if errors.Is(err, os.ErrNotExist) {
		if known && prev == nil {
			return nil
		}
		s.seen[robotID] = nil
		delete(s.cached, robotID)
		var pubs []publication
		if !s.skipPNG || s.valetudo {
			pubs = savedMapClear(robotID)
		}
		if s.valetudo {
			pubs = append(pubs, valetudoMapPublications(robotID, nil, nil)...)
		}
		return pubs
	}
	if err != nil {
		return nil
	}
	s.readLiveUpload(robotID, now)
	if sameMapFile(info, prev) {
		if s.valetudo {
			return s.refreshValetudoPose(robotID, now)
		}
		return nil
	}
	// Reject oversized/non-regular objects and bound the read even if the file
	// changes after stat. Keep the last good retained image on invalid input.
	s.seen[robotID] = info
	delete(s.cached, robotID) // Never advertise or command rooms from a failed replacement.
	raw, err := readSavedMapFile(path, info)
	if err != nil {
		slog.Warn("saved map could not be read", "device_id", robotID, "error", err)
		return nil
	}
	frame, angle, err := robotmap.DecodeActiveSavedMap(raw)
	if err != nil {
		slog.Warn("saved map not decoded", "device_id", robotID, "error", err)
		return nil
	}
	if s.cached == nil {
		s.cached = make(map[string]cachedSavedMap)
	}
	cached := cachedSavedMap{frame: frame, angle: angle, rooms: frame.Rooms(), md5: savedMapMD5(raw)}
	s.cached[robotID] = cached
	var pubs []publication
	if !s.skipPNG {
		if img, err := robotmap.EncodePNG(frame, angle); err == nil {
			pubs = savedMapPublications(robot, availability, img, s.valetudo)
		} else {
			slog.Warn("saved map not rendered", "device_id", robotID, "error", err)
		}
	} else if !known && s.valetudo {
		pubs = savedMapClear(robotID) // Remove the previous PNG entity in Valetudo-only mode.
	}
	if s.valetudo {
		pose := s.projectablePose(robotID, frame, now)
		if payload, segments, err := robotmap.EncodeValetudo(frame, angle, pose); err == nil {
			cached.lastPose = pose
			s.cached[robotID] = cached
			pubs = append(pubs, valetudoMapPublications(robotID, payload, segments)...)
		} else {
			slog.Warn("saved map not exported as Valetudo", "device_id", robotID, "error", err)
		}
	}
	return pubs
}

func (s *savedMapWatcher) projectablePose(robotID string, f robotmap.Frame, now time.Time) robotmap.Pose {
	if l := s.live[robotID]; l != nil {
		pose := l.current(now)
		if f.ContainsPose(pose) {
			return pose
		}
	}
	return robotmap.Pose{}
}

func (s *savedMapWatcher) refreshValetudoPose(robotID string, now time.Time) []publication {
	c, ok := s.cached[robotID]
	if !ok {
		return nil
	}
	pose := s.projectablePose(robotID, c.frame, now)
	if pose == c.lastPose {
		return nil
	}
	payload, _, err := robotmap.EncodeValetudo(c.frame, c.angle, pose)
	if err != nil {
		slog.Warn("live position not exported", "device_id", robotID, "error", err)
		return nil
	}
	c.lastPose = pose
	s.cached[robotID] = c
	return []publication{{robotStateTopic(robotID, "MapData/map-data"), string(payload), true}}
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
