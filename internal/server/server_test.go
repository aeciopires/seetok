// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package server_test

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/refresh"
	"github.com/aeciopires/seetok/internal/server"
	"github.com/aeciopires/seetok/internal/testutil"
	"github.com/aeciopires/seetok/web"
)

func newServer(t *testing.T, mode string) (*httptest.Server, *testutil.Env) {
	t.Helper()
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	m := observability.NewMetrics()
	observability.DeclareSeetok(m)
	s := &server.Server{
		Catalog: e.Catalog, Config: e.Config, Prices: func() *pricing.Table { return e.Table },
		PriceStatus: func() pricing.Status { return downloadedPrices },
		Rate:        func() currency.Status { return (&currency.Service{Display: "USD"}).Rate() },
		Metrics:     m, Log: e.Log, Mode: mode, Token: testToken,
	}
	if mode == "watch" {
		loop := &refresh.Loop{Runner: e.Runner}
		s.Runner, s.OnRefresh, s.NextRun = e.Runner, loop.Trigger, loop.NextRun
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, e
}

// downloadedPrices has a non-zero CacheAgeNS, which only a downloaded table sets.
var downloadedPrices = pricing.Status{Version: "2026-12-06.1", Source: "downloaded",
	DownloadedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), CacheAgeNS: int64(90 * time.Minute)}

const testToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// tokenTransport adds the session token to every request.
type tokenTransport struct{}

func (tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if r.Header.Get("X-Seetok-Token") == "" {
		r.Header.Set("X-Seetok-Token", testToken)
	}
	return http.DefaultTransport.RoundTrip(r)
}

var client = &http.Client{Transport: tokenTransport{}}

func get(t *testing.T, ts *httptest.Server, path string) (*http.Response, string) {
	t.Helper()
	resp, err := client.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestRoutes(t *testing.T) {
	ts, _ := newServer(t, "serve")
	routes := map[string]int{
		"/": 200, "/app/app.js?v=" + web.AssetHash(): 200, "/app/app.css": 200, "/app/icon.svg": 200, "/app/nope.js": 404,
		"/healthz": 200, "/readyz": 200, "/metrics": 200, "/api/v1/version": 200, "/api/v1/tools": 200, "/api/v1/status": 200,
		"/api/v1/summary?from=2026-11-01&to=2026-11-30": 200, "/api/v1/summary?from=bad": 400, "/api/v1/summary?tz=Asia/Kolkata": 200,
		"/api/v1/timeseries?granularity=week&group_by=model": 200, "/api/v1/timeseries?granularity=year": 400,
		"/api/v1/breakdown?dimension=project": 200, "/api/v1/breakdown?dimension=secret": 400,
		"/api/v1/sessions?page=1&page_size=2&sort=cost": 200, "/api/v1/sessions?page_size=501": 400,
		"/api/v1/sessions/claude-code:11111111-1111-4111-8111-111111111111": 200, "/api/v1/sessions/nope": 404,
		"/api/v1/models": 200, "/api/v1/sources": 200, "/api/v1/prices": 200, "/api/v1/dataset": 200,
		"/api/v1/export?format=json": 200, "/api/v1/export?format=html": 200, "/api/v1/export?format=xml": 400,
		"/api/v1/export?project_names=secret": 400, "/api/v1/export?anonymize=1": 200, "/api/v1/export?anonymize=maybe": 400, "/nope": 404,
	}
	for path, code := range routes {
		resp, body := get(t, ts, path)
		if resp.StatusCode != code {
			t.Errorf("GET %s = %d, want %d: %.200s", path, resp.StatusCode, code, body)
		}
		wantCSP := server.CSP
		if strings.Contains(path, "format=html") {
			wantCSP = "sandbox; default-src 'none'"
		}
		if resp.Header.Get("Content-Security-Policy") != wantCSP || resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			resp.Header.Get("X-Frame-Options") != "DENY" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: security headers missing", path)
		}
	}
	// Method restrictions.
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/version", nil)
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("X-Seetok-Request", "1")
	if resp, _ := client.Do(req); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("DELETE = %d", resp.StatusCode)
	}
	_, body := get(t, ts, "/")
	if strings.Contains(body, "<script>") || strings.Contains(body, "<style>") {
		t.Error("served index must not inline scripts or styles")
	}
}

