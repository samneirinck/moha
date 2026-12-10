package moha

import (
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

type webApp struct {
	configPath string
	ready      chan config
	online     atomic.Bool

	mu         sync.Mutex
	configured bool
}

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Moha</title>
  <style>body{font:1rem system-ui;max-width:38rem;margin:3rem auto;padding:0 1rem}input{width:100%;box-sizing:border-box;margin:.5rem 0}input,button{font:inherit;padding:.45rem}</style>
</head>
<body>
  <h1>Moha</h1>
  {{if .Configured}}
    <p>MQTT: {{if .Online}}connected{{else}}waiting for broker{{end}}.</p>
    <p>When connected, Moha publishes a connectivity sensor to Home Assistant.</p>
  {{else}}
    <p>Set up an MQTT broker to discover Moha in Home Assistant.</p>
    {{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
    <form method="post" action="/setup" enctype="multipart/form-data">
      <label for="mqtt_url">MQTT broker URL</label>
      <input id="mqtt_url" name="mqtt_url" type="password" placeholder="mqtt://broker:1883" required autocomplete="off" maxlength="2048">
      <p>For authentication, use <code>mqtt://user:password@broker:1883</code>. Use <code>mqtts://</code> for TLS.</p>
      <label for="mqtt_ca">Broker CA certificate (optional)</label>
      <input id="mqtt_ca" name="mqtt_ca" type="file" accept=".pem,.crt,.cer" aria-describedby="ca-help">
      <p id="ca-help">For an <code>mqtts://</code> broker with a private CA, upload its public PEM certificate (max 64 KiB). Do not upload a private key. Leave blank to use the system trust store.</p>
      <fieldset>
        <legend>Receive and forward events (optional)</legend>
        <label for="mqtt_topic_filter">Source topic filter</label>
        <input id="mqtt_topic_filter" name="mqtt_topic_filter" placeholder="sensors/#" aria-describedby="filter-help">
        <p id="filter-help">Use a narrow filter. Leave blank for Home Assistant discovery only.</p>
        <label for="mqtt_forward_url">Destination broker URL</label>
        <input id="mqtt_forward_url" name="mqtt_forward_url" type="password" placeholder="mqtt://other-broker:1883" autocomplete="off" maxlength="2048" aria-describedby="forward-help">
        <p id="forward-help">Leave blank for local handling only. Forward to a different broker, and don't route these topics back to the source. Forwarding has no durable queue.</p>
        <label for="mqtt_forward_ca">Destination CA certificate (optional)</label>
        <input id="mqtt_forward_ca" name="mqtt_forward_ca" type="file" accept=".pem,.crt,.cer">
      </fieldset>
      <button type="submit">Save and connect</button>
    </form>
  {{end}}
</body>
</html>`))

func (app *webApp) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", app.home)
	mux.HandleFunc("GET /setup", app.home)
	mux.HandleFunc("POST /setup", app.setup)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return http.NewCrossOriginProtection().Handler(mux)
}

func (app *webApp) home(w http.ResponseWriter, _ *http.Request) {
	app.mu.Lock()
	configured := app.configured
	app.mu.Unlock()
	app.render(w, http.StatusOK, configured, "")
}

func (app *webApp) render(w http.ResponseWriter, status int, configured bool, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(status)
	if err := page.Execute(w, struct {
		Configured, Online bool
		Error              string
	}{configured, app.online.Load(), message}); err != nil {
		slog.Debug("render page", "error", err)
	}
}

func (app *webApp) setup(w http.ResponseWriter, r *http.Request) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.configured {
		http.Error(w, "setup is already complete", http.StatusConflict)
		return
	}

	const maxSetupBytes = 2*maxCAPEMBytes + maxTopicFilterBytes + (16 << 10)
	r.Body = http.MaxBytesReader(w, r.Body, maxSetupBytes)
	if err := r.ParseMultipartForm(maxSetupBytes); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			app.render(w, http.StatusRequestEntityTooLarge, false, "Setup upload is too large. Each CA file is limited to 64 KiB.")
		} else {
			app.render(w, http.StatusBadRequest, false, "Invalid setup form.")
		}
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	cfg := config{
		MQTTURL:         strings.TrimSpace(r.PostForm.Get("mqtt_url")),
		MQTTTopicFilter: r.PostForm.Get("mqtt_topic_filter"),
		MQTTForwardURL:  strings.TrimSpace(r.PostForm.Get("mqtt_forward_url")),
	}
	var err error
	cfg.MQTTCAPEM, err = readCAUpload(r, "mqtt_ca")
	if err == nil {
		cfg.MQTTForwardCAPEM, err = readCAUpload(r, "mqtt_forward_ca")
	}
	if err != nil {
		app.render(w, http.StatusBadRequest, false, err.Error())
		return
	}
	if err := cfg.validate(); err != nil {
		app.render(w, http.StatusBadRequest, false, err.Error())
		return
	}
	if err := saveConfig(app.configPath, cfg); err != nil {
		slog.Error("save config", "error", err)
		app.render(w, http.StatusInternalServerError, false, "Could not save settings. Check the server logs.")
		return
	}
	app.configured = true
	app.ready <- cfg
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func readCAUpload(r *http.Request, field string) (string, error) {
	if r.MultipartForm == nil {
		return "", nil
	}
	files := r.MultipartForm.File[field]
	if len(files) == 0 {
		return "", nil
	}
	if len(files) != 1 || files[0].Size == 0 || files[0].Size > maxCAPEMBytes {
		return "", errors.New("upload one non-empty CA file per broker, at most 64 KiB")
	}
	file, err := files[0].Open()
	if err != nil {
		return "", errors.New("could not read the CA certificate file")
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return "", errors.New("could not read the CA certificate file")
	}
	return string(data), nil
}
