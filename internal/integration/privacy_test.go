// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package integration

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/doctor"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/privacy"
	"github.com/aeciopires/seetok/internal/server"
	"github.com/aeciopires/seetok/internal/testutil"
)

func noCanary(t *testing.T, what string, data []byte) {
	t.Helper()
	if i := bytes.Index(data, []byte(privacy.CanaryPrefix)); i >= 0 {
		t.Errorf("canary found in %s: %q", what, data[max(0, i-60):min(len(data), i+40)])
	}
}

// TestCanarySuite: no text field of any source may reach the catalog files,
// exports, API responses, metrics, doctor output or debug logs.
func TestCanarySuite(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	e.Collect(t)

	// Catalog files, including the WAL.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if data, err := os.ReadFile(e.CatalogPath + suffix); err == nil {
			noCanary(t, "catalog"+suffix, data)
		}
	}
	// Exports in every project-name mode.
	for _, mode := range []string{privacy.ModeHash, privacy.ModeBasename, privacy.ModeFull} {
		p, err := generator.Build(t.Context(), e.Catalog, generator.Options{ProjectNames: mode, Timezone: e.Config.Timezone,
			Currency: "USD", Prices: e.Table, Mode: "export"})
		testutil.Must(t, err)
		var html, js bytes.Buffer
		testutil.Must(t, generator.WriteHTML(&html, p))
		testutil.Must(t, generator.WriteJSON(&js, p))
		noCanary(t, "html export "+mode, html.Bytes())
		noCanary(t, "json export "+mode, js.Bytes())
	}
	// Every API endpoint and /metrics.
	m := observability.NewMetrics()
	observability.DeclareSeetok(m)
	srv := &server.Server{Catalog: e.Catalog, Config: e.Config, Prices: func() *pricing.Table { return e.Table },
		PriceStatus: func() pricing.Status { return pricing.Status{} },
		Rate:        func() currency.Status { return (&currency.Service{Display: "USD"}).Rate() },
		Metrics:     m, Log: e.Log, Mode: "serve"}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	sessions, _ := e.Catalog.Sessions(t.Context(), struct2filter())
	paths := []string{"/", "/api/v1/version", "/api/v1/tools", "/api/v1/status", "/api/v1/summary", "/api/v1/timeseries?group_by=project",
		"/api/v1/breakdown?dimension=project", "/api/v1/breakdown?dimension=model", "/api/v1/sessions?page_size=500", "/api/v1/models",
		"/api/v1/sources", "/api/v1/prices", "/api/v1/dataset", "/api/v1/export?format=json", "/api/v1/export?format=html", "/metrics"}
	for _, s := range sessions {
		paths = append(paths, "/api/v1/sessions/"+s.ID)
	}
	for _, p := range paths {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+p, nil)
		req.Header.Set("X-Seetok-Token", "tok")
		resp, err := http.DefaultClient.Do(req)
		testutil.Must(t, err)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		noCanary(t, "GET "+p, body)
	}
	// doctor --json.
	rep := doctor.Run(t.Context(), doctor.Inputs{Config: e.Config, Store: &pricing.Store{CachePath: filepath.Join(e.DataDir, "p.yaml")},
		FX: &currency.Service{Display: "USD"}, Home: e.Home, Env: func(string) string { return "" }})
	var buf bytes.Buffer
	doctor.WriteText(&buf, rep)
	noCanary(t, "doctor", buf.Bytes())
	// Debug logs.
	noCanary(t, "logs", []byte(e.LogBuf.String()))
	if !strings.Contains(e.LogBuf.String(), "collection finished") {
		t.Error("logs were not captured")
	}
	_ = netclient.AllowedHosts
}
