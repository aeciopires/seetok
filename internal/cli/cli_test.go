// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/privacy"
	"github.com/aeciopires/seetok/internal/testutil"
)

type env struct {
	home, data string
	args       []string
}

func setup(t *testing.T) env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("TZ", "UTC")
	for _, k := range []string{"SEETOK_CONFIG", "SEETOK_DATA_DIR", "SEETOK_LISTEN", "CLAUDE_CONFIG_DIR", "OPENCODE_DB", "OPENCODE_DATA_DIR"} {
		t.Setenv(k, "")
	}
	e := env{home: home, data: filepath.Join(home, "data")}
	testutil.CopyTree(t, testutil.Testdata("claude", "2.1"), filepath.Join(home, "claude"))
	testutil.CopyTree(t, testutil.Testdata("cursor"), filepath.Join(home, "cursor"))
	e.args = []string{"--data-dir", e.data, "--offline", "--log-format", "text", "--quiet", "--timezone", "UTC"}
	return e
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader("yes\n"))
	root.SetArgs(args)
	err := root.ExecuteContext(t.Context())
	return out.String(), err
}

func (e env) src() []string {
	return []string{"--no-default-paths", "--claude-path", filepath.Join(e.home, "claude"), "--cursor-path", filepath.Join(e.home, "cursor")}
}

func TestVersion(t *testing.T) {
	for _, a := range []string{"-v", "--version"} {
		out, err := run(t, a)
		if err != nil || !strings.HasPrefix(out, "seetok ") || strings.Count(out, "\n") != 1 {
			t.Errorf("%s: %q %v", a, out, err)
		}
	}
	out, err := run(t, "version", "--json")
	var v map[string]string
	if err != nil || json.Unmarshal([]byte(out), &v) != nil || v["license"] != "GPL-3.0-only" || v["source_url"] == "" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestCollectExportCatalog(t *testing.T) {
	e := setup(t)
	out, err := run(t, append(append([]string{"collect", "--summary"}, e.args...), e.src()...)...)
	if err != nil || !strings.Contains(out, "claude-code") || !strings.Contains(out, "Total") {
		t.Fatalf("collect: %v\n%s", err, out)
	}
	out, err = run(t, append(append([]string{"collect", "--summary", "--json", "--period", "month"}, e.args...), e.src()...)...)
	var js map[string]any
	if err != nil || json.Unmarshal([]byte(out), &js) != nil || js["period"] != "month" {
		t.Fatalf("collect json: %v %.200s", err, out)
	}
	html := filepath.Join(e.home, "out.html")
	if _, err := run(t, append([]string{"export", "--out", html}, e.args...)...); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(html)
	st, _ := os.Stat(html)
	if st.Mode().Perm() != 0o644 || privacy.LooksLikeAbsPath(string(data), e.home) || !strings.Contains(string(data), "seetok-data") {
		t.Fatal("export: mode, paths or payload")
	}
	jsonOut := filepath.Join(e.home, "out.json")
	if _, err := run(t, append([]string{"export", "--format", "json", "--out", jsonOut, "--from", "2026-11-01", "--to", "2026-11-30"}, e.args...)...); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, append([]string{"export", "--format", "pdf"}, e.args...)...); err == nil {
		t.Error("pdf accepted")
	}
	if out, err := run(t, append([]string{"catalog", "verify"}, e.args...)...); err != nil || !strings.Contains(out, "integrity: ok") {
		t.Fatalf("verify %v %s", err, out)
	}
	bk := filepath.Join(e.home, "bk.db")
	if _, err := run(t, append([]string{"catalog", "backup", "--out", bk}, e.args...)...); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, append([]string{"catalog", "restore", "--from", bk}, e.args...)...); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, append([]string{"catalog", "reprice"}, e.args...)...); err != nil || !strings.Contains(out, "repriced") {
		t.Fatal(err, out)
	}
	if out, err := run(t, append(append([]string{"catalog", "rebuild", "--yes"}, e.args...), e.src()...)...); err != nil || !strings.Contains(out, "Rebuilt") {
		t.Fatal(err, out)
	}
	out, err = run(t, append([]string{"doctor", "--json"}, e.args...)...)
	if err != nil || json.Unmarshal([]byte(out), &js) != nil {
		t.Fatalf("doctor: %v %.300s", err, out)
	}
	if out, err := run(t, append([]string{"doctor"}, e.args...)...); err != nil || !strings.Contains(out, "Price table") {
		t.Fatal(err, out)
	}
	if out, err := run(t, append([]string{"prices", "show", "--unknown"}, e.args...)...); err != nil || !strings.Contains(out, "qwen3.5:4b") {
		t.Fatal(err, out)
	}
	if out, err := run(t, append([]string{"prices", "show", "--json"}, e.args...)...); err != nil || !strings.Contains(out, "claude-opus-5-5") {
		t.Fatal(err, out)
	}
	if _, err := run(t, append([]string{"prices", "update"}, e.args...)...); err == nil {
		t.Error("prices update allowed with --offline")
	}
}

