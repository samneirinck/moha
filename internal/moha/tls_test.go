package moha

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"moha/internal/broker"
)

func testCA(t *testing.T) (string, tls.Certificate) {
	t.Helper()
	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Moha test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	serverPub, serverKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, server, ca, serverPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		tls.Certificate{Certificate: [][]byte{serverDER}, PrivateKey: serverKey}
}

func TestBrokerTLS(t *testing.T) {
	caPEM, serverCert := testCA(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{serverCert}}
	server.StartTLS()
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		name, caPEM, hostname string
		wantError             bool
	}{
		{name: "uploaded CA", caPEM: caPEM},
		{name: "untrusted CA", wantError: true},
		{name: "hostname mismatch", caPEM: caPEM, hostname: "other.example", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config{MQTTURL: strings.Replace(server.URL, "https://", "mqtts://", 1), MQTTCAPEM: tc.caPEM}
			connection, err := cfg.broker()
			if err != nil {
				t.Fatal(err)
			}
			tlsConfig := connection.ClientOptions("tls-test").TLSConfig
			tlsConfig.ServerName = tc.hostname
			client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}, Timeout: 3 * time.Second}
			defer client.CloseIdleConnections()
			resp, err := client.Get(server.URL)
			if resp != nil {
				resp.Body.Close()
			}
			if tc.wantError {
				var verifyErr *tls.CertificateVerificationError
				if !errors.As(err, &verifyErr) {
					t.Fatalf("expected TLS verification error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestParseCAPEMRejectsNonCACertificates(t *testing.T) {
	ca, serverCert := testCA(t)
	leaf := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCert.Certificate[0]}))
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not for upload")}))
	for _, input := range []string{
		"not PEM",
		leaf,
		ca + key,
		key + ca,
		"-----BEGIN CERTIFICATE-----\nbad\n" + key + ca,
		strings.Repeat("x", broker.MaxCAPEMBytes+1),
	} {
		if _, err := broker.New("mqtts://broker", input); err == nil {
			t.Fatal("accepted invalid CA upload")
		}
	}
}
