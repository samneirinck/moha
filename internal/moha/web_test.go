package moha

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetup(t *testing.T) {
	app := &webApp{
		configPath: filepath.Join(t.TempDir(), "config.json"),
		ready:      make(chan config, 1),
	}
	handler := app.handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	post := func(raw, fetchSite string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		form := url.Values{"mqtt_url": {raw}}
		r := httptest.NewRequest(http.MethodPost, "/setup", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if fetchSite != "" {
			r.Header.Set("Sec-Fetch-Site", fetchSite)
		}
		handler.ServeHTTP(w, r)
		return w
	}

	if w := get("/setup"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "multipart/form-data") || !strings.Contains(w.Body.String(), `name="mqtt_ca"`) {
		t.Fatal("expected a setup form")
	}
	if w := get("/healthz"); w.Code != http.StatusOK {
		t.Errorf("unconfigured web server should still be healthy, got %d", w.Code)
	}
	if w := post("mqtt://broker", "cross-site"); w.Code != http.StatusForbidden {
		t.Errorf("cross-site post returned %d", w.Code)
	}
	if w := post("invalid", "same-origin"); w.Code != http.StatusBadRequest {
		t.Errorf("invalid broker post returned %d", w.Code)
	}
	const broker = "mqtt://user:my-secret@broker"
	if w := post(broker, "same-origin"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("valid broker post returned %d", w.Code)
	}
	select {
	case cfg := <-app.ready:
		if cfg.MQTTURL != broker {
			t.Fatal("wrong broker delivered to MQTT worker")
		}
	default:
		t.Fatal("setup did not start MQTT worker")
	}
	if cfg, err := loadConfig(app.configPath, config{}); err != nil || cfg.MQTTURL != broker {
		t.Fatal("setup did not persist broker")
	}
	if w := get("/"); strings.Contains(w.Body.String(), "my-secret") || strings.Contains(w.Body.String(), "<form") {
		t.Fatal("configured page should not render credentials or a form")
	}
	if w := post("mqtt://other", "same-origin"); w.Code != http.StatusConflict {
		t.Errorf("second setup post returned %d", w.Code)
	}
}

func TestSetupCAUpload(t *testing.T) {
	caPEM, _ := testCA(t)
	app := &webApp{
		configPath: filepath.Join(t.TempDir(), "config.json"),
		ready:      make(chan config, 1),
	}
	handler := app.handler()
	post := func(broker, contents string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if err := form.WriteField("mqtt_url", broker); err != nil {
			t.Fatal(err)
		}
		for field, value := range map[string]string{
			"mqtt_topic_filter": "sensors/#",
			"mqtt_forward_url":  "mqtts://destination",
		} {
			if err := form.WriteField(field, value); err != nil {
				t.Fatal(err)
			}
		}
		for field, pem := range map[string]string{"mqtt_ca": contents, "mqtt_forward_ca": caPEM} {
			part, err := form.CreateFormFile(field, "broker-ca.pem")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(part, pem); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/setup", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	const broker = "mqtts://broker"
	for _, tc := range []struct {
		broker, contents string
		wantStatus       int
	}{
		{broker, "not a certificate", http.StatusBadRequest},
		{"mqtt://broker", caPEM, http.StatusBadRequest},
		{broker, "", http.StatusBadRequest},
		{broker, strings.Repeat("x", maxCAPEMBytes+1), http.StatusBadRequest},
		{broker, strings.Repeat("x", 220<<10), http.StatusRequestEntityTooLarge},
		{broker, caPEM, http.StatusSeeOther},
	} {
		if w := post(tc.broker, tc.contents); w.Code != tc.wantStatus {
			t.Fatalf("setup returned %d, want %d", w.Code, tc.wantStatus)
		}
	}

	want := config{
		MQTTURL: broker, MQTTCAPEM: caPEM,
		MQTTTopicFilter: "sensors/#", MQTTForwardURL: "mqtts://destination", MQTTForwardCAPEM: caPEM,
	}
	select {
	case cfg := <-app.ready:
		if cfg != want {
			t.Fatal("MQTT worker did not receive the uploaded CA")
		}
	default:
		t.Fatal("setup did not start MQTT worker")
	}
	if saved, err := loadConfig(app.configPath, config{}); err != nil || saved != want {
		t.Fatal("setup did not persist the uploaded CA")
	}
}