func TestServeNeedsCatalog(t *testing.T) {
	e := setup(t)
	if _, err := run(t, append([]string{"serve", "--listen", "127.0.0.1:0"}, e.args...)...); err == nil || !strings.Contains(err.Error(), "no catalog") {
		t.Fatalf("got %v", err)
	}
}

func TestHealthcheck(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer ok.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer bad.Close()
	if _, err := run(t, "healthcheck", "--url", ok.URL+"/healthz"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, "healthcheck", "--url", bad.URL+"/healthz"); err == nil {
		t.Fatal("unhealthy reported healthy")
	}
	if _, err := run(t, "healthcheck", "--url", "http://127.0.0.1:1/healthz", "--timeout", "200ms"); err == nil {
		t.Fatal("closed port reported healthy")
	}
}

func TestEnsureDataDir(t *testing.T) {
	base := t.TempDir()
	d := filepath.Join(base, "data")
	testutil.Must(t, EnsureDataDir(d))
	st, _ := os.Stat(d)
	if st.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", st.Mode())
	}
	link := filepath.Join(base, "link")
	os.Symlink(d, link)
	if err := EnsureDataDir(link); !errors.Is(err, ErrUnsafeDataDir) {
		t.Errorf("symlink: %v", err)
	}
	open := filepath.Join(base, "open")
	os.Mkdir(open, 0o777)
	os.Chmod(open, 0o777)
	if err := EnsureDataDir(open); !errors.Is(err, ErrUnsafeDataDir) {
		t.Errorf("world-writable: %v", err)
	}
}

func TestInvalidConfigFails(t *testing.T) {
	e := setup(t)
	cfg := filepath.Join(e.home, "bad.yaml")
	os.WriteFile(cfg, []byte("password: x\n"), 0o600)
	if _, err := run(t, append([]string{"doctor", "--config", cfg}, e.args...)...); err == nil || !strings.Contains(err.Error(), "credential") {
		t.Fatalf("got %v", err)
	}
}

func TestListenFallback(t *testing.T) {
	ln, err := listen("127.0.0.1:0", true)
	testutil.Must(t, err)
	defer ln.Close()
	busy := ln.Addr().String()
	if _, err := listen(busy, true); err == nil {
		t.Fatal("explicit busy port must fail")
	}
	ln2, err := listen(busy, false)
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	if ln2.Addr().String() == busy {
		t.Fatal("no fallback")
	}
	if !isLoopback("127.0.0.1:8742") || isLoopback(":8080") || !isLoopback("localhost:1") {
		t.Error("isLoopback")
	}
}

