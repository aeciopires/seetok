// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package generator builds the dashboard dataset (shared by the static export
// and the served UI) and renders the self-contained offline HTML (plan 7.10).
package generator

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/aeciopires/seetok/internal/aggregate"
	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/currency"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/privacy"
	"github.com/aeciopires/seetok/internal/version"
)

// Options select what goes into a payload.
type Options struct {
	From, To     time.Time
	Tools        []string
	ProjectNames string // hash | basename | full
	Aliases      map[string]string
	Title        string
	Timezone     *time.Location
	TimezoneName string
	WeekStart    time.Weekday
	Currency     string
	Rate         currency.Status
	Prices       *pricing.Table
	PriceStatus  pricing.Status
	Mode         string // export | serve | watch
	Offline      bool
	Now          time.Time
	// Anonymize replaces every identifier that could link the export to a
	// machine, a project or a tool's own files (session, project and source
	// ids, project names and aliases) by ordinals; see Anonymize.
	Anonymize bool
}

// Payload is the dataset rendered by the UI.
type Payload struct {
	Meta     Meta           `json:"meta"`
	Tools    []Tool         `json:"tools"`
	Dims     Dims           `json:"dims"`
	Rollups  Columnar       `json:"rollups"`
	Sessions []SessionOut   `json:"sessions"`
	Sources  []SourceOut    `json:"sources"`
	Models   []ModelOut     `json:"models"`
	Prices   PricesOut      `json:"prices"`
	Status   map[string]any `json:"status,omitempty"`
}

// Meta describes the payload.
type Meta struct {
	Version           string         `json:"version"`
	License           string         `json:"license"`
	SourceURL         string         `json:"source_url"`
	GeneratedAt       time.Time      `json:"generated_at"`
	Mode              string         `json:"mode"`
	Title             string         `json:"title"`
	Timezone          string         `json:"timezone"`
	WeekStart         string         `json:"week_start"`
	BucketSeconds     int64          `json:"bucket_seconds"`
	PriceTableVersion string         `json:"price_table_version"`
	Currency          CurrencyOut    `json:"currency"`
	From              time.Time      `json:"from,omitzero"`
	To                time.Time      `json:"to,omitzero"`
	First             time.Time      `json:"first,omitzero"`
	Last              time.Time      `json:"last,omitzero"`
	ProjectNames      string         `json:"project_names"`
	Anonymized        bool           `json:"anonymized,omitzero"`
	Offline           bool           `json:"offline"`
	Totals            map[string]any `json:"totals"`
}

// CurrencyOut is the display currency and the rate used.
type CurrencyOut struct {
	Code      string    `json:"code"`
	PerUSD    string    `json:"per_usd,omitempty"`
	AsOf      time.Time `json:"as_of,omitzero"`
	Source    string    `json:"source,omitempty"`
	Missing   bool      `json:"missing"`
	FetchedAt time.Time `json:"fetched_at,omitzero"`
	LastError string    `json:"last_error,omitempty"`
}

// Tool is a brick descriptor as seen by the UI.
type Tool struct {
	collectors.Descriptor
	Color     string `json:"color"`
	Available bool   `json:"available"` // false: data from a brick not in this build
}

// Dims holds the dictionary of each dimension (rows store indexes).
type Dims struct {
	Tool     []string     `json:"tool"`
	Provider []string     `json:"provider"`
	Model    []string     `json:"model"`
	Project  []ProjectOut `json:"project"`
}

// ProjectOut is a project as displayed (no path unless mode full).
type ProjectOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Columnar is a compact table: column names and rows of numbers.
type Columnar struct {
	Cols []string  `json:"cols"`
	Rows [][]int64 `json:"rows"`
}

// RollupCols are the columns of Payload.Rollups (t = unix seconds).
var RollupCols = []string{"t", "tool", "prov", "model", "proj", "ev", "in", "out", "cr", "cw5", "cw1h", "rs", "ws", "cost", "unk", "part"}

// SessionOut is a session in the payload.
type SessionOut = model.Session

