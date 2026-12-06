// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package pipeline_test

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/aggregate"
	"github.com/aeciopires/seetok/internal/catalog"
	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/collectors/cursor"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/sourcefs"
	"github.com/aeciopires/seetok/internal/sqlitesrc"
	"github.com/aeciopires/seetok/internal/testutil"
)

type expRow struct {
	Tool     string `json:"tool"`
	Model    string `json:"model"`
	Day      string `json:"day"`
	Events   int64  `json:"events"`
	In       int64  `json:"in"`
	Out      int64  `json:"out"`
	CR       int64  `json:"cr"`
	CW5      int64  `json:"cw5"`
	CW1h     int64  `json:"cw1h"`
	RS       int64  `json:"rs"`
	Cost     int64  `json:"cost_pico"`
	Unpriced int64  `json:"unpriced"`
}

func loadExpected(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	testutil.Must(t, err)
	testutil.Must(t, json.Unmarshal(data, v))
}

func dayRows(t *testing.T, e *testutil.Env, tool string) map[string]aggregate.Point {
	t.Helper()
	rows, err := e.Catalog.Rollups(context.Background(), catalog.Filter{Tools: []string{tool}}, true)
	testutil.Must(t, err)
	out := map[string]aggregate.Point{}
	for _, p := range aggregate.Series(rows, aggregate.Day, time.UTC, time.Monday, "model") {
		out[p.Group+"|"+testutil.Day(p.Start)] = p
	}
	return out
}

func checkRow(t *testing.T, got aggregate.Point, want expRow) {
	t.Helper()
	tk := got.Tokens
	if got.Events != want.Events || tk.Input != want.In || tk.Output != want.Out || tk.CacheRead != want.CR ||
		tk.CacheWrite5m != want.CW5 || tk.CacheWrite1h != want.CW1h || tk.Reasoning != want.RS || got.CostPico != want.Cost || got.Unknown != want.Unpriced {
		t.Errorf("%s %s:\n got events=%d tokens=%+v cost=%d unpriced=%d\nwant %+v", want.Model, want.Day, got.Events, tk, got.CostPico, got.Unknown, want)
	}
}

func TestFixtureTotals(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	res := e.Collect(t)
	if res.Status != model.SnapshotCompleted {
		t.Fatalf("status %s", res.Status)
	}
	t.Run("claude-code", func(t *testing.T) {
		var exp struct {
			Rows    []expRow         `json:"rows"`
			Skipped map[string]int64 `json:"skipped"`
		}
		loadExpected(t, testutil.Testdata("claude", "2.1", "expected.json"), &exp)
		got := dayRows(t, e, "claude-code")
		if len(got) != len(exp.Rows) {
			t.Errorf("got %d model-days, want %d: %v", len(got), len(exp.Rows), slices.Collect(func(y func(string) bool) {
				for k := range got {
					if !y(k) {
						return
					}
				}
			}))
		}
		for _, w := range exp.Rows {
			checkRow(t, got[w.Model+"|"+w.Day], w)
		}
		var skipped map[string]int64
		for _, s := range res.Sources {
			if s.Tool == "claude-code" {
				skipped = res.PerSource[s.ID].Skipped
			}
		}
		for k, v := range exp.Skipped {
			if skipped[k] != v {
				t.Errorf("skipped[%s] = %d, want %d (all: %v)", k, skipped[k], v, skipped)
			}
		}
	})
	t.Run("opencode", func(t *testing.T) {
		var exp struct {
			Rows []expRow `json:"rows"`
		}
		loadExpected(t, testutil.Testdata("opencode", "expected.json"), &exp)
		got := dayRows(t, e, "opencode")
		if len(got) != len(exp.Rows) {
			t.Errorf("got %d model-days, want %d", len(got), len(exp.Rows))
		}
		for _, w := range exp.Rows {
			checkRow(t, got[w.Model+"|"+w.Day], w)
		}
	})
	t.Run("cursor", func(t *testing.T) {
		var exp struct {
			Events      int64            `json:"events"`
			In          int64            `json:"tokens_in"`
			Out         int64            `json:"tokens_out"`
			ContextPeak int64            `json:"context_peak"`
			Project     string           `json:"project"`
			Skipped     map[string]int64 `json:"skipped"`
		}
		loadExpected(t, testutil.Testdata("cursor", "expected.json"), &exp)
		ss, err := e.Catalog.Sessions(context.Background(), catalog.Filter{Tools: []string{"cursor"}})
		testutil.Must(t, err)
		if len(ss) != 1 || ss[0].Events != exp.Events || ss[0].Tokens.Input != exp.In || ss[0].Tokens.Output != exp.Out || ss[0].ContextPeak != exp.ContextPeak {
			t.Fatalf("cursor sessions %+v, want %+v", ss, exp)
		}
		if ss[0].CostPico != 0 || ss[0].Unpriced != 0 {
			t.Errorf("cursor must be not_billable, got cost %d unpriced %d", ss[0].CostPico, ss[0].Unpriced)
		}
		projects, _ := e.Catalog.Projects(context.Background())
		if projects[ss[0].ProjectID] != exp.Project {
			t.Errorf("project %q, want %q", projects[ss[0].ProjectID], exp.Project)
		}
	})
}

