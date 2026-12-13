// Package broker builds MQTT client settings and bounds broker operations.
package broker

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// MaxCAPEMBytes bounds an uploaded MQTT CA certificate bundle.
const MaxCAPEMBytes = 64 << 10

// Settings holds a validated broker endpoint, credentials, and TLS configuration.
type Settings struct {
	endpoint, username, password string
	tlsConfig                    *tls.Config
}

// New validates an MQTT URL and an optional PEM CA bundle.
func New(rawURL, caPEM string) (Settings, error) {
	if len(rawURL) > 2048 {
		return Settings{}, errors.New("broker URL is too long")
	}
	endpoint, user, pass, err := parseBroker(rawURL)
	if err != nil {
		return Settings{}, err
	}
	settings := Settings{endpoint, user, pass, &tls.Config{MinVersion: tls.VersionTLS12}}
	if caPEM != "" {
		if !strings.HasPrefix(endpoint, "ssl://") {
			return Settings{}, errors.New("a CA certificate requires an mqtts:// broker URL")
		}
		roots, err := parseCAPEM(caPEM)
		if err != nil {
			return Settings{}, err
		}
		settings.tlsConfig.RootCAs = roots
	}
	return settings, nil
}

// parseCAPEM accepts only public CA certificates, never private keys.
func parseCAPEM(raw string) (*x509.CertPool, error) {
	if len(raw) > MaxCAPEMBytes {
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

// Endpoint returns the credential-free address used to identify the broker.
func (s Settings) Endpoint() string { return s.endpoint }
