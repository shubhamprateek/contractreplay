package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shubhamprateek/contractreplay/internal/replay"
)

func TestDemoThroughHTTP(t *testing.T) {
	h := newHandler()
	s := httptest.NewRecorder()
	h.ServeHTTP(s, httptest.NewRequest("GET", "/demo.json", nil))
	if s.Code != 200 {
		t.Fatalf("demo: %d", s.Code)
	}
	r := httptest.NewRequest("POST", "/api/compare", bytes.NewReader(s.Body.Bytes()))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("compare: %d %s", w.Code, w.Body)
	}
	var report replay.Report
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 6 || report.Counts["regression"] != 3 || report.Counts["existing-failure"] != 1 || report.Counts["unchanged-pass"] != 2 {
		t.Fatalf("unexpected demo report %+v", report.Counts)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("security headers missing")
	}
}

func TestHTTPBounds(t *testing.T) {
	h := newHandler()
	for _, c := range []struct {
		method, path, media, body string
		status                    int
	}{
		{"GET", "/api/compare", "", "", 405}, {"POST", "/api/compare", "text/plain", "{}", 415},
		{"POST", "/api/compare", "application/json", "{}", 400},
		{"POST", "/api/compare", "application/json", strings.Repeat(" ", replay.MaxInputBytes+1), 413},
		{"GET", "/", "", "", 200}, {"GET", "/style.css", "", "", 200}, {"GET", "/healthz", "", "", 200},
		{"GET", "/api/missing", "", "", 404}, {"POST", "/", "", "", 405},
	} {
		t.Run(c.method+c.path+c.media, func(t *testing.T) {
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			r.Header.Set("Content-Type", c.media)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.status {
				t.Fatalf("got %d want %d body=%s", w.Code, c.status, w.Body)
			}
		})
	}
}

type stalledReader struct {
	once    sync.Once
	started chan<- struct{}
	release <-chan struct{}
}

func (r *stalledReader) Read(p []byte) (int, error) {
	r.once.Do(func() { r.started <- struct{}{} })
	<-r.release
	return 0, io.EOF
}
func TestAdmissionAndHealth(t *testing.T) {
	h := newHandler()
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPost, "/api/compare", &stalledReader{started: started, release: release})
			r.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(httptest.NewRecorder(), r)
		}()
	}
	for i := 0; i < 4; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("request never entered")
		}
	}
	r := httptest.NewRequest("POST", "/api/compare", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("overload response %d", w.Code)
	}
	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest("GET", "/healthz", nil))
	if health.Code != 200 {
		t.Fatal("health blocked by load")
	}
	once.Do(func() { close(release) })
	wg.Wait()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatalf("admission not released: %d", w.Code)
	}
}
