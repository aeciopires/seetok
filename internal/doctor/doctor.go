// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package doctor diagnoses the environment: version, data directory, catalog
// health, every collector (paths probed and their origin, install detection,
// formats, counters, skip reasons), prices, currency and network mode.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/version"
)

// Report is the doctor output (also --json).
type Report struct {
	Version    version.Info    `json:"version"`
	DataDir    DataDir         `json:"data_dir"`
	Catalog    CatalogInfo     `json:"catalog"`
	Collectors []CollectorInfo `json:"collectors"`
	Prices     PricesInfo      `json:"prices"`
	Currency   currency.Status `json:"currency"`
	Network    NetworkInfo     `json:"network"`
	Warnings   []string        `json:"warnings"`
}

// DataDir describes seetok's own directory.
type DataDir struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Mode   string `json:"mode,omitempty"`
}

// CatalogInfo describes the catalog.
type CatalogInfo struct {
	Path        string                `json:"path"`
	Exists      bool                  `json:"exists"`
	Verify      *catalog.VerifyReport `json:"verify,omitempty"`
	Error       string                `json:"error,omitempty"`
	LastRun     any                   `json:"last_run,omitempty"`
	OldestEvent time.Time             `json:"oldest_event,omitzero"`
	NewestEvent time.Time             `json:"newest_event,omitzero"`
}

// PathInfo is one probed path.
type PathInfo struct {
	Path   string `json:"path"`
	Origin string `json:"origin"`
	Exists bool   `json:"exists"`
}

// CollectorInfo describes one brick.
type CollectorInfo struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	Enabled   bool                   `json:"enabled"`
	Installed collectors.InstallInfo `json:"installed"`
	Paths     []PathInfo             `json:"paths"`
	Sources   []SourceInfo           `json:"sources"`
}

// SourceInfo is a stored source.
type SourceInfo struct {
	ID          string           `json:"id"`
	Path        string           `json:"path"`
	Status      string           `json:"status"`
	Detail      string           `json:"detail,omitempty"`
	Format      string           `json:"format,omitempty"`
	ToolVersion string           `json:"tool_version,omitempty"`
	Events      int64            `json:"events"`
	LastSeen    time.Time        `json:"last_seen,omitzero"`
	Skipped     map[string]int64 `json:"skipped,omitempty"`
}

// PricesInfo describes the price table.
type PricesInfo struct {
	Version   string              `json:"version"`
	Layers    []pricing.LayerInfo `json:"layers"`
	Published pricing.Status      `json:"published"`
	Unknown   []string            `json:"unknown_models"`
	Error     string              `json:"error,omitempty"`
}

// NetworkInfo describes the outbound policy.
type NetworkInfo struct {
	Offline      bool     `json:"offline"`
	AllowedHosts []string `json:"allowed_hosts"`
}

// Inputs are what Run needs.
type Inputs struct {
	Config *config.Config
	Store  *pricing.Store
	FX     *currency.Service
	Home   string
	Env    func(string) string
	GOOS   string
}

// Run builds the report without touching any source file content.
func Run(ctx context.Context, in Inputs) Report {
	c := in.Config
	r := Report{Version: version.Get(), Warnings: []string{}}
	r.DataDir = DataDir{Path: c.DataDir}
	if st, err := os.Lstat(c.DataDir); err == nil {
		r.DataDir.Exists, r.DataDir.Mode = true, st.Mode().Perm().String()
		if st.Mode().Perm()&0o077 != 0 {
			r.Warnings = append(r.Warnings, "the data directory is readable by other users; run chmod 700 "+c.DataDir)
		}
	}
	r.Catalog = CatalogInfo{Path: c.Catalog}
	var cat *catalog.Catalog
	if _, err := os.Stat(c.Catalog); err == nil {
		r.Catalog.Exists = true
		cat, err = catalog.Open(ctx, c.Catalog, catalog.ReadOnly)
		if err != nil {
			r.Catalog.Error = err.Error()
		} else {
			defer cat.Close()
			if v, err := cat.Verify(ctx); err == nil {
				r.Catalog.Verify = &v
				if !v.OK() {
					r.Warnings = append(r.Warnings, "catalog verify failed; run seetok catalog verify, or seetok catalog rebuild")
				}
			} else {
				r.Catalog.Error = err.Error()
			}
			if s, err := cat.LastSnapshot(ctx); err == nil && s != nil {
				r.Catalog.LastRun = s
			}
			r.Catalog.OldestEvent, r.Catalog.NewestEvent, _ = cat.Range(ctx)
		}
	}
	stored := map[string][]catalog.SourceRow{}
	var unknown []string
	if cat != nil {
		if rows, err := cat.Sources(ctx); err == nil {
			for _, s := range rows {
				stored[string(s.Tool)] = append(stored[string(s.Tool)], s)
			}
		}
		if ms, err := cat.Models(ctx); err == nil {
			for _, m := range ms {
				if m.Unknown > 0 {
					unknown = append(unknown, m.Provider+"/"+m.Model)
				}
			}
		}
	}
	for _, b := range registry.All() {
		d := b.Descriptor()
		ts := c.Sources[d.ID]
		scfg := collectors.SourceConfig{DefaultPaths: ts.DefaultPaths, Home: in.Home, Env: in.Env, GOOS: in.GOOS}
		for _, p := range ts.Paths {
			scfg.Paths = append(scfg.Paths, collectors.PathSpec{Path: p, Origin: model.SourceOrigin(ts.PathsOrigin)})
		}
		ci := CollectorInfo{ID: d.ID, Name: d.DisplayName, Enabled: slices.Contains(c.Tools, d.ID), Installed: b.Installed(ctx, scfg)}
		for _, p := range collectors.CandidatePaths(d, scfg) {
			_, err := os.Stat(p.Path)
			ci.Paths = append(ci.Paths, PathInfo{Path: observability.RedactHome(p.Path), Origin: string(p.Origin), Exists: !errors.Is(err, fs.ErrNotExist)})
		}
		for _, s := range stored[d.ID] {
			path := observability.RedactHome(s.Path)
			if path == "" {
				path = "(no data location found)"
			}
			ci.Sources = append(ci.Sources, SourceInfo{ID: s.ID, Path: path, Status: string(s.Status), Detail: s.Detail,
				Format: s.FormatVersion, ToolVersion: s.ToolVersion, Events: s.Events, LastSeen: s.LastSeenAt, Skipped: s.TotalStats.Skipped})
		}
		r.Collectors = append(r.Collectors, ci)
	}
	r.Prices = PricesInfo{Unknown: unknown}
	if in.Store == nil {
		in.Store = &pricing.Store{}
	}
	if t, err := in.Store.Load(); err == nil {
		r.Prices.Version, r.Prices.Layers = t.Version, t.Layers
	} else {
		r.Prices.Error = err.Error()
	}
	r.Prices.Published = in.Store.Status()
	if e := r.Prices.Published.LastError; e != "" {
		r.Warnings = append(r.Warnings, fmt.Sprintf("price table could not be updated (using version %s): %s", r.Prices.Published.Version, e))
	}
	if len(unknown) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d model(s) without a price; see seetok prices show --unknown", len(unknown)))
	}
	if in.FX != nil {
		r.Currency = in.FX.Rate()
	}
	if r.Currency.Missing {
		r.Warnings = append(r.Warnings, "no exchange rate for "+c.Currency+"; amounts are shown in USD")
	}
	r.Network = NetworkInfo{Offline: c.Offline, AllowedHosts: netclient.AllowedHosts()}
	return r
}

