// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package doctor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/doctor"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/testutil"
)

func TestDoctorWarnings(t *testing.T) {
	e := testutil.NewEnv(t, testutil.AllSources())
	e.Collect(t)
	os.Chmod(e.DataDir, 0o755)
	cache := filepath.Join(e.DataDir, "prices.cache.yaml")
	os.WriteFile(cache+".meta.json", []byte(`{"last_error":"page moved","last_attempt":"2026-12-06T00:00:00Z"}`), 0o600)
	e.Config.Currency = "EUR"
	rep := doctor.Run(t.Context(), doctor.Inputs{Config: e.Config, Store: &pricing.Store{CachePath: cache},
		FX: &currency.Service{Display: "EUR"}, Home: e.Home, Env: func(string) string { return "" }})
	all := strings.Join(rep.Warnings, "\n")
	for _, w := range []string{"readable by other users", "price table could not be updated", "no exchange rate for EUR", "without a price"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing warning %q in %s", w, all)
		}
	}
	var buf bytes.Buffer
	doctor.WriteText(&buf, rep)
	for _, s := range []string{"Claude Code [claude-code]", "format claude-jsonl/2.1", "WARNING", "no rate available", "page moved"} {
		if !strings.Contains(buf.String(), s) {
			t.Errorf("text report lacks %q", s)
		}
	}
	// No catalog yet, broken user prices.
	e2 := testutil.NewEnv(t, nil)
	e2.Catalog.Close()
	os.Remove(e2.CatalogPath)
	user := filepath.Join(e2.Home, "prices.yaml")
	os.WriteFile(user, []byte("entries: [x"), 0o600)
	rep = doctor.Run(t.Context(), doctor.Inputs{Config: e2.Config, Store: &pricing.Store{UserPath: user}, Home: e2.Home, Env: func(string) string { return "" }})
	if rep.Catalog.Exists || rep.Prices.Error == "" {
		t.Fatalf("%+v", rep.Catalog)
	}
	buf.Reset()
	doctor.WriteText(&buf, rep)
}