// TestDatasetWithDownloadedPrices: encoding/json/v2 has no default format for
// time.Duration, so a downloaded table used to turn the dataset into a 500.
func TestDatasetWithDownloadedPrices(t *testing.T) {
	ts, _ := newServer(t, "serve")
	for _, path := range []string{"/api/v1/dataset", "/api/v1/prices"} {
		resp, body := get(t, ts, path)
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s = %d: %.200s", path, resp.StatusCode, body)
		}
		if !strings.Contains(body, `"cache_age_ns":5400000000000`) {
			t.Errorf("GET %s: cache_age_ns missing or not in nanoseconds: %.300s", path, body)
		}
	}
}

func TestHostAndOriginChecks(t *testing.T) {
	ts, _ := newServer(t, "watch")
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/version", nil)
	req.Host = "evil.example:8742"
	if resp, _ := client.Do(req); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("forged Host = %d", resp.StatusCode)
	}
	for _, h := range []string{"localhost:1", "[::1]:9"} {
		req.Host = h
		if resp, _ := client.Do(req); resp.StatusCode != 200 {
			t.Errorf("Host %s = %d", h, resp.StatusCode)
		}
	}
	post := func(origin, marker string) int {
		r, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/refresh", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if marker != "" {
			r.Header.Set("X-Seetok-Request", marker)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := post("", "1"); c != 403 {
		t.Errorf("missing Origin = %d", c)
	}
	if c := post("http://evil.example", "1"); c != 403 {
		t.Errorf("cross-origin = %d", c)
	}
	if c := post(ts.URL, ""); c != 403 {
		t.Errorf("missing marker = %d", c)
	}
	// The env collected just now: cooldown applies.
	if c := post(ts.URL, "1"); c != http.StatusTooManyRequests {
		t.Errorf("refresh within cooldown = %d", c)
	}
}

func TestRefreshConflicts(t *testing.T) {
	old := server.RefreshCooldown
	server.RefreshCooldown = 200 * time.Millisecond
	defer func() { server.RefreshCooldown = old }()
	ts, e := newServer(t, "watch")
	time.Sleep(server.RefreshCooldown + 100*time.Millisecond)
	r, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/refresh", nil)
	r.Header.Set("Origin", ts.URL)
	r.Header.Set("X-Seetok-Request", "1")
	id, err := e.Runner.Begin(context.Background(), "manual") // a run in progress
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := client.Do(r)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("refresh while running = %d", resp.StatusCode)
	}
	var body map[string]any
	json.UnmarshalRead(resp.Body, &body)
	resp.Body.Close()
	if int64(body["snapshot_id"].(float64)) != id {
		t.Errorf("409 body %v", body)
	}
	e.Runner.Execute(context.Background(), id, "manual")
	time.Sleep(server.RefreshCooldown + 100*time.Millisecond)
	r2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/refresh", nil)
	r2.Header = r.Header
	resp, _ = client.Do(r2)
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("refresh = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestServeIsReadOnly(t *testing.T) {
	ts, _ := newServer(t, "serve")
	r, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/refresh", nil)
	r.Header.Set("Origin", ts.URL)
	r.Header.Set("X-Seetok-Request", "1")
	resp, _ := client.Do(r)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("refresh in serve = %d", resp.StatusCode)
	}
}

func TestErrorsDoNotLeakInternals(t *testing.T) {
	ts, _ := newServer(t, "serve")
	_, body := get(t, ts, "/api/v1/summary?tz=Not/AZone")
	if strings.Contains(body, "/") && !strings.Contains(body, "Not/AZone") {
		t.Errorf("error body: %s", body)
	}
}

