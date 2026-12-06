// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestScrapeGaugesAndMaintain(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	m := observability.NewMetrics()
	observability.DeclareSeetok(m)
	fn := &fakeNet{}
	a := &app{cfg: e.Config, log: e.Log, metrics: m, cat: e.Catalog,
		net:   netclient.New(netclient.Options{Transport: fn}),
		store: &pricing.Store{CachePath: filepath.Join(e.DataDir, "prices.cache.yaml"), Interval: 720 * 3600e9, Log: e.Log},
	}
	a.store.Client = a.net
	a.fx = &currency.Service{Display: "BRL", CachePath: filepath.Join(e.DataDir, "fx.json"), Interval: 6 * 3600e9, Client: a.net}
	a.table.Store(e.Table)
	a.registerScrape()
	var buf bytes.Buffer
	m.WriteText(&buf)
	out := buf.String()
	if !strings.Contains(out, `seetok_usage_tokens_total{tool="claude-code",provider="anthropic",model="claude-opus-5-5",type="output"} 250`) ||
		!strings.Contains(out, "seetok_price_unknown_models 2") { // Claude fixture model + OpenCode 2.4.5 compat-r1
		t.Fatalf("scrape gauges:\n%s", out)
	}
	// Maintenance with due prices and FX: fetches, reloads and reprices.
	a.maintain(t.Context())
	if len(fn.hosts) != 2 {
		t.Fatalf("hosts %v", fn.hosts)
	}
	if v := a.table.Load().Version; v != "2099-01-01.1" {
		t.Errorf("published table not applied: %s", v)
	}
	if st := a.fx.Rate(); st.Rate == nil {
		t.Error("fx not refreshed")
	}
	a.cfg.Offline = true
	a.maintain(t.Context()) // offline: nothing
	if len(fn.hosts) != 2 {
		t.Error("offline maintenance made a request")
	}
}
