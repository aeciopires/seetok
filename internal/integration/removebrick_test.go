// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build no_cursor

package integration

import (
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/testutil"
)

// TestRemoveBrick: built with -tags no_cursor, Cursor disappears everywhere,
// the other bricks keep working, and stored Cursor events stay visible as a
// tool "not available in this build".
func TestRemoveBrick(t *testing.T) {
	if _, ok := registry.Get("cursor"); ok {
		t.Fatal("cursor still registered")
	}
	if _, err := config.Load(config.Flags{Tools: &[]string{"cursor"}}, func(string) string { return "" }, registry.Refs()); err == nil {
		t.Fatal("--tools cursor accepted")
	}
	e := testutil.NewEnv(t, testutil.Sources{"claude-code": {Dir: testutil.Testdata("claude", "2.1")}})
	e.Collect(t)
	// An event left by an older build that had the brick.
	b, err := e.Catalog.Begin(t.Context(), 1)
	testutil.Must(t, err)
	_, err = b.Upsert(t.Context(), model.UsageEvent{Key: "k", Tool: "cursor", Provider: "unknown", Model: "m", SessionID: "cursor:c",
		Timestamp: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), PriceStatus: model.PriceNotBillable})
	testutil.Must(t, err)
	testutil.Must(t, b.Commit(t.Context()))
	p, err := generator.Build(t.Context(), e.Catalog, generator.Options{Timezone: time.UTC, Prices: e.Table, Mode: "export", ProjectNames: "hash"})
	testutil.Must(t, err)
	for _, tool := range p.Tools {
		if tool.ID == "cursor" && tool.Available {
			t.Fatal("cursor shown as available")
		}
	}
	if rep, _ := e.Catalog.Verify(t.Context()); !rep.OK() {
		t.Fatal(rep)
	}
}
