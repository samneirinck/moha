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

// robotRegistry remembers robot identities for one MQTT broker endpoint.
// An ID learned on one broker must not be used to address a robot on another.
type robotRegistry struct {
	path, broker string
	robots       map[string]robotIdentity
}

type storedRobotRegistry struct {
	Broker string        `json:"broker"`
	Robots []storedRobot `json:"devices"`
}

type storedRobot struct {
	RobotID  string `json:"did"`
	Model    string `json:"model"`
	Firmware string `json:"firmware,omitempty"`
}

func loadRobotRegistry(path, brokerEndpoint string) (*robotRegistry, error) {
	registry := &robotRegistry{path: path, broker: brokerEndpoint, robots: make(map[string]robotIdentity)}
	payload, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return registry, nil
	}
	if err != nil {
		return registry, err
	}
	var saved storedRobotRegistry
	if err := json.Unmarshal(payload, &saved); err != nil {
		return registry, fmt.Errorf("invalid robot registry: %w", err)
	}
	if saved.Broker != brokerEndpoint {
		return registry, nil
	}
	for _, robot := range saved.Robots {
		kind := robotKindFromModel(robot.Model)
		if !robotIDPattern.MatchString(robot.RobotID) || kind == "" {
			continue
		}
		firmware := ""
		if len(robot.Firmware) <= 128 {
			firmware = strings.TrimSpace(robot.Firmware)
		}
		registry.robots[robot.RobotID] = robotIdentity{robotID: robot.RobotID, model: robot.Model, kind: kind, firmware: firmware}
	}
	return registry, nil
}

func (r *robotRegistry) remember(robot robotIdentity) error {
	if r.robots[robot.robotID] == robot {
		return nil
	}
	r.robots[robot.robotID] = robot
	saved := storedRobotRegistry{Broker: r.broker}
	for _, robotID := range slices.Sorted(maps.Keys(r.robots)) {
		robot := r.robots[robotID]
		if robot.model != "" {
			saved.Robots = append(saved.Robots, storedRobot{RobotID: robotID, Model: robot.model, Firmware: robot.firmware})
		}
	}
	return saveJSON(r.path, saved)
}
