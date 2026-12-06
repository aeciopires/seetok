// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package opencode

import (
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/collectortest"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestConformance(t *testing.T) {
	collectortest.Run(t, &Collector{}, collectortest.Fixture{Dir: testutil.Testdata("opencode"),
		Paths: []string{"sqlite-message", "sqlite-session-message", "sqlite-2.4.5", "legacy"}})
}

func TestStoresOverlap(t *testing.T) {
	// msg_1 is in message (1.x), message and session_message (2.x): one event.
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("opencode"), home)
	c := &Collector{}
	cfg := collectors.SourceConfig{Env: func(string) string { return "" }}
	for _, p := range []string{"sqlite-message", "sqlite-session-message", "legacy"} {
		cfg.Paths = append(cfg.Paths, collectors.PathSpec{Path: home + "/" + p, Origin: model.OriginFlag})
	}
	srcs, _ := c.Discover(t.Context(), cfg)
	sink := collectortest.NewSink()
	var st model.SourceStats
	formats := map[string]bool{}
	for _, s := range srcs {
		x, err := c.Collect(t.Context(), s, collectors.Checkpoints{}, sink)
		testutil.Must(t, err)
		st.Add(x)
	}
	for _, ev := range sink.Events {
		formats[ev.Origin.FormatVersion] = true
	}
	if len(sink.Events) != 4 { // msg_1, msg_2, msg_3, msg_o (ollama is dropped by the pipeline)
		t.Fatalf("%d events", len(sink.Events))
	}
	for _, f := range []string{"opencode-json/legacy", "opencode-sqlite/session_message"} {
		if !formats[f] {
			t.Errorf("format %s not detected: %v", f, formats)
		}
	}
	if st.Skipped[collectors.SkipMalformedJSON] != 1 || st.Skipped[collectors.CountReasoningUnverif] == 0 {
		t.Errorf("skips %v", st.Skipped)
	}
}

func TestUnknownSchema(t *testing.T) {
	dir := t.TempDir()
	testutil.Must(t, testutil.BuildSQLite(writeSQL(t, dir, "CREATE TABLE something (x TEXT);"), dir+"/opencode.db"))
	c := &Collector{}
	srcs, _ := c.Discover(t.Context(), collectors.SourceConfig{Paths: []collectors.PathSpec{{Path: dir, Origin: model.OriginFlag}}, Env: func(string) string { return "" }})
	st, err := c.Collect(t.Context(), srcs[0], collectors.Checkpoints{}, collectortest.NewSink())
	if err != nil || st.Skipped[collectors.SkipUnknownFormat] != 1 || st.RecordsRead != 1 {
		t.Fatalf("%+v %v", st, err)
	}
}

func writeSQL(t *testing.T, dir, body string) string {
	p := dir + "/x.sql"
	testutil.Must(t, writeFile(p, body))
	return p
}

func TestDecodeShapes(t *testing.T) {
	cases := map[string]struct {
		json   string
		ok     bool
		reason string
	}{
		"legacy":     {`{"id":"a","sessionID":"s","role":"assistant","time":{"created":1762000000000},"modelID":"m","providerID":"P","tokens":{"input":1,"output":2,"cache":{"read":3,"write":4}}}`, true, ""},
		"v2":         {`{"id":"a","role":"assistant","time":{"created":1762000000000},"model":{"id":"m","providerID":"p"},"tokens":{"input":1,"output":2}}`, true, ""},
		"user":       {`{"id":"a","role":"user"}`, false, ""},
		"no role":    {`{"id":"a"}`, false, collectors.SkipUnknownFormat},
		"no tokens":  {`{"id":"a","role":"assistant","time":{"created":1},"modelID":"m"}`, false, collectors.SkipMissingUsage},
		"failed":     {`{"id":"a","role":"assistant","time":{"created":1},"modelID":"m","finish":"error"}`, false, ""},
		"no model":   {`{"id":"a","role":"assistant","time":{"created":1},"tokens":{"input":1,"output":1}}`, false, collectors.SkipMissingModel},
		"no time":    {`{"id":"a","role":"assistant","modelID":"m","tokens":{"input":1,"output":1}}`, false, collectors.SkipMissingTimestamp},
		"no id":      {`{"role":"assistant","modelID":"m","tokens":{"input":1,"output":1}}`, false, collectors.SkipMissingID},
		"negative":   {`{"id":"a","role":"assistant","time":{"created":1},"modelID":"m","tokens":{"input":-1,"output":1}}`, false, collectors.SkipInvalidValue},
		"wrong type": {`{"id":"a","role":"assistant","tokens":{"input":"x"}}`, false, collectors.SkipInvalidValue},
		"malformed":  {`{"id":`, false, collectors.SkipMalformedJSON},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var st model.SourceStats
			ev, ok := decode([]byte(c.json), rowMeta{}, "opencode-sqlite/message", &st)
			if ok != c.ok || (c.reason != "" && st.Skipped[c.reason] != 1) || (c.reason == "" && len(st.Skipped) != 0) {
				t.Fatalf("ok=%v skipped=%v", ok, st.Skipped)
			}
			if ok && (ev.Provider != "p" || ev.Model != "m" || ev.Tokens.Input != 1) {
				t.Fatalf("%+v", ev)
			}
		})
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(`{"id":"a","role":"assistant","time":{"created":1},"modelID":"m","tokens":{"input":1,"output":1}}`)
	f.Fuzz(func(t *testing.T, s string) {
		var st model.SourceStats
		_, _ = decode([]byte(s), rowMeta{}, "opencode-sqlite/message", &st)
	})
}

