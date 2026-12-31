package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	handler := newHandler()
	for _, tc := range []struct {
		method, path, body string
		code               int
		contains           string
	}{
		{"GET", "/", "", 200, "PipelineLens"},
		{"GET", "/app.js", "", 200, "function analyze"},
		{"GET", "/healthz", "", 200, "ok"},
		{"POST", "/api/analyze", `{"runnerLimit":2,"jobs":[{"id":"build","durationMs":2000,"dependsOn":[]},{"id":"test","durationMs":3000,"dependsOn":["build"]}]}`, 200, `"makespanMs":5000`},
		{"POST", "/api/analyze", `{"runnerLimit":1,"jobs":[]}`, 400, "error"},
		{"POST", "/api/analyze", `{"runnerLimit":1,"jobs":[],"unknown":true}`, 400, "invalid request JSON"},
		{"POST", "/api/analyze", `{"runnerLimit":1,"jobs":[]} {}`, 400, "expected one JSON object"},
		{"POST", "/api/analyze", strings.Repeat(" ", (512<<10)+1), 413, "512 KiB"},
		{"PUT", "/api/analyze", "", 405, ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("%s %s = %d %q, want %d substring %q", tc.method, tc.path, w.Code, w.Body.String(), tc.code, tc.contains)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing security header")
		}
	}
}

func TestAdmission(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	handler := limitAnalyses(1, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	go func() {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil))
		close(done)
	}()
	<-entered
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Errorf("expected overload response, got %d", w.Code)
	}
	close(release)
	<-done
}
