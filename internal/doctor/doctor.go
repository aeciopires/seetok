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
	"maps"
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

// Status tags printed at the start of every check line of the text report.
const (
	TagOK      = "[OK]"
	TagWarn    = "[WARN]"
	TagError   = "[ERROR]"
	TagMissing = "[MISSING]"
	TagInfo    = "[INFO]"
)

// textReport writes tagged lines and counts the tags for the summary.
type textReport struct {
	w      io.Writer
	counts map[string]int
}

// check prints "<tag> <indent><message>" with the tags aligned in one column.
func (t *textReport) check(tag string, depth int, f string, a ...any) {
	t.counts[tag]++
	fmt.Fprintf(t.w, "%-9s %s%s\n", tag, strings.Repeat("  ", depth), fmt.Sprintf(f, a...))
}

func (t *textReport) line(f string, a ...any) { fmt.Fprintf(t.w, f+"\n", a...) }

// WriteText prints the report for humans: one line per check, starting with
// [OK], [WARN], [ERROR], [MISSING] or [INFO], and a summary at the end.
func WriteText(w io.Writer, r Report) {
	t := &textReport{w: w, counts: map[string]int{}}
	t.line("seetok %s (%s, %s/%s, %s)", r.Version.Version, r.Version.Commit, r.Version.OS, r.Version.Arch, r.Version.GoVersion)

	t.line("")
	t.line("Data directory")
	switch d := r.DataDir; {
	case !d.Exists:
		t.check(TagMissing, 0, "%s (created on the first run)", d.Path)
	case len(d.Mode) == 10 && d.Mode[4:] != "------":
		t.check(TagWarn, 0, "%s (mode %s, readable by other users)", d.Path, d.Mode)
	default:
		t.check(TagOK, 0, "%s (mode %s)", d.Path, d.Mode)
	}

	t.line("")
	t.line("Catalog")
	c := r.Catalog
	switch {
	case !c.Exists:
		t.check(TagMissing, 0, "%s (not created yet: run seetok to collect)", c.Path)
	case c.Error != "":
		t.check(TagError, 0, "%s: %s", c.Path, c.Error)
	case c.Verify != nil && !c.Verify.OK():
		t.check(TagError, 0, "%s: verify failed", c.Path)
	default:
		t.check(TagOK, 0, "%s", c.Path)
	}
	if v := c.Verify; v != nil {
		t.check(TagInfo, 1, "integrity: %s, schema: %d, events: %d, rollup mismatches: %d", v.Integrity, v.SchemaVersion, v.Events, v.RollupMismatch)
	}
	if !c.OldestEvent.IsZero() {
		t.check(TagInfo, 1, "events from %s to %s", c.OldestEvent.Format(time.RFC3339), c.NewestEvent.Format(time.RFC3339))
	}

	t.line("")
	t.line("Collectors")
	for _, c := range r.Collectors {
		anyFound := slices.ContainsFunc(c.Paths, func(p PathInfo) bool { return p.Exists })
		switch {
		case !c.Enabled:
			t.check(TagInfo, 0, "%s [%s]: disabled", c.Name, c.ID)
		case c.Installed.Installed:
			t.check(TagOK, 0, "%s [%s]: installed (%s)", c.Name, c.ID, c.Installed.Evidence)
		case anyFound:
			t.check(TagOK, 0, "%s [%s]: data found (the tool itself was not detected on this machine)", c.Name, c.ID)
		default:
			t.check(TagMissing, 0, "%s [%s]: not installed (no data location found)", c.Name, c.ID)
		}
		for _, pi := range c.Paths {
			switch {
			case pi.Exists:
				t.check(TagOK, 1, "path %s (%s)", pi.Path, pi.Origin)
			case anyFound || !c.Enabled:
				t.check(TagInfo, 1, "path %s (%s): not found, another location is used", pi.Path, pi.Origin)
			default:
				t.check(TagMissing, 1, "path %s (%s)", pi.Path, pi.Origin)
			}
		}
		for _, s := range c.Sources {
			t.check(sourceTag(model.SourceStatus(s.Status)), 1, "source %s: %s%s, format %s, tool version %s, %d events, last collection %s", s.Path, s.Status, suffix(s.Detail),
				dash(s.Format), dash(s.ToolVersion), s.Events, when(s.LastSeen))
			for _, k := range sortedKeys(s.Skipped) {
				t.check(TagInfo, 2, "skipped %-32s %d", k, s.Skipped[k])
			}
		}
	}

	t.line("")
	t.line("Price table")
	if r.Prices.Error != "" {
		t.check(TagError, 0, "price table: %s", r.Prices.Error)
	} else {
		t.check(TagOK, 0, "version %s", r.Prices.Version)
	}
	for _, l := range r.Prices.Layers {
		t.check(TagInfo, 1, "layer %-8s %d entries  %s", l.Name, l.Entries, l.Source)
	}
	pub := r.Prices.Published
	pubTag := TagOK
	if pub.LastError != "" {
		pubTag = TagWarn
	} else if pub.DownloadedAt.IsZero() {
		pubTag = TagInfo
	}
	t.check(pubTag, 0, "published table %s (%s), last download %s, last attempt %s%s", dash(pub.Version), dash(pub.Source), when(pub.DownloadedAt), when(pub.LastAttempt), suffix(pub.LastError))
	for _, u := range r.Prices.Unknown {
		t.check(TagWarn, 0, "unknown price: %s", u)
	}

	t.line("")
	t.line("Currency")
	switch cur := r.Currency; {
	case cur.Rate != nil:
		t.check(TagOK, 0, "1 USD = %s %s (%s, as of %s)", cur.Rate.PerUSD, cur.Rate.Code, cur.Rate.Source, when(cur.Rate.AsOf))
	case cur.Missing:
		t.check(TagWarn, 0, "no rate available (amounts shown in USD)")
	default:
		t.check(TagOK, 0, "amounts shown in USD")
	}

	t.line("")
	t.line("Network")
	if r.Network.Offline {
		t.check(TagInfo, 0, "offline: no outbound requests")
	} else {
		t.check(TagOK, 0, "online, allowed hosts: %s", strings.Join(r.Network.AllowedHosts, ", "))
	}

	summary := fmt.Sprintf("Summary: %d ok, %d warning(s), %d error(s), %d missing",
		t.counts[TagOK], t.counts[TagWarn], t.counts[TagError], t.counts[TagMissing])
	if len(r.Warnings) > 0 {
		t.line("")
		t.line("What to do")
		for _, wn := range r.Warnings {
			t.line("%-9s %s", TagWarn, wn)
		}
	}
	t.line("")
	t.line("%s", summary)
}

// sourceTag maps a source status to its text-report tag.
func sourceTag(s model.SourceStatus) string {
	switch s {
	case model.SourceOK:
		return TagOK
	case model.SourceInstalledNoData, model.SourceDisabled:
		return TagInfo
	case model.SourceNotInstalled:
		return TagMissing
	case model.SourceUnsupportedFormat, model.SourcePermissionDenied, model.SourceError:
		return TagError
	default:
		return TagWarn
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
	return slices.Sorted(maps.Keys(m))
}
