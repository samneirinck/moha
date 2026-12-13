package moha

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxCAPEMBytes  = 64 << 10
	defaultMQTTURL = "mqtt://localhost:1883"
)

var movaDIDPattern = regexp.MustCompile(`^-?[0-9]{1,20}$`)

type config struct {
	MQTTURL            string `json:"mqtt_url"`
	MQTTCAPEM          string `json:"mqtt_ca_pem,omitempty"`
	MOVADeviceID       string `json:"mova_device_id,omitempty"`
	capture            *robotCapture
	uploads            *uploadService
	savedMapDir        string
	valetudoMap        bool
	publishSavedMapPNG bool
}

type brokerSettings struct {
	endpoint, username, password string
	tlsConfig                    *tls.Config
}

func (cfg config) broker() (brokerSettings, error) {
	return newBrokerSettings(cfg.MQTTURL, cfg.MQTTCAPEM)
}

func newBrokerSettings(rawURL, caPEM string) (brokerSettings, error) {
	if len(rawURL) > 2048 {
		return brokerSettings{}, errors.New("broker URL is too long")
	}
	endpoint, user, pass, err := parseBroker(rawURL)
	if err != nil {
		return brokerSettings{}, err
	}
	settings := brokerSettings{endpoint, user, pass, &tls.Config{MinVersion: tls.VersionTLS12}}
	if caPEM != "" {
		if !strings.HasPrefix(endpoint, "ssl://") {
			return brokerSettings{}, errors.New("a CA certificate requires an mqtts:// broker URL")
		}
		roots, err := parseCAPEM(caPEM)
		if err != nil {
			return brokerSettings{}, err
		}
		settings.tlsConfig.RootCAs = roots
	}
	return settings, nil
}

func (cfg config) validate() error {
	if cfg.MOVADeviceID != "" && !movaDIDPattern.MatchString(cfg.MOVADeviceID) {
		return errors.New("enter a numeric MOVA device ID from the robot's MQTT topic")
	}
	_, err := cfg.broker()
	return err
}

// parseCAPEM accepts only public CA certificates, never private keys.
func parseCAPEM(raw string) (*x509.CertPool, error) {
	if len(raw) > maxCAPEMBytes {
		return nil, errors.New("CA certificate file must be at most 64 KiB")
	}
	invalid := errors.New("upload a public CA certificate in PEM format, without a private key")
	input := bytes.TrimSpace([]byte(raw))
	if len(input) == 0 {
		return nil, invalid
	}
	pool := x509.NewCertPool()
	for len(input) > 0 {
		block, rest := pem.Decode(input)
		// pem.Decode can skip malformed blocks; reject rather than skip them.
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 ||
			!bytes.HasPrefix(input, []byte("-----BEGIN CERTIFICATE-----")) ||
			bytes.Count(input[:len(input)-len(rest)], []byte("-----BEGIN ")) != 1 {
			return nil, invalid
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA {
			return nil, invalid
		}
		pool.AddCert(cert)
		input = bytes.TrimSpace(rest)
	}
	return pool, nil
}

// parseBroker keeps credentials out of the endpoint passed to the MQTT library.
func parseBroker(raw string) (endpoint, username, password string, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return "", "", "", errors.New("enter an MQTT broker URL such as mqtt://broker:1883 or mqtts://broker:8883")
	}

	var scheme, defaultPort string
	switch u.Scheme {
	case "mqtt":
		scheme, defaultPort = "tcp", "1883"
	case "mqtts":
		scheme, defaultPort = "ssl", "8883"
	default:
		return "", "", "", errors.New("broker URL must use mqtt:// or mqtts://")
	}
	port := u.Port()
	if port == "" && !strings.HasSuffix(u.Host, ":") {
		port = defaultPort
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", "", "", errors.New("broker port must be between 1 and 65535")
	}

	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
	}
	return (&url.URL{Scheme: scheme, Host: net.JoinHostPort(u.Hostname(), strconv.Itoa(n))}).String(), username, password, nil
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
			if env.MOVADeviceID != "" {
				cfg.MOVADeviceID = env.MOVADeviceID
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
