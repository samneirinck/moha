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
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxCAPEMBytes       = 64 << 10
	maxTopicFilterBytes = 65535 // MQTT UTF-8 length field is 16 bits.
)

type config struct {
	MQTTURL          string `json:"mqtt_url"`
	MQTTCAPEM        string `json:"mqtt_ca_pem,omitempty"`
	MQTTTopicFilter  string `json:"mqtt_topic_filter,omitempty"`
	MQTTForwardURL   string `json:"mqtt_forward_url,omitempty"`
	MQTTForwardCAPEM string `json:"mqtt_forward_ca_pem,omitempty"`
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
	source, err := cfg.broker()
	if err != nil {
		return err
	}
	if cfg.MQTTTopicFilter != "" && !validTopicFilter(cfg.MQTTTopicFilter) {
		return errors.New("enter an MQTT topic filter such as sensors/+/temperature or sensors/#")
	}
	if cfg.MQTTForwardURL == "" {
		if cfg.MQTTForwardCAPEM != "" {
			return errors.New("a destination CA certificate requires a destination broker URL")
		}
		return nil
	}
	if cfg.MQTTTopicFilter == "" {
		return errors.New("a destination broker requires a source topic filter")
	}
	destination, err := newBrokerSettings(cfg.MQTTForwardURL, cfg.MQTTForwardCAPEM)
	if err != nil {
		return fmt.Errorf("destination broker: %w", err)
	}
	_, sourceAddress, _ := strings.Cut(source.endpoint, "://")
	_, destinationAddress, _ := strings.Cut(destination.endpoint, "://")
	if strings.EqualFold(sourceAddress, destinationAddress) {
		return errors.New("the source and destination must be different brokers")
	}
	return nil
}

func validTopicFilter(filter string) bool {
	if filter == "" || len(filter) > maxTopicFilterBytes || !utf8.ValidString(filter) ||
		strings.ContainsRune(filter, 0) || strings.HasPrefix(filter, "$share/") {
		return false
	}
	levels := strings.Split(filter, "/")
	for i, level := range levels {
		if strings.ContainsAny(level, "#+") && level != "+" && !(level == "#" && i == len(levels)-1) {
			return false
		}
	}
	return true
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
		if env != (config{}) {
			return config{}, errors.New("MQTT environment settings require MQTT_URL")
		}
		data, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return config{}, nil
		case err != nil:
			return config{}, fmt.Errorf("read config: %w", err)
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			return config{}, errors.New("config must be a JSON object with an mqtt_url field")
		}
	}
	if err := cfg.validate(); err != nil {
		return config{}, fmt.Errorf("invalid MQTT settings: %w", err)
	}
	return cfg, nil
}

func saveConfig(path string, cfg config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".moha-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(cfg)
	closeErr := file.Close()
	if err := errors.Join(encodeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