// SourceOut is a source without its path.
type SourceOut struct {
	ID          string            `json:"id"`
	Tool        string            `json:"tool"`
	Kind        string            `json:"kind"`
	Origin      string            `json:"origin"`
	Status      string            `json:"status"`
	Format      string            `json:"format,omitempty"`
	ToolVersion string            `json:"tool_version,omitempty"`
	LastSeen    time.Time         `json:"last_seen,omitzero"`
	Detail      string            `json:"detail,omitempty"`
	Events      int64             `json:"events"`
	LastStats   model.SourceStats `json:"last_stats"`
	TotalStats  model.SourceStats `json:"total_stats"`
	PathHint    string            `json:"path_hint,omitempty"` // ~-relative, loopback server only
}

// ModelOut is a model with its price status and entry.
type ModelOut struct {
	catalog.ModelRow
	Entry *EntryOut `json:"entry,omitempty"`
}

// EntryOut is a price entry for display (USD per MTok strings).
type EntryOut struct {
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	Input        string    `json:"input"`
	Output       string    `json:"output"`
	CacheRead    string    `json:"cache_read,omitempty"`
	CacheWrite5m string    `json:"cache_write_5m,omitempty"`
	CacheWrite1h string    `json:"cache_write_1h,omitempty"`
	Tiers        int       `json:"tiers,omitzero"`
	Layer        string    `json:"layer"`
	SourceURL    string    `json:"source_url,omitempty"`
	RetrievedAt  time.Time `json:"retrieved_at,omitzero"`
}

// PricesOut describes the effective price table.
type PricesOut struct {
	Version   string              `json:"version"`
	Layers    []pricing.LayerInfo `json:"layers"`
	Published pricing.Status      `json:"published"`
	Entries   int                 `json:"entries"`
	Unknown   []catalog.ModelRow  `json:"unknown"`
}

// EntryFor converts a price entry for display.
func EntryFor(e *pricing.Entry) *EntryOut {
	if e == nil {
		return nil
	}
	f := func(p *int64) string {
		if p == nil {
			return ""
		}
		return model.FormatPerMTok(*p)
	}
	return &EntryOut{Provider: e.Provider, Model: e.Model, Input: f(&e.Input), Output: f(&e.Output), CacheRead: f(e.CacheRead),
		CacheWrite5m: f(e.CacheWrite5m), CacheWrite1h: f(e.CacheWrite1h), Tiers: len(e.Tiers), Layer: e.Layer,
		SourceURL: e.SourceURL, RetrievedAt: e.RetrievedAt}
}

// ToolsOut returns the descriptors of this build plus placeholders for tools
// found in the catalog whose brick is not compiled in.
func ToolsOut(seen []string) []Tool {
	var out []Tool
	have := map[string]bool{}
	for _, c := range registry.All() {
		d := c.Descriptor()
		have[d.ID] = true
		out = append(out, Tool{Descriptor: d, Color: registry.Color(d.ID), Available: true})
	}
	for _, id := range seen {
		if !have[id] {
			have[id] = true
			out = append(out, Tool{Descriptor: collectors.Descriptor{ID: id, DisplayName: id,
				Notice: "This tool's collector is not available in this build; its stored events are still shown."},
				Color: "#8a8f98", Available: false})
		}
	}
	return out
}