// TestCommandsFailCleanly: every command reports an invalid configuration.
func TestCommandsFailCleanly(t *testing.T) {
	e := setup(t)
	cfg := filepath.Join(e.home, "bad.yaml")
	os.WriteFile(cfg, []byte("colour: red\n"), 0o600)
	for _, c := range [][]string{{"collect"}, {"export"}, {"serve"}, {"watch"}, {"prices", "show"}, {"prices", "update"},
		{"catalog", "backup", "--out", "x"}, {"catalog", "restore", "--from", "x"}, {"catalog", "verify"}, {"catalog", "rebuild", "--yes"}, {"catalog", "delete", "--yes"},
		{"catalog", "reprice"}, {"doctor"}, {}} {
		if _, err := run(t, append(c, "--config", cfg)...); err == nil {
			t.Errorf("%v accepted an invalid config", c)
		}
	}
	// Commands that need a catalog fail clearly without one.
	for _, c := range [][]string{{"export"}, {"catalog", "verify"}, {"catalog", "backup", "--out", filepath.Join(e.home, "b")}, {"prices", "show", "--unknown"}} {
		if _, err := run(t, append(c, e.args...)...); err == nil || !strings.Contains(err.Error(), "no catalog") {
			t.Errorf("%v without catalog: %v", c, err)
		}
	}
	for _, c := range [][]string{{"catalog", "backup"}, {"catalog", "restore"}} {
		if _, err := run(t, append(c, e.args...)...); err == nil {
			t.Errorf("%v without required flag", c)
		}
	}
	if _, err := run(t, append([]string{"catalog", "restore", "--from", filepath.Join(e.home, "missing.db")}, e.args...)...); err == nil {
		t.Error("restore from a missing file")
	}
	if _, err := run(t, append([]string{"export", "--from", "yesterday"}, e.args...)...); err == nil {
		t.Error("bad --from accepted")
	}
	if _, err := run(t, append([]string{"collect", "--summary", "--period", "hour"}, e.args...)...); err == nil {
		t.Error("--period hour accepted")
	}
}

func TestRebuildAborts(t *testing.T) {
	e := setup(t)
	root := NewRoot()
	var out strings.Builder
	root.SetOut(&out)
	root.SetIn(strings.NewReader("no\n"))
	root.SetArgs(append([]string{"catalog", "rebuild"}, e.args...))
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Fatal(err)
	}
}