func TestRuntimeFile(t *testing.T) {
	ts, _ := newServer(t, "watch")
	p := t.TempDir() + "/instance.json"
	rt := server.Runtime{PID: 1, URL: ts.URL + "/", Version: "x", Token: testToken}
	if err := server.WriteRuntime(p, rt); err != nil {
		t.Fatal(err)
	}
	got, err := server.ReadRuntime(p)
	if err != nil || got.URL != rt.URL || got.Token != testToken {
		t.Fatal(got, err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("instance.json mode %v", st.Mode())
	}
	if server.Alive(context.Background(), server.Runtime{URL: rt.URL, Token: "wrong"}) {
		t.Error("alive without the right token")
	}
	if !server.Alive(context.Background(), got) {
		t.Error("running instance not detected")
	}
	if server.Alive(context.Background(), server.Runtime{URL: "http://127.0.0.1:1/"}) {
		t.Error("stale runtime file treated as alive")
	}
}

// TestCatalogErrorsAreSanitized: with the catalog gone every endpoint answers
// a generic 500 with a request id, never an internal message.
func TestCatalogErrorsAreSanitized(t *testing.T) {
	ts, e := newServer(t, "watch")
	e.Catalog.Close()
	for _, p := range []string{"/readyz", "/api/v1/summary", "/api/v1/timeseries", "/api/v1/breakdown?dimension=tool",
		"/api/v1/sessions", "/api/v1/sessions/x", "/api/v1/models", "/api/v1/sources", "/api/v1/dataset", "/api/v1/export", "/api/v1/status"} {
		resp, body := get(t, ts, p)
		if p == "/api/v1/status" {
			continue // degrades gracefully
		}
		if resp.StatusCode < 500 || strings.Contains(body, "sql") || strings.Contains(body, "/") && !strings.Contains(body, "request") {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
}

func TestParameterValidation(t *testing.T) {
	ts, e := newServer(t, "serve")
	e.Config.AllowedHosts = []string{"seetok.lan"}
	cases := map[string]int{
		"/api/v1/timeseries?group_by=session": 400, "/api/v1/timeseries?tz=Bad/Zone": 400, "/api/v1/breakdown?dimension=tool&to=x": 400,
		"/api/v1/sessions?page=0": 400, "/api/v1/sessions?sort=tokens": 200, "/api/v1/sessions?sort=duration": 200,
		"/api/v1/sessions?sort=name": 400, "/api/v1/sessions?from=x": 400, "/api/v1/dataset?tool=cursor": 200, "/api/v1/dataset?from=x": 400,
		"/api/v1/export?from=x": 400, "/api/v1/summary?project_names=full&from=2026-11-01T00:00:00Z": 200,
	}
	for p, code := range cases {
		if resp, body := get(t, ts, p); resp.StatusCode != code {
			t.Errorf("%s = %d: %s", p, resp.StatusCode, body)
		}
	}
	_, body := get(t, ts, "/api/v1/dataset?tool=cursor")
	if strings.Contains(body, `"tool":"claude-code"`) {
		t.Error("tool filter ignored in sources")
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/healthz", nil)
	req.Host = "seetok.lan:8080"
	if resp, _ := client.Do(req); resp.StatusCode != 200 {
		t.Errorf("allowed host refused: %d", resp.StatusCode)
	}
}

func TestSessionToken(t *testing.T) {
	ts, _ := newServer(t, "watch")
	do := func(path string, hdr map[string]string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, p := range []string{"/", "/app/app.js", "/healthz", "/readyz"} {
		if code, _ := do(p, nil); code != 200 {
			t.Errorf("%s without token = %d", p, code)
		}
	}
	for _, p := range []string{"/api/v1/version", "/api/v1/dataset", "/api/v1/status", "/metrics"} {
		for name, hdr := range map[string]map[string]string{
			"missing": nil, "wrong": {"X-Seetok-Token": strings.Repeat("f", 64)}, "short": {"X-Seetok-Token": testToken[:10]},
			"in query only": nil,
		} {
			path := p
			if name == "in query only" {
				path += "?token=" + testToken
			}
			if code, body := do(path, hdr); code != http.StatusUnauthorized || body != "" {
				t.Errorf("%s %s: %d %q", p, name, code, body)
			}
		}
	}
	if code, _ := do("/metrics", map[string]string{"Authorization": "Bearer " + testToken}); code != 200 {
		t.Errorf("metrics with Bearer = %d", code)
	}
	if code, _ := do("/api/v1/version", map[string]string{"Authorization": "Bearer " + testToken}); code != 401 {
		t.Errorf("Bearer only works for /metrics: %d", code)
	}
	if a, _ := server.NewToken(); len(a) != 64 {
		t.Errorf("token %q", a)
	}
	a, _ := server.NewToken()
	b, _ := server.NewToken()
	if a == b {
		t.Error("tokens repeat")
	}
	src, _ := os.ReadFile("server.go")
	if !strings.Contains(string(src), "subtle.ConstantTimeCompare") {
		t.Error("the token must be compared in constant time")
	}
}
