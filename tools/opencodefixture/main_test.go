// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

package main

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/testutil"
)

func TestMockUsage(t *testing.T) {
	srv := httptest.NewServer(mockHandler(log.New(io.Discard, "", 0)))
	t.Cleanup(srv.Close)
	for path, want := range map[string][]string{
		"/v1/responses":         {`"response.completed"`, `"output_tokens":200`, `"reasoning_tokens":50`, `"cached_tokens":300`},
		"/v1/chat/completions":  {`"completion_tokens":200`, `"reasoning_tokens":50`, "data: [DONE]"},
		"/v1/messages?beta=true": {"event: message_stop", `"cache_creation_input_tokens":40`, `"output_tokens":200`},
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+path, strings.NewReader(`{"model":"m","stream":true}`))
		res, err := http.DefaultClient.Do(req)
		testutil.Must(t, err)
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.Header.Get("Content-Type") != "text/event-stream" {
			t.Errorf("%s: content type %q", path, res.Header.Get("Content-Type"))
		}
		for _, w := range want {
			if !bytes.Contains(body, []byte(w)) {
				t.Errorf("%s: missing %s in\n%s", path, w, body)
			}
		}
	}
	res, err := http.Get(srv.URL + "/v1/models")
	testutil.Must(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("models listing: %d", res.StatusCode)
	}
}

func fixtureDB(t *testing.T) string {
	t.Helper()
	db := filepath.Join(t.TempDir(), "opencode.db")
	testutil.Must(t, testutil.BuildSQLite(testutil.Testdata("opencode", "sqlite-2.4.5", "opencode.sql"), db))
	return db
}

// TestReportOnRealFixture reads the committed 2.4.5 fixture, which was made
// with this mock.
func TestReportOnRealFixture(t *testing.T) {
	var b strings.Builder
	testutil.Must(t, report(&b, fixtureDB(t)))
	out := b.String()
	for _, w := range []string{
		"openai       gpt-5.4", "output EXCLUDES reasoning; input excludes cache reads",
		"anthropic    claude-sonnet-4-5", "no reasoning reported; input as sent",
		`no tokens (finish "error")`,
	} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
	if strings.Contains(out, "SEETOK_CANARY") {
		t.Error("report printed content")
	}
	empty := filepath.Join(t.TempDir(), "e.db")
	testutil.Must(t, testutil.BuildSQLite(writeSQL(t, "CREATE TABLE session_message (type TEXT, time_created INTEGER, data TEXT);"), empty))
	if err := report(io.Discard, empty); err == nil {
		t.Error("no usage rows must fail")
	}
}

func TestDumpRoundTrip(t *testing.T) {
	var b strings.Builder
	testutil.Must(t, dump(&b, fixtureDB(t), []string{"project", "session_v2", "session_message"}))
	again := filepath.Join(t.TempDir(), "again.db")
	testutil.Must(t, testutil.BuildSQLite(writeSQL(t, b.String()), again))
	var b2 strings.Builder
	testutil.Must(t, dump(&b2, again, []string{"project", "session_v2", "session_message"}))
	if b.String() != b2.String() {
		t.Error("dump is not stable across a round trip")
	}
	if n := strings.Count(b.String(), "INSERT INTO session_message"); n != 8 {
		t.Errorf("%d session_message rows", n)
	}
	if err := dump(io.Discard, again, []string{"nope"}); err == nil {
		t.Error("unknown table accepted")
	}
	for v, want := range map[any]string{nil: "NULL", int64(3): "3", 0.5: "0.5", true: "1", "it's": "'it''s'", string([]byte{1}): "'\x01'"} {
		if got := literal(v); got != want {
			t.Errorf("literal(%v) = %s, want %s", v, got, want)
		}
	}
	if literal([]byte{0xab}) != "X'AB'" {
		t.Error("blob literal")
	}
}

func writeSQL(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.sql")
	testutil.Must(t, os.WriteFile(p, []byte(body), 0o644))
	return p
}
