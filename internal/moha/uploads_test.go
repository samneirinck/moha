package moha

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const uploadQueryTopic = "/query/1234567890/account/mova.vacuum.r2582a/eu/"

func TestLocalUpload(t *testing.T) {
	dir := t.TempDir()
	s, err := newUploadService("http://robot-lan:8080/", dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	q, ok := parseRobotMessage(uploadQueryTopic, []byte(`{"id":2104,"did":1234567890,"data":{"id":2104,"method":"_sync.gen_tmp_presigned_url","params":{"indexes":[0,1]}}}`), false)
	if !ok {
		t.Fatal("query not parsed")
	}
	p, ok := s.reply(q)
	if !ok || p.topic != "/result/1234567890/" || p.retained {
		t.Fatalf("unexpected reply: %+v", p)
	}
	var body struct {
		ID     uint64 `json:"id"`
		Result struct {
			URLs []uploadEntry `json:"urls"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(p.payload), &body); err != nil || body.ID != 2104 || len(body.Result.URLs) != 2 {
		t.Fatalf("bad reply: %+v (%v)", body, err)
	}
	pattern := regexp.MustCompile(`^http://robot-lan:8080/uploads/[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
	for i, u := range body.Result.URLs {
		if !pattern.MatchString(u.URL) || u.Index != i || !u.OK || u.Method != "PUT" || u.Expires != now.Add(time.Hour).Unix() || u.Password == "" {
			t.Fatalf("bad entry %d", i)
		}
	}
	if body.Result.URLs[0].URL == body.Result.URLs[1].URL {
		t.Fatal("tokens must be unique")
	}
	request := func(method, url string, body io.Reader, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, url, body))
		if w.Code != want {
			t.Fatalf("%s: %d want %d", method, w.Code, want)
		}
	}
	u := body.Result.URLs[0]
	request("HEAD", u.URL, nil, 200)
	request("POST", u.URL, nil, 405)
	req := httptest.NewRequest("PUT", u.URL, strings.NewReader("x"))
	req.ContentLength = maxUploadBytes + 1
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 413 {
		t.Fatalf("oversize: %d", w.Code)
	}
	request("PUT", u.URL, strings.NewReader("frame"), 200)
	request("PUT", u.URL, strings.NewReader("replay"), 404)
	data, err := os.ReadFile(filepath.Join(dir, "1234567890", "0"))
	if err != nil || string(data) != "frame" {
		t.Fatalf("stored data %q (%v)", data, err)
	}
	now = now.Add(time.Hour)
	request("PUT", body.Result.URLs[1].URL, strings.NewReader("expired"), 404)
}

func TestLocalUploadRejectsBadQueries(t *testing.T) {
	s, err := newUploadService("http://127.0.0.1:8080", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, params := range []string{`{}`, `{"indexes":[]}`, `{"indexes":[null]}`, `{"indexes":[true]}`, `{"indexes":["1"]}`, `{"indexes":[-1]}`, `{"indexes":[256]}`} {
		q, _ := parseRobotMessage(uploadQueryTopic, []byte(`{"id":1,"data":{"method":"_sync.gen_tmp_presigned_url","params":`+params+`}}`), false)
		if _, ok := s.reply(q); ok {
			t.Errorf("accepted %s", params)
		}
	}
	if _, err := newUploadService("http://user:pass@robot-lan/uploads", t.TempDir()); err == nil {
		t.Fatal("accepted invalid origin")
	}
	if _, ok := (*uploadService)(nil).reply(robotMessage{}); ok {
		t.Fatal("disabled upload service replied")
	}
}
