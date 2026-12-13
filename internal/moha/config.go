package moha

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"moha/internal/broker"
)

const defaultMQTTURL = "mqtt://localhost:1883"

var robotIDPattern = regexp.MustCompile(`^-?[0-9]{1,20}$`)

type config struct {
	MQTTURL            string `json:"mqtt_url"`
	MQTTCAPEM          string `json:"mqtt_ca_pem,omitempty"`
	RobotID            string `json:"mova_device_id,omitempty"`
	capture            *robotCapture
	uploads            *uploadService
	savedMapDir        string
	valetudoMap        bool
	publishSavedMapPNG bool
}

func (cfg config) broker() (broker.Settings, error) {
	return broker.New(cfg.MQTTURL, cfg.MQTTCAPEM)
}

func (cfg config) validate() error {
	if cfg.RobotID != "" && !robotIDPattern.MatchString(cfg.RobotID) {
		return errors.New("enter the numeric robot ID from the robot's MQTT topic")
	}
	_, err := cfg.broker()
	return err
}

func loadConfig(path string, env config) (config, error) {
	cfg := env
	if env.MQTTURL == "" {
		data, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			cfg.MQTTURL = defaultMQTTURL
		case err != nil:
			return config{}, fmt.Errorf("read config: %w", err)
		default:
			if err := json.Unmarshal(data, &cfg); err != nil {
				return config{}, errors.New("config must be a JSON object with an mqtt_url field")
			}
			if env.RobotID != "" {
				cfg.RobotID = env.RobotID
			}
		}
	}
	if err := cfg.validate(); err != nil {
		return config{}, fmt.Errorf("invalid MQTT settings: %w", err)
	}
	return cfg, nil
}

func saveConfig(path string, cfg config) error {
	return saveJSON(path, cfg)
}

func saveJSON(path string, value any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".moha-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(value)
	closeErr := file.Close()
	if err := errors.Join(encodeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
