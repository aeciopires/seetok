// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/testutil"
	"github.com/aeciopires/seetok/tools/pricefetch/sources/anthropic"
	"github.com/aeciopires/seetok/tools/pricefetch/sources/google"
	"github.com/aeciopires/seetok/tools/pricefetch/sources/openai"
)

func pages(t *testing.T, provider, url string) map[string][]byte {
	data, err := os.ReadFile(testutil.Testdata("prices", "pages", provider+".md"))
	testutil.Must(t, err)
	return map[string][]byte{url: data}
}

func find(es []pricing.Entry, m string) *pricing.Entry {
	for i := range es {
		if es[i].Model == m {
			return &es[i]
		}
	}
	return nil
}

func TestAnthropicFetcher(t *testing.T) {
	es, err := anthropic.Fetcher{}.Parse(pages(t, "anthropic", anthropic.URL), time.Now())
	testutil.Must(t, err)
	opus := find(es, "claude-opus-5-5")
	if opus == nil || opus.Input != 4_000_000 || opus.Output != 20_000_000 || *opus.CacheRead != 200_000 || *opus.CacheWrite1h != 8_000_000 {
		t.Fatalf("opus 5.5: %+v", opus)
	}
	if opus.Modifiers["speed"]["fast"] != "2" || opus.Modifiers["inference_geo"]["us"] != "1.1" || *opus.WebSearchPer1k != 10*model.PicoPerUSD {
		t.Errorf("modifiers %v", opus.Modifiers)
	}
	haiku := find(es, "claude-haiku-5-5")
	if haiku == nil || len(haiku.Tiers) != 1 || haiku.Tiers[0].AboveInputTokens != 100_000 || haiku.Tiers[0].Input != 500_000 {
		t.Fatalf("haiku tiers: %+v", haiku)
	}
	if h45 := find(es, "claude-haiku-4-5"); h45 == nil || h45.Modifiers["inference_geo"] != nil {
		t.Error("geo multiplier must not apply before 4.6")
	}
	if _, err := (anthropic.Fetcher{}).Parse(map[string][]byte{anthropic.URL: []byte("# Pricing\nnothing")}, time.Now()); err == nil {
		t.Error("changed markup accepted")
	}
}

func TestOpenAIFetcher(t *testing.T) {
	es, err := openai.Fetcher{}.Parse(pages(t, "openai", openai.URL), time.Now())
	testutil.Must(t, err)
	g := find(es, "gpt-5.4")
	if g == nil || g.Input != 2_500_000 || g.Output != 15_000_000 || len(g.Tiers) != 1 || g.Tiers[0].AboveInputTokens != 272_000 {
		t.Fatalf("gpt-5.4: %+v", g)
	}
	if m := find(es, "gpt-5.4-mini"); m == nil || m.Input != 750_000 {
		t.Fatalf("gpt-5.4-mini: %+v", m)
	}
	if b := find(es, "gpt-6.2-sol"); b == nil || b.Input != 2_000_000 {
		t.Fatal("batch prices must not override standard")
	}
	if _, err := (openai.Fetcher{}).Parse(map[string][]byte{openai.URL: []byte("")}, time.Now()); err == nil {
		t.Error("empty page accepted")
	}
}

func TestGoogleFetcher(t *testing.T) {
	es, err := google.Fetcher{}.Parse(pages(t, "google", google.URL), time.Now())
	testutil.Must(t, err)
	g := find(es, "gemini-3.1-pro-preview")
	if g == nil || g.Input != 2_000_000 || g.Output != 12_000_000 || len(g.Tiers) != 1 || g.Tiers[0].Input != 4_000_000 || *g.Tiers[0].CacheRead != 400_000 {
		t.Fatalf("gemini 3.1 pro: %+v", g)
	}
	if _, err := (google.Fetcher{}).Parse(map[string][]byte{google.URL: []byte("## Nothing\n")}, time.Now()); err == nil {
		t.Error("changed markup accepted")
	}
}

// TestRunFromSnapshots: the committed table equals a run over the committed
// page snapshots (nothing changes), and a missing model is refused.
func TestRunFromSnapshots(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(testutil.Root(), "internal", "pricing", "prices.yaml"))
	testutil.Must(t, err)
	file := filepath.Join(dir, "prices.yaml")
	testutil.Must(t, os.WriteFile(file, data, 0o644))
	testutil.Must(t, run(file, testutil.Testdata("prices", "pages"), "", false, "2026-12-07"))
	after, _ := os.ReadFile(file)
	if string(after) != string(data) {
		t.Fatal("an unchanged run rewrote the table")
	}
	testutil.Must(t, run(file, "", "", true, ""))
	// A model that disappeared from a page is refused.
	extra := strings.Replace(string(data), "entries:\n", "entries:\n  - provider: openai\n    model: gpt-gone\n    input: \"1\"\n    output: \"1\"\n", 1)
	testutil.Must(t, os.WriteFile(file, []byte(extra), 0o644))
	if err := run(file, testutil.Testdata("prices", "pages"), "", false, "2026-12-07"); err == nil || !strings.Contains(err.Error(), "disappeared") {
		t.Fatalf("got %v", err)
	}
	if nextVersion("2026-12-07.1", time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)) != "2026-12-07.2" ||
		nextVersion("2026-12-06.3", time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)) != "2026-12-07.1" {
		t.Error("nextVersion")
	}
}