// Build assembles the payload from the catalog.
func Build(ctx context.Context, cat *catalog.Catalog, o Options) (*Payload, error) {
	if o.Now.IsZero() {
		o.Now = time.Now().UTC()
	}
	loc := cmp.Or(o.Timezone, time.UTC)
	f := catalog.Filter{From: o.From, To: o.To, Tools: o.Tools}
	var rows []catalog.Row
	var err error
	bucket := int64(3600)
	if aggregate.NeedsEventLevel(loc, o.From, o.To) || !o.From.IsZero() && o.From.Minute() != 0 || !o.To.IsZero() && o.To.Minute() != 0 {
		// Non-whole-hour zones (or ranges): 15-minute buckets from events.
		bucket = 900
		ev, err := cat.Events(ctx, f)
		if err != nil {
			return nil, err
		}
		rows = mergeRows(ev, 15*time.Minute)
	} else if rows, err = cat.Rollups(ctx, f, false); err != nil {
		return nil, err
	}
	projects, err := cat.Projects(ctx)
	if err != nil {
		return nil, err
	}
	p := &Payload{
		Meta: Meta{
			Version: version.Get().Version, License: version.License, SourceURL: version.SourceURL,
			GeneratedAt: o.Now, Mode: o.Mode, Title: cmp.Or(o.Title, "seetok"), Timezone: cmp.Or(o.TimezoneName, loc.String()),
			WeekStart: o.WeekStart.String(), BucketSeconds: bucket, From: o.From, To: o.To,
			ProjectNames: o.ProjectNames, Offline: o.Offline,
		},
		Rollups: Columnar{Cols: RollupCols, Rows: [][]int64{}},
	}
	if o.Prices != nil {
		p.Meta.PriceTableVersion = o.Prices.Version
	}
	p.Meta.Currency = CurrencyOut{Code: cmp.Or(o.Currency, "USD"), Missing: o.Rate.Missing, FetchedAt: o.Rate.FetchedAt, LastError: o.Rate.LastError}
	if r := o.Rate.Rate; r != nil {
		p.Meta.Currency.PerUSD, p.Meta.Currency.AsOf, p.Meta.Currency.Source = r.PerUSD, r.AsOf, r.Source
	}
	if lo, hi, err := cat.Range(ctx); err == nil {
		p.Meta.First, p.Meta.Last = lo, hi
	}

	idx := func(dict *[]string, m map[string]int64, v string) int64 {
		if i, ok := m[v]; ok {
			return i
		}
		i := int64(len(*dict))
		*dict = append(*dict, v)
		m[v] = i
		return i
	}
	toolIdx, provIdx, modelIdx, projIdx := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	var projIDs []string
	seenTools := map[string]bool{}
	for _, r := range rows {
		seenTools[r.Tool] = true
		t := r.Tokens
		p.Rollups.Rows = append(p.Rollups.Rows, []int64{
			r.Time.Unix(), idx(&p.Dims.Tool, toolIdx, r.Tool), idx(&p.Dims.Provider, provIdx, r.Provider),
			idx(&p.Dims.Model, modelIdx, r.Model), idx(&projIDs, projIdx, r.ProjectID),
			r.Events, t.Input, t.Output, t.CacheRead, t.CacheWrite5m, t.CacheWrite1h, t.Reasoning, r.WebSearch,
			r.CostPico, r.Unknown, r.Partial,
		})
	}
	for _, id := range projIDs {
		p.Dims.Project = append(p.Dims.Project, ProjectOut{ID: id, Name: privacy.ProjectName(id, projects[id], o.ProjectNames, o.Aliases)})
	}
	sessions, err := cat.Sessions(ctx, catalog.Filter{From: o.From, To: o.To, Tools: o.Tools})
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		seenTools[string(s.Tool)] = true
		p.Sessions = append(p.Sessions, s)
	}
	if p.Sessions == nil {
		p.Sessions = []SessionOut{}
	}
	sources, err := cat.Sources(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sources {
		if len(o.Tools) > 0 && !slices.Contains(o.Tools, string(s.Tool)) {
			continue
		}
		seenTools[string(s.Tool)] = true
		p.Sources = append(p.Sources, SourceOut{ID: s.ID, Tool: string(s.Tool), Kind: s.Kind, Origin: string(s.Origin),
			Status: string(s.Status), Format: s.FormatVersion, ToolVersion: s.ToolVersion, LastSeen: s.LastSeenAt,
			Detail: s.Detail, Events: s.Events, LastStats: s.LastStats, TotalStats: s.TotalStats})
	}
	if p.Sources == nil {
		p.Sources = []SourceOut{}
	}
	p.Tools = ToolsOut(slices.Sorted(func(yield func(string) bool) {
		for t := range seenTools {
			if !yield(t) {
				return
			}
		}
	}))
	models, err := cat.Models(ctx)
	if err != nil {
		return nil, err
	}
	p.Prices = PricesOut{Published: o.PriceStatus, Unknown: []catalog.ModelRow{}}
	if o.Prices != nil {
		p.Prices.Version, p.Prices.Layers, p.Prices.Entries = o.Prices.Version, o.Prices.Layers, len(o.Prices.AllEntries())
	}
	p.Models = []ModelOut{}
	for _, m := range models {
		if len(o.Tools) > 0 && !slices.Contains(o.Tools, m.Tool) {
			continue
		}
		mo := ModelOut{ModelRow: m}
		if o.Prices != nil && m.Billable {
			if e, ok := o.Prices.Lookup(m.Provider, m.Model, o.Now); ok {
				mo.Entry = EntryFor(e)
			}
		}
		if m.Unknown > 0 {
			p.Prices.Unknown = append(p.Prices.Unknown, m)
		}
		p.Models = append(p.Models, mo)
	}
	sum := aggregate.Summarize(rows)
	p.Meta.Totals = map[string]any{"events": sum.Events, "tokens": sum.Total, "cost_pico": sum.CostPico}
	for _, d := range []*[]string{&p.Dims.Tool, &p.Dims.Provider, &p.Dims.Model} {
		if *d == nil {
			*d = []string{}
		}
	}
	if p.Dims.Project == nil {
		p.Dims.Project = []ProjectOut{}
	}
	if o.Anonymize {
		Anonymize(p)
	}
	return p, nil
}

