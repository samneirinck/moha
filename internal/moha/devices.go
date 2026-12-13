package moha

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// Keep discovered identities separate from broker credentials and web setup.
// A registry belongs to one broker endpoint; do not address its old IDs on a new broker.
type deviceRegistry struct {
	path, broker string
	robots       map[string]movaRobot
}

type storedDevices struct {
	Broker  string         `json:"broker"`
	Devices []storedDevice `json:"devices"`
}

type storedDevice struct {
	DID      string `json:"did"`
	Model    string `json:"model"`
	Firmware string `json:"firmware,omitempty"`
}

func loadDevices(path, brokerEndpoint string) (*deviceRegistry, error) {
	registry := &deviceRegistry{path: path, broker: brokerEndpoint, robots: make(map[string]movaRobot)}
	payload, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return registry, nil
	}
	if err != nil {
		return registry, err
	}
	var saved storedDevices
	if err := json.Unmarshal(payload, &saved); err != nil {
		return registry, fmt.Errorf("invalid device registry: %w", err)
	}
	if saved.Broker != brokerEndpoint {
		return registry, nil
	}
	for _, device := range saved.Devices {
		kind := movaModelKind(device.Model)
		if !movaDIDPattern.MatchString(device.DID) || kind == "" {
			continue
		}
		firmware := ""
		if len(device.Firmware) <= 128 {
			firmware = strings.TrimSpace(device.Firmware)
		}
		registry.robots[device.DID] = movaRobot{did: device.DID, model: device.Model, kind: kind, firmware: firmware}
	}
	return registry, nil
}

func (r *deviceRegistry) remember(robot movaRobot) error {
	if r.robots[robot.did] == robot {
		return nil
	}
	r.robots[robot.did] = robot
	saved := storedDevices{Broker: r.broker}
	for _, did := range slices.Sorted(maps.Keys(r.robots)) {
		robot := r.robots[did]
		if robot.model != "" {
			saved.Devices = append(saved.Devices, storedDevice{DID: did, Model: robot.model, Firmware: robot.firmware})
		}
	}
	return saveJSON(r.path, saved)
}