// WriteText prints the report for humans.
func WriteText(w io.Writer, r Report) {
	p := func(f string, a ...any) { fmt.Fprintf(w, f+"\n", a...) }
	p("seetok %s (%s, %s/%s, %s)", r.Version.Version, r.Version.Commit, r.Version.OS, r.Version.Arch, r.Version.GoVersion)
	p("")
	p("Data directory: %s", r.DataDir.Path)
	p("Catalog: %s (exists: %v)", r.Catalog.Path, r.Catalog.Exists)
	if v := r.Catalog.Verify; v != nil {
		p("  integrity: %s, schema: %d, events: %d, rollup mismatches: %d", v.Integrity, v.SchemaVersion, v.Events, v.RollupMismatch)
	}
	if r.Catalog.Error != "" {
		p("  error: %s", r.Catalog.Error)
	}
	if !r.Catalog.OldestEvent.IsZero() {
		p("  events from %s to %s", r.Catalog.OldestEvent.Format(time.RFC3339), r.Catalog.NewestEvent.Format(time.RFC3339))
	}
	p("")
	for _, c := range r.Collectors {
		inst := "not installed"
		if c.Installed.Installed {
			inst = "installed (" + c.Installed.Evidence + ")"
		}
		p("%s [%s] enabled: %v, %s", c.Name, c.ID, c.Enabled, inst)
		for _, pi := range c.Paths {
			mark := "missing"
			if pi.Exists {
				mark = "found"
			}
			p("  path %-60s %-8s (%s)", pi.Path, mark, pi.Origin)
		}
		for _, s := range c.Sources {
			p("  source %s: %s%s, format %s, tool version %s, %d events, last collection %s", s.Path, s.Status, suffix(s.Detail),
				dash(s.Format), dash(s.ToolVersion), s.Events, when(s.LastSeen))
			for _, k := range sortedKeys(s.Skipped) {
				p("    skipped %-32s %d", k, s.Skipped[k])
			}
		}
	}
	p("")
	p("Price table: %s", r.Prices.Version)
	for _, l := range r.Prices.Layers {
		p("  layer %-8s %d entries  %s", l.Name, l.Entries, l.Source)
	}
	pub := r.Prices.Published
	p("  published table %s (%s), last download %s, last attempt %s%s", pub.Version, pub.Source, when(pub.DownloadedAt), when(pub.LastAttempt), suffix(pub.LastError))
	for _, u := range r.Prices.Unknown {
		p("  unknown price: %s", u)
	}
	p("")
	if r.Currency.Rate != nil {
		p("Currency: 1 USD = %s %s (%s, as of %s)", r.Currency.Rate.PerUSD, r.Currency.Rate.Code, r.Currency.Rate.Source, when(r.Currency.Rate.AsOf))
	} else {
		p("Currency: no rate available (amounts shown in USD)")
	}
	p("Network: offline=%v, allowed hosts: %s", r.Network.Offline, strings.Join(r.Network.AllowedHosts, ", "))
	if len(r.Warnings) > 0 {
		p("")
		for _, wn := range r.Warnings {
			p("WARNING: %s", wn)
		}
	}
}

func suffix(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func when(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
