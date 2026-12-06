// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package claude

import (
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/collectortest"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestConformance(t *testing.T) {
	collectortest.Run(t, &Collector{Workers: 2}, collectortest.Fixture{Dir: testutil.Testdata("claude", "2.1")})
}

const okUsage = `"usage":{"input_tokens":1,"output_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":4},"cache_read_input_tokens":5}`

func TestBrokenRecords(t *testing.T) {
	cases := map[string]struct {
		line   string
		reason string
	}{
		"malformed json":    {`{"type":"assistant",`, collectors.SkipMalformedJSON},
		"invalid utf-8":     {"{\"type\":\"assistant\",\"x\":\"\xff\"}", collectors.SkipMalformedJSON},
		"wrong type":        {`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"m","model":"claude-x","usage":{"input_tokens":"many","output_tokens":1}}}`, collectors.SkipInvalidValue},
		"negative count":    {`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","requestId":"r","message":{"id":"m","model":"claude-x","usage":{"input_tokens":-1,"output_tokens":1}}}`, collectors.SkipInvalidValue},
		"absurd count":      {`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","requestId":"r","message":{"id":"m","model":"claude-x","usage":{"input_tokens":2000000000,"output_tokens":1}}}`, collectors.SkipInvalidValue},
		"missing model":     {`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"m",` + okUsage + `}}`, collectors.SkipMissingModel},
		"missing timestamp": {`{"type":"assistant","message":{"id":"m","model":"claude-x",` + okUsage + `}}`, collectors.SkipMissingTimestamp},
		"missing usage":     {`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"m","model":"claude-x"}}`, collectors.SkipMissingUsage},
		"no type":           {`{"message":{}}`, collectors.SkipUnknownFormat},
		"synthetic":         {`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"m","model":"<synthetic>",` + okUsage + `}}`, collectors.SkipSynthetic},
		"duplicate keys":    {`{"type":"assistant","type":"user"}`, collectors.SkipMalformedJSON},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var st model.SourceStats
			_, ok := decodeLine([]byte(c.line), &st)
			if ok || st.Skipped[c.reason] != 1 {
				t.Fatalf("ok=%v skipped=%v, want %s", ok, st.Skipped, c.reason)
			}
		})
	}
}

func TestDecodeFields(t *testing.T) {
	line := `{"type":"assistant","timestamp":"2026-11-01T10:00:00.5Z","sessionId":"s","cwd":"/w/p","version":"2.1.332","requestId":"r",` +
		`"isSidechain":true,"message":{"id":"m","model":"claude-opus-5-5-20261101","content":[{"type":"text","text":"SEETOK_CANARY_X"}],` +
		`"usage":{"input_tokens":1,"output_tokens":20,"cache_creation_input_tokens":7,"cache_read_input_tokens":5,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":4},"output_tokens_details":{"thinking_tokens":6},` +
		`"server_tool_use":{"web_search_requests":2,"web_fetch_requests":1},"service_tier":"standard","speed":"fast","inference_geo":"us"}}}`
	var st model.SourceStats
	ev, ok := decodeLine([]byte(line), &st)
	if !ok {
		t.Fatal(st)
	}
	want := model.TokenCounts{Input: 1, Output: 20, CacheRead: 5, CacheWrite5m: 3, CacheWrite1h: 4, Reasoning: 6, ReasoningInOutput: true, CacheWriteTTLKnown: true}
	if ev.Tokens != want || ev.Provider != "anthropic" || ev.Model != "claude-opus-5-5" || ev.ModelRaw != "claude-opus-5-5-20261101" ||
		ev.SessionID != "claude-code:s" || !ev.Sidechain || ev.ServerTools.WebSearch != 2 || ev.Speed != "fast" || ev.Geo != "us" ||
		ev.ProjectPath != "/w/p" || ev.Origin.FormatVersion != "claude-jsonl/2.1" || ev.Origin.ToolVersion != "2.1.332" {
		t.Fatalf("%+v", ev)
	}
	if ev.Key != model.EventKey(ID, "msg:m|req:r") {
		t.Error("key")
	}
}

func TestAllowed(t *testing.T) {
	ok := []string{"p/s.jsonl", "s.jsonl", "p/s/subagents/agent-1.jsonl", "s/subagents/agent-x.jsonl"}
	no := []string{"history.jsonl", "p/s/tool-results/r.jsonl", "p/notes.md", "a/b/c/d.jsonl", "p/s/subagents/other.jsonl", ".credentials.json"}
	for _, p := range ok {
		if !Allowed(p) {
			t.Errorf("%s refused", p)
		}
	}
	for _, p := range no {
		if Allowed(p) {
			t.Errorf("%s allowed", p)
		}
	}
}

func FuzzDecodeLine(f *testing.F) {
	f.Add(`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","requestId":"r","message":{"id":"m","model":"claude-x",` + okUsage + `}}`)
	f.Add(`{"type":"user"}`)
	f.Fuzz(func(t *testing.T, s string) {
		var st model.SourceStats
		ev, ok := decodeLine([]byte(s), &st)
		if ok && (ev.Key == "" || ev.Tokens.Input < 0) {
			t.Fatal("invalid event accepted")
		}
		if ok && strings.Contains(ev.Model, "SEETOK_CANARY") && !strings.Contains(s, `"model":"SEETOK_CANARY`) {
			t.Fatal("content leaked")
		}
	})
}

func BenchmarkDecodeLine(b *testing.B) {
	line := []byte(`{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","requestId":"r","message":{"id":"m","model":"claude-x","content":[{"type":"text","text":"` +
		strings.Repeat("x", 4000) + `"}],` + okUsage + `}}`)
	b.ReportAllocs()
	for b.Loop() {
		var st model.SourceStats
		decodeLine(line, &st)
	}
}

// TestLargeContentBoundedMemory: a 50 MiB content field is skipped without
// keeping it (the struct declares no content field).
func TestLargeContentBoundedMemory(t *testing.T) {
	big := `{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","requestId":"r","message":{"id":"m","model":"claude-x","content":"` +
		strings.Repeat("y", 50<<20) + `",` + okUsage + `}}`
	allocs := testing.AllocsPerRun(1, func() {
		var st model.SourceStats
		if _, ok := decodeLine([]byte(big), &st); !ok {
			t.Fatal(st)
		}
	})
	if allocs > 200 {
		t.Errorf("%v allocations", allocs)
	}
}

func TestFallbackKeys(t *testing.T) {
	var st model.SourceStats
	line := `{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","sessionId":"s","message":{"model":"claude-x",` + okUsage + `}}`
	a, ok := decodeLine([]byte(line), &st)
	b, _ := decodeLine([]byte(line), &st)
	if !ok || a.Key != b.Key || st.Skipped[collectors.CountFallbackKey] != 2 {
		t.Fatal(a.Key, st)
	}
	line = `{"type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"m","model":"claude-x","usage":{"input_tokens":1,"output_tokens":1,"iterations":[{"input_tokens":5,"output_tokens":1}]}},"requestId":"r","costUSD":0.25}`
	st = model.SourceStats{}
	ev, ok := decodeLine([]byte(line), &st)
	if !ok || st.Skipped[collectors.SkipInvalidValue] != 1 || ev.ReportedCostPicoUSD == nil || *ev.ReportedCostPicoUSD != model.PicoPerUSD/4 {
		t.Fatal(ev, st)
	}
}
