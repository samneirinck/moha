package moha

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tmpUploadMethod = "_sync.gen_tmp_presigned_url"
	uploadTTL       = time.Hour
	maxUploadBytes  = 16 << 20
	maxUploadGrants = 256
)

type uploadGrant struct {
	did     string
	index   int
	expires time.Time
	busy    bool
}

type uploadService struct {
	baseURL, dir string
	now          func() time.Time
	mu           sync.Mutex
	grants       map[string]*uploadGrant
	receiving    chan struct{}
}

func newUploadService(baseURL, dir string) (*uploadService, error) {
	if baseURL == "" {
		return nil, nil
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(baseURL, "?#") {
		return nil, errors.New("MOVA_UPLOAD_BASE_URL must be an HTTP(S) origin without credentials, path, query or fragment")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create upload directory: %w", err)
	}
	return &uploadService{strings.TrimSuffix(u.String(), "/"), dir, time.Now, sync.Mutex{}, make(map[string]*uploadGrant), make(chan struct{}, 8)}, nil
}

func uploadUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type uploadEntry struct {
	URL      string `json:"url"`
	Method   string `json:"method"`
	OK       bool   `json:"ok"`
	Object   string `json:"obj_name"`
	Expires  int64  `json:"expires_time"`
	Password string `json:"pwd"`
	Index    int    `json:"index"`
}

func (s *uploadService) reply(traffic movaTraffic) (publication, bool) {
	if s == nil || traffic.topicKind != "query" || traffic.method != tmpUploadMethod || traffic.robot.model != v50Model || traffic.requestID == nil || !movaDIDPattern.MatchString(traffic.robot.did) {
		return publication{}, false
	}
	var req struct {
		Indexes []*int `json:"indexes"`
	}
	if json.Unmarshal(traffic.params, &req) != nil || len(req.Indexes) == 0 || len(req.Indexes) > 16 {
		return publication{}, false
	}
	for _, i := range req.Indexes {
		if i == nil || *i < 0 || *i > 255 {
			return publication{}, false
		}
	}
	// Keep request order and use the reference's empty-UID object name.
	did := traffic.robot.did
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, g := range s.grants {
		if !g.busy && !now.Before(g.expires) {
			delete(s.grants, token)
		}
	}
	if len(s.grants)+len(req.Indexes) > maxUploadGrants {
		return publication{}, false
	}
	entries := make([]uploadEntry, 0, len(req.Indexes))
	for _, i := range req.Indexes {
		token := uploadUUID()
		expires := now.Add(uploadTTL)
		s.grants[token] = &uploadGrant{did: did, index: *i, expires: expires}
		entries = append(entries, uploadEntry{s.baseURL + "/uploads/" + token, http.MethodPut, true, "ali_dreame//" + did + "/" + strconv.Itoa(*i), expires.Unix(), uploadUUID(), *i})
	}
	body, err := json.Marshal(struct {
		ID     uint64                   `json:"id"`
		Result map[string][]uploadEntry `json:"result"`
	}{*traffic.requestID, map[string][]uploadEntry{"urls": entries}})
	if err != nil {
		panic(err)
	} // Reply fields are JSON-compatible.
	return publication{"/result/" + did + "/", string(body), false}, true
}

func (s *uploadService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.URL.Path, "/uploads/")
	if !ok || len(token) != 36 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.mu.Lock()
	g := s.grants[token]
	if g == nil || !s.now().Before(g.expires) {
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Allow", "PUT, GET, HEAD, OPTIONS")
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return // Probe only; never serve upload bytes.
	case http.MethodPut:
	default:
		s.mu.Unlock()
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if g.busy {
		s.mu.Unlock()
		http.Error(w, "upload in progress", http.StatusConflict)
		return
	}
	select {
	case s.receiving <- struct{}{}:
	default:
		s.mu.Unlock()
		http.Error(w, "upload slots busy", http.StatusServiceUnavailable)
		return
	}
	g.busy = true
	s.mu.Unlock()
	success := false
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		<-s.receiving
		if success {
			delete(s.grants, token)
		} else {
			g.busy = false
		}
	}()
	if r.ContentLength > maxUploadBytes {
		http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
		return
	}
	n, err := s.store(w, r, g)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
		} else {
			slog.Warn("map upload failed", "device_id", g.did, "index", g.index, "error", err)
			http.Error(w, "upload failed", http.StatusInternalServerError)
		}
		return
	}
	success = true
	slog.Info("received map upload", "device_id", g.did, "index", g.index, "bytes", n)
	_, _ = io.WriteString(w, "ok\n")
}

func (s *uploadService) store(w http.ResponseWriter, r *http.Request, g *uploadGrant) (int64, error) {
	dir := filepath.Join(s.dir, g.did)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(dir, ".upload-*.part")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	n, copyErr := io.Copy(f, http.MaxBytesReader(w, r.Body, maxUploadBytes))
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return n, err
	}
	if n == 0 {
		return 0, errors.New("empty map upload")
	}
	return n, os.Rename(f.Name(), filepath.Join(dir, strconv.Itoa(g.index)))
}