// ProjectNamesAnonymized is Meta.ProjectNames of an anonymized payload.
const ProjectNamesAnonymized = "anonymized"

// Anonymize rewrites the identifiers of a payload in place. Session ids
// (which hold the tools' native session ids), project ids (hashes of the
// project paths, stable across exports), project names (including aliases)
// and source ids (hashes of the source paths) become ordinals: session-<n>,
// project-<n>, source-<n>. References stay consistent inside the payload, so
// every view and total is unchanged. Message and request ids are never part of
// a payload. Timestamps, models, providers, tool ids and counts are kept: they
// are the data being shared.
func Anonymize(p *Payload) {
	projects := map[string]string{}
	project := func(id string) string {
		if id == "" || id == "unknown" {
			return id
		}
		if v, ok := projects[id]; ok {
			return v
		}
		v := fmt.Sprintf("project-%d", len(projects)+1)
		projects[id] = v
		return v
	}
	for i, pr := range p.Dims.Project {
		name := pr.Name
		if pr.ID != "" && pr.ID != "unknown" {
			name = project(pr.ID)
		}
		p.Dims.Project[i] = ProjectOut{ID: project(pr.ID), Name: name}
	}
	// Sessions are numbered in time order so the numbering says nothing more
	// than the start times already do.
	order := slices.Clone(p.Sessions)
	slices.SortStableFunc(order, func(a, b SessionOut) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	sessions := make(map[string]string, len(order))
	for i, s := range order {
		sessions[s.ID] = fmt.Sprintf("session-%d", i+1)
	}
	for i := range p.Sessions {
		s := &p.Sessions[i]
		s.ID, s.ProjectID = sessions[s.ID], project(s.ProjectID)
	}
	for i := range p.Sources {
		s := &p.Sources[i]
		s.ID, s.PathHint = fmt.Sprintf("source-%d", i+1), ""
	}
	p.Meta.ProjectNames, p.Meta.Anonymized = ProjectNamesAnonymized, true
}

// mergeRows truncates event rows to a bucket size and merges equal keys.
func mergeRows(rows []catalog.Row, size time.Duration) []catalog.Row {
	type key struct {
		t                       int64
		tool, prov, model, proj string
	}
	acc := map[key]*catalog.Row{}
	var order []key
	for _, r := range rows {
		k := key{r.Time.Truncate(size).Unix(), r.Tool, r.Provider, r.Model, r.ProjectID}
		cur, ok := acc[k]
		if !ok {
			c := r
			c.Time, c.SessionID = r.Time.Truncate(size), ""
			acc[k] = &c
			order = append(order, k)
			continue
		}
		cur.Events += r.Events
		cur.Tokens.Add(r.Tokens)
		cur.WebSearch += r.WebSearch
		cur.CostPico += r.CostPico
		cur.Unknown += r.Unknown
		cur.Partial += r.Partial
	}
	out := make([]catalog.Row, 0, len(order))
	for _, k := range order {
		out = append(out, *acc[k])
	}
	return out
}
