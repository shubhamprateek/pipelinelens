package main

import (
	"context"
	"encoding/json"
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

func TestComparisonHTTPContract(t *testing.T) {
	handler := newHandler()
	for _, tc := range []struct {
		suffix        string
		code          int
		hasComparison bool
	}{
		{"", 200, false},
		{`,"comparisonRunnerLimit":null`, 200, false},
		{`,"comparisonRunnerLimit":2`, 200, true},
		{`,"comparisonRunnerLimit":0`, 400, false},
		{`,"comparisonRunnerLimit":101`, 400, false},
		{`,"comparisonRunnerLimit":2.5`, 400, false},
	} {
		body := `{"runnerLimit":1,"jobs":[{"id":"a","durationMs":10},{"id":"b","durationMs":5}]` + tc.suffix + "}"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/analyze", strings.NewReader(body)))
		if w.Code != tc.code {
			t.Fatalf("suffix %s: status %d, body %s", tc.suffix, w.Code, w.Body.String())
		}
		if w.Code != 200 {
			continue
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		_, exists := result["comparison"]
		if exists != tc.hasComparison || string(result["makespanMs"]) != "15" {
			t.Fatalf("unexpected response %s", w.Body.String())
		}
		if exists && !strings.Contains(string(result["comparison"]), `"finishDeltaMs":-5`) {
			t.Fatalf("wrong comparison %s", result["comparison"])
		}
	}
}

func TestSweepHTTPContract(t *testing.T) {
	handler := newHandler()
	for _, tc := range []struct {
		suffix  string
		status  int
		present bool
	}{
		{"", 200, false}, {`,"sweepMaxRunners":null`, 200, false}, {`,"sweepMaxRunners":3`, 200, true},
		{`,"sweepMaxRunners":0`, 400, false}, {`,"sweepMaxRunners":21`, 400, false}, {`,"sweepMaxRunners":2.5`, 400, false},
	} {
		body := `{"runnerLimit":2,"jobs":[{"id":"a","durationMs":10},{"id":"b","durationMs":5}]` + tc.suffix + "}"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/analyze", strings.NewReader(body)))
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.suffix, w.Code, w.Body.String())
		}
		if w.Code != 200 {
			continue
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		_, exists := result["capacitySweep"]
		if exists != tc.present || string(result["makespanMs"]) != "10" {
			t.Fatal(w.Body.String())
		}
		if exists && !strings.Contains(string(result["capacitySweep"]), `"fastestRunnerLimit":2`) {
			t.Fatal(w.Body.String())
		}
	}
}

func TestCanceledAnalysisReleasesAdmissionSlot(t *testing.T) {
	handler := limitAnalyses(1, http.HandlerFunc(analyzeHandler))
	body := `{"runnerLimit":2,"jobs":[{"id":"a","durationMs":5}],"sweepMaxRunners":3}`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/analyze", strings.NewReader(body)).WithContext(ctx))
	if w.Code != http.StatusRequestTimeout || !strings.Contains(w.Body.String(), "analysis canceled") || strings.Contains(w.Body.String(), "makespanMs") {
		t.Fatalf("canceled analysis returned %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/analyze", strings.NewReader(body)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "capacitySweep") {
		t.Fatalf("capacity not released: %d %s", w.Code, w.Body.String())
	}
}