func catalogTotals(t *testing.T, c *catalog.Catalog) aggregate.Summary {
	t.Helper()
	rows, err := c.Rollups(context.Background(), catalog.Filter{}, true)
	testutil.Must(t, err)
	return aggregate.Summarize(rows)
}

func TestRecollectIdempotent(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	first := catalogTotals(t, e.Catalog)
	for range 3 {
		e.Collect(t)
	}
	// Force a full re-read: forget every checkpoint.
	dbPath := e.CatalogPath
	testutil.Must(t, e.Catalog.Close())
	testutil.Must(t, removeCheckpoints(dbPath))
	e.Open(t)
	e.Collect(t)
	if got := catalogTotals(t, e.Catalog); got.Metrics != first.Metrics {
		t.Fatalf("re-collection changed totals:\n got %+v\nwant %+v", got.Metrics, first.Metrics)
	}
	rep, err := e.Catalog.Verify(context.Background())
	testutil.Must(t, err)
	if !rep.OK() {
		t.Fatalf("verify: %+v", rep)
	}
}

func removeCheckpoints(dbPath string) error {
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("DELETE FROM source_files")
	return err
}

func TestSamePathTwice(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"claude-code": {Dir: testutil.Testdata("claude", "2.1")}})
	// The same data reached through a second path (a symlink) counts once.
	link := filepath.Join(e.Home, "link")
	testutil.Must(t, os.Symlink(e.SourceDir("claude-code"), link))
	ts := e.Config.Sources["claude-code"]
	ts.Paths = append(ts.Paths, link, filepath.Join(e.SourceDir("claude-code"), "projects"))
	e.Config.Sources["claude-code"] = ts
	e.Collect(t)
	if got := catalogTotals(t, e.Catalog); got.Events != 5 {
		t.Fatalf("events = %d, want 5", got.Events)
	}
}

func TestSourcesUntouched(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	before := map[string]map[string]testutil.FileState{}
	for _, id := range []string{"claude-code", "opencode", "cursor"} {
		before[id] = testutil.TreeState(t, e.SourceDir(id))
	}
	e.Collect(t) // normal run
	e.Collect(t) // incremental run
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = e.Runner.Run(ctx, "cli") // canceled run
	for id, want := range before {
		got := testutil.TreeState(t, e.SourceDir(id))
		if len(got) != len(want) {
			t.Errorf("%s: files changed: %d -> %d", id, len(want), len(got))
		}
		for p, st := range want {
			if got[p] != st {
				t.Errorf("%s: %s modified: %+v -> %+v", id, p, st, got[p])
			}
		}
	}
	// No snapshot copy is left behind.
	entries, _ := os.ReadDir(sqlitesrc.SnapshotRoot)
	if len(entries) != 0 {
		t.Errorf("snapshot leftovers: %d", len(entries))
	}
}

func TestNeverOpenedFiles(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"claude-code": {Dir: testutil.Testdata("claude", "2.1")}})
	root := e.SourceDir("claude-code")
	// Files Claude Code keeps next to the transcripts: never opened.
	for _, p := range []string{"history.jsonl", ".credentials.json", "settings.json", "stats-cache.json",
		"paste-cache/a.txt", "file-history/x/y.json", "shell-snapshots/s.sh", "session-env/e.json",
		"projects/history.jsonl", "projects/-p/sess/tool-results/r.jsonl", "projects/-p/notes.md"} {
		full := filepath.Join(root, p)
		testutil.Must(t, os.MkdirAll(filepath.Dir(full), 0o755))
		testutil.Must(t, os.WriteFile(full, []byte(`{"type":"assistant"}`+"\n"), 0o644))
	}
	var opened []string
	restore := sourcefs.SetOpenObserver(func(p string) { opened = append(opened, p) })
	defer restore()
	e.Collect(t)
	for _, p := range opened {
		rel, _ := filepath.Rel(root, p)
		if !strings.HasSuffix(rel, ".jsonl") || strings.Contains(rel, "history.jsonl") || strings.Contains(rel, "tool-results") || !strings.HasPrefix(rel, "projects/") {
			t.Errorf("opened a file outside the allow-list: %s", rel)
		}
	}
	if len(opened) != 3 {
		t.Errorf("opened %d files, want 3 transcripts: %v", len(opened), opened)
	}
}