// collectDir runs the collector on one fixture directory.
func collectDir(t *testing.T, dir string) (*collectortest.Sink, model.SourceStats) {
	t.Helper()
	c := &Collector{}
	srcs, _ := c.Discover(t.Context(), collectors.SourceConfig{Paths: []collectors.PathSpec{{Path: dir, Origin: model.OriginFlag}}, Env: func(string) string { return "" }})
	if len(srcs) != 1 {
		t.Fatalf("%d sources", len(srcs))
	}
	sink := collectortest.NewSink()
	st, err := c.Collect(t.Context(), srcs[0], collectors.Checkpoints{}, sink)
	testutil.Must(t, err)
	return sink, st
}

// TestRealInstall245 checks the fixture generated by a real OpenCode 2.4.5
// (R2, R3): data has no id, role or path; output excludes reasoning.
func TestRealInstall245(t *testing.T) {
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("opencode", "sqlite-2.4.5"), home)
	sink, st := collectDir(t, home)
	want := map[string]struct {
		model, provider, project string
		tk                       model.TokenCounts
	}{
		"msg_24a6231e30019YszCbXVMTfvXx": {"gpt-5.4", "openai", "/home/user/project-oc245", model.TokenCounts{Input: 700, Output: 150, Reasoning: 50, CacheRead: 300}},
		"msg_24a622ea5001RM0MTni13tQn7P": {"claude-sonnet-4-5", "anthropic", "/home/user/project-oc245b", model.TokenCounts{Input: 1000, Output: 200, CacheRead: 300, CacheWrite5m: 40}},
		// project.worktree wins over the session directory (/home/user/project-oc245b/sub).
		"msg_24a610a370016zq7EEG3WHAJGW": {"compat-r1", "mockcompat", "/home/user/project-oc245b", model.TokenCounts{Input: 700, Output: 150, Reasoning: 50, CacheRead: 300}},
	}
	if len(sink.Events) != len(want) {
		t.Fatalf("%d events, want %d (skips %v)", len(sink.Events), len(want), st.Skipped)
	}
	for _, ev := range sink.Events {
		w, ok := want[ev.Origin.RowRef[len("session_message:"):]]
		if !ok {
			t.Fatalf("unexpected event %s", ev.Origin.RowRef)
		}
		if ev.Model != w.model || ev.Provider != w.provider || ev.ProjectPath != w.project || ev.Tokens != w.tk ||
			ev.Origin.FormatVersion != "opencode-sqlite/session_message" || !strings.HasPrefix(ev.SessionID, "opencode:ses_") {
			t.Errorf("%s: %+v", ev.Origin.RowRef, ev)
		}
		if ev.Tokens.BilledOutput() != 200 {
			t.Errorf("%s: billed output %d, want the upstream 200", ev.Origin.RowRef, ev.Tokens.BilledOutput())
		}
	}
	// The failed request is not usage; reasoning is verified for this format.
	for _, k := range []string{collectors.SkipMissingUsage, collectors.SkipUnknownFormat, collectors.CountReasoningUnverif} {
		if st.Skipped[k] != 0 {
			t.Errorf("skipped[%s] = %d", k, st.Skipped[k])
		}
	}
}

// TestSessionMessageFallbacks covers layouts without the id column and
// without the project table.
func TestSessionMessageFallbacks(t *testing.T) {
	dir := t.TempDir()
	testutil.Must(t, testutil.BuildSQLite(writeSQL(t, dir, `
CREATE TABLE session_v2 (id TEXT PRIMARY KEY, directory TEXT NOT NULL, title TEXT);
INSERT INTO session_v2 VALUES ('ses_a', '/home/user/p', 'SEETOK_CANARY_63');
CREATE TABLE session_message (session_id TEXT NOT NULL, type TEXT NOT NULL, data TEXT NOT NULL);
INSERT INTO session_message VALUES ('ses_a', 'assistant', '{"id":"msg_a","time":{"created":1796544279014},"model":{"id":"gpt-5.4","providerID":"openai"},"tokens":{"input":1,"output":2}}');
INSERT INTO session_message VALUES ('ses_a', 'assistant', '{"time":{"created":1796544279014},"model":{"id":"gpt-5.4","providerID":"openai"},"tokens":{"input":1,"output":2}}');
`), dir+"/opencode.db"))
	sink, st := collectDir(t, dir)
	// Without an id column the rowid is not a message id: the second row has no id.
	if len(sink.Events) != 1 || st.Skipped[collectors.SkipMissingID] != 1 {
		t.Fatalf("%d events, skips %v", len(sink.Events), st.Skipped)
	}
	for _, ev := range sink.Events {
		if ev.ProjectPath != "/home/user/p" || ev.Key != model.EventKey(ID, "msg:msg_a") {
			t.Errorf("%+v", ev)
		}
	}
}

func TestRootOr(t *testing.T) {
	for _, c := range [][3]string{{"/r", "/c", "/r"}, {"/", "/c", "/c"}, {"", "/c", "/c"}, {"/", "", "/"}, {"", "", ""}} {
		if got := rootOr(c[0], c[1]); got != c[2] {
			t.Errorf("rootOr(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
