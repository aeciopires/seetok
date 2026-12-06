// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build example

package integration

import (
	"bytes"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/doctor"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/server"
	"github.com/aeciopires/seetok/internal/testutil"
)

// TestAddBrickWithoutCoreChanges: the example brick, added with one import
// line, appears in --tools, config, doctor, /api/v1/tools, exports and metrics.
func TestAddBrickWithoutCoreChanges(t *testing.T) {
	if _, ok := registry.Get("example"); !ok {
		t.Fatal("example brick not registered")
	}
	if _, err := config.Load(config.Flags{Tools: &[]string{"example"}}, func(string) string { return "" }, registry.Refs()); err != nil {
		t.Fatalf("--tools example: %v", err)
	}
	if config.EnvPathsVar("example") != "SEETOK_EXAMPLE_PATHS" {
		t.Error("env var")
	}
	e := testutil.NewEnv(t, testutil.Sources{"example": {Dir: testutil.Testdata("example")}})
	m := observability.NewMetrics()
	observability.DeclareSeetok(m)
	e.Runner.Metrics = m
	e.Collect(t)
	p, err := generator.Build(t.Context(), e.Catalog, generator.Options{Timezone: e.Config.Timezone, Prices: e.Table, Mode: "export", ProjectNames: "hash"})
	testutil.Must(t, err)
	if !slices.Contains(p.Dims.Tool, "example") || p.Meta.Totals["events"].(int64) != 2 {
		t.Fatalf("export: %v %v", p.Dims.Tool, p.Meta.Totals)
	}
	var metrics bytes.Buffer
	m.WriteText(&metrics)
	if !strings.Contains(metrics.String(), `tool="example"`) {
		t.Error("metrics")
	}
	rep := doctor.Run(t.Context(), doctor.Inputs{Config: e.Config, Store: &pricing.Store{}, FX: &currency.Service{Display: "USD"}, Home: e.Home, Env: func(string) string { return "" }})
	found := false
	for _, c := range rep.Collectors {
		found = found || c.ID == "example"
	}
	if !found {
		t.Error("doctor")
	}
	srv := &server.Server{Catalog: e.Catalog, Config: e.Config, Prices: func() *pricing.Table { return e.Table }, Log: e.Log, Mode: "serve", Token: "tok"}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	resp, body := httpGet(t, ts.URL+"/api/v1/tools")
	if resp != 200 || !strings.Contains(body, `"id":"example"`) {
		t.Errorf("/api/v1/tools: %s", body)
	}
}