func TestCursorStatementsAllowList(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"cursor": {Dir: testutil.Testdata("cursor")}})
	var executed []string
	restore := sqlitesrc.SetQueryObserver(func(stmt string) { executed = append(executed, stmt) })
	defer restore()
	e.Collect(t)
	for _, s := range executed {
		if !slices.Contains(cursor.Statements, s) {
			t.Errorf("statement outside the allow-list: %q", s)
		}
		if strings.Contains(s, "ItemTable") {
			t.Errorf("ItemTable queried: %q", s)
		}
	}
	if len(executed) != len(cursor.Statements) {
		t.Errorf("executed %v", executed)
	}
}

func TestIncrementalNoChange(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	var opened int
	restore := sourcefs.SetOpenObserver(func(string) { opened++ })
	defer restore()
	res := e.Collect(t)
	if opened != 0 {
		t.Errorf("unchanged sources opened %d files", opened)
	}
	for id, st := range res.PerSource {
		if st.FilesChanged != 0 || st.EventsNew != 0 {
			t.Errorf("source %s: %+v", id, st)
		}
	}
}

func TestIncrementalAppend(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"claude-code": {Dir: testutil.Testdata("claude", "2.1")}})
	e.Collect(t)
	f := filepath.Join(e.SourceDir("claude-code"), "projects", "-home-user-project-2", "22222222-2222-4222-8222-222222222222.jsonl")
	fh, err := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
	testutil.Must(t, err)
	_, err = fh.WriteString(`{"type":"assistant","timestamp":"2026-10-16T08:30:00.000Z","sessionId":"s2","requestId":"req_E","version":"1.0.80","message":{"id":"msg_E","model":"claude-sonnet-4-5","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n")
	testutil.Must(t, err)
	testutil.Must(t, fh.Close())
	res := e.Collect(t)
	var newEv, bytes int64
	for _, st := range res.PerSource {
		newEv += st.EventsNew
		bytes += st.BytesRead
	}
	if newEv != 1 {
		t.Errorf("new events = %d, want 1", newEv)
	}
	if bytes > 400 {
		t.Errorf("read %d bytes: the reader did not resume at the checkpoint", bytes)
	}
}

func TestPartialLastLineCompleted(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"claude-code": {Dir: testutil.Testdata("claude", "2.1")}})
	e.Collect(t)
	f := filepath.Join(e.SourceDir("claude-code"), "projects", "-home-user-project-1", "11111111-1111-4111-8111-111111111111.jsonl")
	fh, err := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
	testutil.Must(t, err)
	// Complete the partial line the tool was still writing.
	_, err = fh.WriteString(`,"model":"claude-opus-5-5","usage":{"input_tokens":2,"output_tokens":2}},"requestId":"req_P","sessionId":"s1"}` + "\n")
	testutil.Must(t, err)
	testutil.Must(t, fh.Close())
	res := e.Collect(t)
	var newEv int64
	for _, st := range res.PerSource {
		newEv += st.EventsNew
	}
	if newEv != 1 {
		t.Fatalf("completed partial line: %d new events, want 1", newEv)
	}
}

func TestRebuildFromSources(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	want := catalogTotals(t, e.Catalog)
	testutil.Must(t, e.Catalog.Close())
	testutil.Must(t, os.RemoveAll(e.DataDir))
	e.Open(t)
	e.Collect(t)
	if got := catalogTotals(t, e.Catalog); got.Metrics != want.Metrics {
		t.Fatalf("rebuild totals %+v, want %+v", got.Metrics, want.Metrics)
	}
}

func TestCancelMidCollect(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := e.Runner.Run(ctx, "cli")
	if !errors.Is(err, context.Canceled) || res.Status != model.SnapshotCanceled {
		t.Fatalf("got %v %v", err, res.Status)
	}
	// Nothing half-written: a normal run afterwards gives the full totals.
	e.Collect(t)
	rep, err := e.Catalog.Verify(context.Background())
	testutil.Must(t, err)
	if !rep.OK() || rep.Events == 0 {
		t.Fatalf("verify after cancel: %+v", rep)
	}
}

func TestOllamaUnsupported(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"opencode": {Dir: testutil.Testdata("opencode"), Paths: []string{"sqlite-message"}}})
	res := e.Collect(t)
	var n int64
	for _, st := range res.PerSource {
		n += st.Skipped["unsupported_provider"]
	}
	if n != 1 {
		t.Fatalf("unsupported_provider = %d, want 1", n)
	}
	ms, _ := e.Catalog.Models(context.Background())
	for _, m := range ms {
		if m.Provider == "ollama" {
			t.Fatal("an ollama event was stored")
		}
	}
}

func TestEmptyHomeStatuses(t *testing.T) {
	e := testutil.NewEnv(t, nil)
	res := e.Collect(t)
	got := map[string]model.SourceStatus{}
	for _, s := range res.Sources {
		got[string(s.Tool)] = s.Status
	}
	for _, id := range []string{"claude-code", "opencode", "cursor"} {
		if st := got[id]; st != model.SourceNotInstalled && st != model.SourceInstalledNoData {
			t.Errorf("%s: status %q", id, st)
		}
	}
}

func TestSourceStatuses(t *testing.T) {
	e := testutil.NewEnv(t, nil)
	unknown := filepath.Join(e.Home, "unknown")
	os.MkdirAll(filepath.Join(unknown, "p"), 0o755)
	os.WriteFile(filepath.Join(unknown, "p", "s.jsonl"), []byte("{\"x\":1}\n{\"y\":2}\n"), 0o644)
	denied := filepath.Join(e.Home, "denied")
	os.MkdirAll(denied, 0o755)
	os.WriteFile(filepath.Join(denied, "s.jsonl"), []byte("{}\n"), 0o644)
	ts := e.Config.Sources["claude-code"]
	ts.Paths = []string{unknown, denied}
	e.Config.Sources["claude-code"] = ts
	e.Config.Retention = 24 * time.Hour
	testutil.Must(t, os.Chmod(denied, 0o000))
	defer os.Chmod(denied, 0o755)
	res := e.Collect(t)
	got := map[string]model.SourceStatus{}
	for _, s := range res.Sources {
		if s.Path != "" {
			got[filepath.Base(s.Path)] = s.Status
		}
	}
	if got["unknown"] != model.SourceUnsupportedFormat {
		t.Errorf("unknown format: %v", got)
	}
	if os.Getuid() != 0 && got["denied"] != model.SourcePermissionDenied {
		t.Errorf("permission denied: %v", got)
	}
}

func TestJSONLRotated(t *testing.T) {
	e := testutil.NewEnv(t, testutil.Sources{"claude-code": {Dir: testutil.Testdata("claude", "2.1")}})
	e.Collect(t)
	f := filepath.Join(e.SourceDir("claude-code"), "projects", "-home-user-project-2", "22222222-2222-4222-8222-222222222222.jsonl")
	data, _ := os.ReadFile(f)
	// Rotated: a new file whose prefix differs (a line written first, then the
	// old content). It is rewound and re-read idempotently.
	testutil.Must(t, os.Remove(f))
	first := []byte(`{"type":"assistant","timestamp":"2026-10-17T00:00:00Z","requestId":"rq","message":{"id":"mq","model":"claude-sonnet-4-5","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n")
	testutil.Must(t, os.WriteFile(f, append(first, data...), 0o644))
	res := e.Collect(t)
	var rewound, newEv, dup int64
	for _, st := range res.PerSource {
		rewound += st.FilesRewound
		newEv += st.EventsNew
		dup += st.EventsDuplicate
	}
	if rewound != 1 || newEv != 1 || dup != 1 {
		t.Fatalf("rewound %d new %d dup %d", rewound, newEv, dup)
	}
	// Truncated to a smaller file: rewound, nothing double counted.
	testutil.Must(t, os.WriteFile(f, data, 0o644))
	e.Collect(t)
	if got := catalogTotals(t, e.Catalog); got.Events != 6 {
		t.Fatalf("events %d", got.Events)
	}
}

func TestDisabledTool(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Config.Tools = []string{"claude-code"}
	res := e.Collect(t)
	for _, s := range res.Sources {
		if s.Tool == "cursor" && s.Status != model.SourceDisabled {
			t.Fatalf("cursor status %s", s.Status)
		}
	}
	if got := catalogTotals(t, e.Catalog); got.Events != 5 {
		t.Fatalf("events %d", got.Events)
	}
}