func TestConfigFileAndUserPrices(t *testing.T) {
	e := setup(t)
	cfgDir := filepath.Join(e.home, "cfg")
	os.MkdirAll(cfgDir, 0o700)
	cfg := filepath.Join(cfgDir, "seetok.yaml")
	os.WriteFile(cfg, []byte("currency:\n  display: BRL\n  rates:\n    BRL: {per_usd: \"5.00\", as_of: \"2026-12-01\"}\n"), 0o600)
	os.WriteFile(filepath.Join(cfgDir, "prices.yaml"), []byte("entries:\n  - {provider: unknown, model: \"qwen3.5:4b\", input: \"0.1\", output: \"0.1\"}\n"), 0o600)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1") // ignored: no tracing in 1.0.0
	args := append([]string{"collect", "--summary", "--config", cfg}, e.args...)
	transport = &fakeNet{}
	defer func() { transport = nil }()
	args = slicesDelete(args, "--offline")
	out, err := run(t, append(args, e.src()...)...)
	if err != nil || !strings.Contains(out, "BRL") || strings.Contains(out, "unpriced") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func slicesDelete(xs []string, v string) []string {
	var out []string
	for _, x := range xs {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func TestBadTokenFile(t *testing.T) {
	e := setup(t)
	if _, err := run(t, append(append([]string{"collect"}, e.args...), e.src()...)...); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(e.home, "tok")
	os.WriteFile(f, []byte("short"), 0o600)
	if _, err := run(t, append([]string{"serve", "--listen", "127.0.0.1:0", "--token-file", f}, e.args...)...); err == nil || !strings.Contains(err.Error(), "at least 32") {
		t.Errorf("short token: %v", err)
	}
	if _, err := run(t, append([]string{"serve", "--listen", "127.0.0.1:0", "--token-file", filepath.Join(e.home, "none")}, e.args...)...); err == nil {
		t.Error("missing token file accepted")
	}
}

func TestExportPrivateAndAnonymized(t *testing.T) {
	e := setup(t)
	if _, err := run(t, append(append([]string{"collect"}, e.args...), e.src()...)...); err != nil {
		t.Fatal(err)
	}
	mode := func(p string) os.FileMode {
		st, err := os.Stat(p)
		testutil.Must(t, err)
		return st.Mode().Perm()
	}
	// --private: 0600, also for a file that already existed with 0644.
	priv := filepath.Join(e.home, "private.json")
	testutil.Must(t, os.WriteFile(priv, []byte("old"), 0o644))
	out, err := run(t, append([]string{"export", "--format", "json", "--private", "--anonymize", "--out", priv}, e.args...)...)
	if err != nil || mode(priv) != 0o600 || !strings.Contains(out, "mode 0600") || !strings.Contains(out, "anonymized") {
		t.Fatalf("private export: %v %o %s", err, mode(priv), out)
	}
	data, _ := os.ReadFile(priv)
	var p struct {
		Meta struct {
			Anonymized bool `json:"anonymized"`
		} `json:"meta"`
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
	}
	if json.Unmarshal(data, &p) != nil || !p.Meta.Anonymized || len(p.Sessions) == 0 || !strings.HasPrefix(p.Sessions[0].ID, "session-") {
		t.Fatalf("anonymized payload: %.300s", data)
	}
	// Without --private a new file is 0644 (meant to be shared).
	shared := filepath.Join(e.home, "shared.html")
	if _, err := run(t, append([]string{"export", "--out", shared}, e.args...)...); err != nil || mode(shared) != 0o644 {
		t.Fatalf("shared export: %v %o", err, mode(shared))
	}
}

func TestCatalogDelete(t *testing.T) {
	e := setup(t)
	if _, err := run(t, append(append([]string{"collect"}, e.args...), e.src()...)...); err != nil {
		t.Fatal(err)
	}
	cat := filepath.Join(e.data, "catalog.db")
	leftover := filepath.Join(e.data, "snapshots", "run-1", "state.vscdb")
	testutil.Must(t, os.MkdirAll(filepath.Dir(leftover), 0o700))
	testutil.Must(t, os.WriteFile(leftover, []byte("copy"), 0o600))

	// Answering anything but yes keeps everything.
	root := NewRoot()
	var buf strings.Builder
	root.SetOut(&buf)
	root.SetIn(strings.NewReader("no\n"))
	root.SetArgs(append([]string{"catalog", "delete"}, e.args...))
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Fatal(err)
	}
	if _, err := os.Stat(cat); err != nil || !strings.Contains(buf.String(), "Type yes") || !strings.Contains(buf.String(), "events from") {
		t.Fatalf("catalog gone after abort or prompt missing: %v\n%s", err, buf.String())
	}

	// Refused while another process has the catalog open.
	open, err := catalog.Open(t.Context(), cat, catalog.ReadOnly)
	testutil.Must(t, err)
	if _, err := run(t, append([]string{"catalog", "delete", "--yes"}, e.args...)...); !errors.Is(err, catalog.ErrMaintenance) {
		t.Fatalf("delete while open: %v", err)
	}
	open.Close()

	// yes deletes the catalog, its WAL files and the leftover snapshots only.
	out, err := run(t, append([]string{"catalog", "delete"}, e.args...)...)
	if err != nil || !strings.Contains(out, "History deleted") {
		t.Fatalf("%v %s", err, out)
	}
	for _, p := range []string{cat, cat + "-wal", cat + "-shm", filepath.Join(e.data, "snapshots")} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still exists", p)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, "claude")); err != nil {
		t.Error("source files touched")
	}
	// Nothing left to delete is not an error.
	if out, err := run(t, append([]string{"catalog", "delete", "--yes"}, e.args...)...); err != nil || !strings.Contains(out, "Nothing to delete") {
		t.Fatal(err, out)
	}
}
