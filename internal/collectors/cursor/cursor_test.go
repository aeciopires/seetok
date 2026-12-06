// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cursor

import (
	"os"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/collectortest"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestConformance(t *testing.T) {
	collectortest.Run(t, &Collector{}, collectortest.Fixture{Dir: testutil.Testdata("cursor")})
}

func TestBubbles(t *testing.T) {
	composers := map[string]composerData{"c1": {V: new(int64(18)), ModelConfig: &modelConfig{ModelName: "gpt-5"}, ContextTokensUsed: new(int64(99))}}
	cases := map[string]struct {
		key, val string
		ok       bool
		reason   string
		tokens   int64
	}{
		"zero counts kept as activity": {"bubbleId:c1:b", `{"type":2,"createdAt":"2026-11-07T08:00:00Z","tokenCount":{"inputTokens":0,"outputTokens":0}}`, true, collectors.SkipMissingUsage, 0},
		"non-zero counts":              {"bubbleId:c1:b", `{"type":2,"createdAt":"2026-11-07T08:00:00Z","tokenCount":{"inputTokens":5,"outputTokens":6}}`, true, "", 5},
		"only one count":               {"bubbleId:c1:b", `{"type":2,"createdAt":"2026-11-07T08:00:00Z","tokenCount":{"inputTokens":5}}`, true, collectors.SkipMissingUsage, 0},
		"user bubble":                  {"bubbleId:c1:b", `{"type":1}`, false, "", 0},
		"no type":                      {"bubbleId:c1:b", `{"x":1}`, false, collectors.SkipUnknownFormat, 0},
		"missing id":                   {"bubbleId::", `{"type":2,"createdAt":"2026-11-07T08:00:00Z"}`, false, collectors.SkipMissingID, 0},
		"malformed":                    {"bubbleId:c1:b", `{"type":`, false, collectors.SkipMalformedJSON, 0},
		"no timestamp":                 {"bubbleId:zz:b", `{"type":2}`, false, collectors.SkipMissingTimestamp, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var st model.SourceStats
			ev, ok := decodeBubble(c.key, []byte(c.val), composers, nil, nil, &st)
			if ok != c.ok || (c.reason != "" && st.Skipped[c.reason] != 1) {
				t.Fatalf("ok=%v skipped=%v", ok, st.Skipped)
			}
			if ok && (ev.PriceStatus != model.PriceNotBillable || ev.Tokens.Input != c.tokens || ev.Provider != "openai" || ev.ContextPeak != 99) {
				t.Fatalf("%+v", ev)
			}
		})
	}
}

func TestStatementsAreFixed(t *testing.T) {
	for _, s := range Statements {
		if s == "" || len(s) > 200 {
			t.Fatal(s)
		}
	}
}

func TestUnknownSchemaAndUnchanged(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(dir+"/s.sql", []byte("CREATE TABLE ItemTable (key TEXT, value BLOB);"), 0o644)
	testutil.Must(t, testutil.BuildSQLite(dir+"/s.sql", dir+"/state.vscdb"))
	c := &Collector{}
	srcs, _ := c.Discover(t.Context(), collectors.SourceConfig{Env: func(string) string { return "" },
		Paths: []collectors.PathSpec{{Path: dir + "/state.vscdb", Origin: model.OriginFlag}}})
	sink := collectortest.NewSink()
	st, err := c.Collect(t.Context(), srcs[0], collectors.Checkpoints{}, sink)
	if err != nil || st.Skipped[collectors.SkipUnknownFormat] != 1 {
		t.Fatal(st, err)
	}
	home := t.TempDir()
	testutil.CopyTree(t, testutil.Testdata("cursor"), home)
	srcs, _ = c.Discover(t.Context(), collectors.SourceConfig{Env: func(string) string { return "" },
		Paths: []collectors.PathSpec{{Path: home, Origin: model.OriginFlag}}})
	sink = collectortest.NewSink()
	if _, err := c.Collect(t.Context(), srcs[0], collectors.Checkpoints{}, sink); err != nil {
		t.Fatal(err)
	}
	st, _ = c.Collect(t.Context(), srcs[0], collectors.Checkpoints(sink.CPs), collectortest.NewSink())
	if st.FilesChanged != 0 {
		t.Error("unchanged database re-read")
	}
	os.WriteFile(home+"/User/workspaceStorage/ws1/workspace.json", []byte("{bad"), 0o644)
	if m := workspaceFolders(home + "/User"); len(m) != 0 {
		t.Error("bad workspace.json used")
	}
}

func FuzzBubble(f *testing.F) {
	f.Add("bubbleId:c:b", `{"type":2,"createdAt":"2026-11-07T08:00:00Z","tokenCount":{"inputTokens":1,"outputTokens":1}}`)
	f.Fuzz(func(t *testing.T, key, val string) {
		var st model.SourceStats
		ev, ok := decodeBubble(key, []byte(val), map[string]composerData{}, nil, nil, &st)
		if ok && (ev.PriceStatus != model.PriceNotBillable || ev.Key == "") {
			t.Fatal("billable cursor event")
		}
	})
}
