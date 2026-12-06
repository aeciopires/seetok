// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package pricing estimates costs from a versioned price table built from the
// official provider pricing pages (decision D3). It never invents a price: an
// unknown model has no cost, an unknown modifier makes the cost a lower bound.
package pricing

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/aeciopires/seetok/internal/model"
)

// Layer names, lowest to highest precedence.
const (
	LayerEmbedded = "embedded"
	LayerFetched  = "fetched"
	LayerUser     = "user"
)

// Tier is a long-context price tier.
type Tier struct {
	AboveInputTokens int64
	Input, Output    int64
	CacheRead        *int64
	CacheWrite5m     *int64
	CacheWrite1h     *int64
}

// Entry prices one model for a date range, in pico-USD per token.
type Entry struct {
	Provider       string
	Model          string
	Aliases        []string
	EffectiveFrom  time.Time
	EffectiveTo    *time.Time
	Input, Output  int64
	CacheRead      *int64
	CacheWrite5m   *int64
	CacheWrite1h   *int64
	Tiers          []Tier
	Modifiers      map[string]map[string]string // attribute -> value -> multiplier
	WebSearchPer1k *int64                       // pico-USD per 1,000 searches
	SourceURL      string
	RetrievedAt    time.Time
	Layer          string
}

// Covers reports whether the entry applies at t.
func (e *Entry) Covers(t time.Time) bool {
	if !e.EffectiveFrom.IsZero() && t.Before(e.EffectiveFrom) {
		return false
	}
	return e.EffectiveTo == nil || t.Before(*e.EffectiveTo)
}

// SamePrices reports whether two entries carry the same prices.
func (e *Entry) SamePrices(o *Entry) bool {
	a, _ := yaml.Marshal(toFileEntry(*e, false))
	b, _ := yaml.Marshal(toFileEntry(*o, false))
	return string(a) == string(b)
}

// LayerInfo describes one layer of the effective table.
type LayerInfo struct {
	Name        string    `json:"name"`
	Source      string    `json:"source"`
	RetrievedAt time.Time `json:"retrieved_at,omitzero"`
	SHA256      string    `json:"sha256"`
	Entries     int       `json:"entries"`
}

// Table is the effective price table (layers merged at lookup time).
type Table struct {
	Version string
	Layers  []LayerInfo
	layers  map[string][]Entry
}

// File is the YAML schema of the published table (internal/pricing/prices.yaml,
// embedded and downloaded) and of the user's prices.yaml. Prices are decimal
// strings in USD per million tokens.
type File struct {
	Version string      `yaml:"version,omitempty"` // YYYY-MM-DD.N, increases with every change
	Entries []FileEntry `yaml:"entries"`
}

// FileTier is a tier in YAML.
type FileTier struct {
	AboveInputTokens int64  `yaml:"above_input_tokens"`
	Input            string `yaml:"input"`
	Output           string `yaml:"output"`
	CacheRead        string `yaml:"cache_read,omitempty"`
	CacheWrite5m     string `yaml:"cache_write_5m,omitempty"`
	CacheWrite1h     string `yaml:"cache_write_1h,omitempty"`
}

// FileEntry is an entry in YAML.
type FileEntry struct {
	Provider       string                       `yaml:"provider"`
	Model          string                       `yaml:"model"`
	Aliases        []string                     `yaml:"aliases,omitempty"`
	EffectiveFrom  string                       `yaml:"effective_from,omitempty"`
	EffectiveTo    string                       `yaml:"effective_to,omitempty"`
	Input          string                       `yaml:"input"`
	Output         string                       `yaml:"output"`
	CacheRead      string                       `yaml:"cache_read,omitempty"`
	CacheWrite5m   string                       `yaml:"cache_write_5m,omitempty"`
	CacheWrite1h   string                       `yaml:"cache_write_1h,omitempty"`
	Tiers          []FileTier                   `yaml:"tiers,omitempty"`
	Modifiers      map[string]map[string]string `yaml:"modifiers,omitempty"`
	WebSearchPer1k string                       `yaml:"web_search_per_1k,omitempty"`
	SourceURL      string                       `yaml:"source_url,omitempty"`
	RetrievedAt    string                       `yaml:"retrieved_at,omitempty"`
}

//go:embed prices.yaml
var embeddedYAML []byte

// Embedded returns the raw embedded snapshot.
func Embedded() []byte { return embeddedYAML }

// ParseFile parses a price file strictly and converts it to entries.
func ParseFile(data []byte, layer string) (File, []Entry, error) {
	f, err := unmarshalFile(data)
	if err != nil {
		return f, nil, err
	}
	entries := make([]Entry, 0, len(f.Entries))
	for i, fe := range f.Entries {
		e, err := fromFileEntry(fe, layer)
		if err != nil {
			return f, nil, fmt.Errorf("entry %d (%s/%s): %w", i+1, fe.Provider, fe.Model, err)
		}
		entries = append(entries, e)
	}
	return f, entries, nil
}

// errMalformedFile is returned when the YAML decoder panics on hostile input
// (go-yaml v1.19.2 dereferences nil on a custom tag over a sequence, e.g.
// "entries: !00 00"). The panic value is not included: it may echo the input.
var errMalformedFile = errors.New("malformed price file")

// unmarshalFile decodes a price file strictly and turns a decoder panic into
// errMalformedFile, so a bad user or fetched file never crashes the binary.
func unmarshalFile(data []byte) (f File, err error) {
	defer func() {
		if recover() != nil {
			f, err = File{}, errMalformedFile
		}
	}()
	err = yaml.UnmarshalWithOptions(data, &f, yaml.Strict(), yaml.DisallowUnknownField())
	return f, err
}

func parseOpt(s string) (*int64, error) {
	if s == "" {
		return nil, nil
	}
	v, err := model.ParseUSDPerMTok(s)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func parseDate(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	return time.Parse(time.DateOnly, s)
}

func fromFileEntry(fe FileEntry, layer string) (Entry, error) {
	e := Entry{
		Provider: strings.ToLower(fe.Provider), Model: NormalizeModel(fe.Model), SourceURL: fe.SourceURL,
		Modifiers: fe.Modifiers, Layer: layer,
	}
	if e.Provider == "" || e.Model == "" {
		return e, fmt.Errorf("provider and model are required")
	}
	for _, a := range fe.Aliases {
		e.Aliases = append(e.Aliases, NormalizeModel(a))
	}
	var err error
	if e.Input, err = model.ParseUSDPerMTok(fe.Input); err != nil {
		return e, fmt.Errorf("input: %w", err)
	}
	if e.Output, err = model.ParseUSDPerMTok(fe.Output); err != nil {
		return e, fmt.Errorf("output: %w", err)
	}
	if e.CacheRead, err = parseOpt(fe.CacheRead); err != nil {
		return e, fmt.Errorf("cache_read: %w", err)
	}
	if e.CacheWrite5m, err = parseOpt(fe.CacheWrite5m); err != nil {
		return e, fmt.Errorf("cache_write_5m: %w", err)
	}
	if e.CacheWrite1h, err = parseOpt(fe.CacheWrite1h); err != nil {
		return e, fmt.Errorf("cache_write_1h: %w", err)
	}
	if fe.WebSearchPer1k != "" {
		// USD per 1,000 searches -> pico-USD per 1,000 searches.
		v, err := model.ParseUSD(fe.WebSearchPer1k)
		if err != nil {
			return e, fmt.Errorf("web_search_per_1k: %w", err)
		}
		e.WebSearchPer1k = &v
	}
	for _, ft := range fe.Tiers {
		t := Tier{AboveInputTokens: ft.AboveInputTokens}
		if t.Input, err = model.ParseUSDPerMTok(ft.Input); err != nil {
			return e, fmt.Errorf("tier input: %w", err)
		}
		if t.Output, err = model.ParseUSDPerMTok(ft.Output); err != nil {
			return e, fmt.Errorf("tier output: %w", err)
		}
		if t.CacheRead, err = parseOpt(ft.CacheRead); err != nil {
			return e, err
		}
		if t.CacheWrite5m, err = parseOpt(ft.CacheWrite5m); err != nil {
			return e, err
		}
		if t.CacheWrite1h, err = parseOpt(ft.CacheWrite1h); err != nil {
			return e, err
		}
		e.Tiers = append(e.Tiers, t)
	}
	slices.SortFunc(e.Tiers, func(a, b Tier) int { return cmp.Compare(a.AboveInputTokens, b.AboveInputTokens) })
	for attr, vals := range e.Modifiers {
		for v, m := range vals {
			if _, err := parseMultiplier(m); err != nil {
				return e, fmt.Errorf("modifier %s=%s: %w", attr, v, err)
			}
		}
	}
	if e.EffectiveFrom, err = parseDate(fe.EffectiveFrom); err != nil {
		return e, fmt.Errorf("effective_from: %w", err)
	}
	if fe.EffectiveTo != "" {
		t, err := parseDate(fe.EffectiveTo)
		if err != nil {
			return e, fmt.Errorf("effective_to: %w", err)
		}
		e.EffectiveTo = &t
	}
	if e.RetrievedAt, err = parseDate(fe.RetrievedAt); err != nil {
		return e, fmt.Errorf("retrieved_at: %w", err)
	}
	return e, nil
}

func fmtOpt(p *int64) string {
	if p == nil {
		return ""
	}
	return trimDec(model.FormatPerMTok(*p))
}

func trimDec(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func fmtDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	if t.Equal(t.Truncate(24 * time.Hour)) {
		return t.Format(time.DateOnly)
	}
	return t.UTC().Format(time.RFC3339)
}

func toFileEntry(e Entry, withMeta bool) FileEntry {
	fe := FileEntry{
		Provider: e.Provider, Model: e.Model, Aliases: e.Aliases,
		Input: fmtOpt(&e.Input), Output: fmtOpt(&e.Output),
		CacheRead: fmtOpt(e.CacheRead), CacheWrite5m: fmtOpt(e.CacheWrite5m), CacheWrite1h: fmtOpt(e.CacheWrite1h),
		Modifiers: e.Modifiers,
	}
	if e.WebSearchPer1k != nil {
		fe.WebSearchPer1k = trimDec(fmt.Sprintf("%d.%012d", *e.WebSearchPer1k/model.PicoPerUSD, *e.WebSearchPer1k%model.PicoPerUSD))
	}
	for _, t := range e.Tiers {
		fe.Tiers = append(fe.Tiers, FileTier{
			AboveInputTokens: t.AboveInputTokens, Input: fmtOpt(&t.Input), Output: fmtOpt(&t.Output),
			CacheRead: fmtOpt(t.CacheRead), CacheWrite5m: fmtOpt(t.CacheWrite5m), CacheWrite1h: fmtOpt(t.CacheWrite1h),
		})
	}
	if withMeta {
		fe.EffectiveFrom = fmtDate(e.EffectiveFrom)
		if e.EffectiveTo != nil {
			fe.EffectiveTo = fmtDate(*e.EffectiveTo)
		}
		fe.SourceURL = e.SourceURL
		fe.RetrievedAt = fmtDate(e.RetrievedAt)
	}
	return fe
}

// MarshalFile writes entries as YAML.
func MarshalFile(f File, entries []Entry) ([]byte, error) {
	f.Entries = nil
	sorted := slices.Clone(entries)
	slices.SortStableFunc(sorted, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Model, b.Model),
			a.EffectiveFrom.Compare(b.EffectiveFrom))
	})
	for _, e := range sorted {
		f.Entries = append(f.Entries, toFileEntry(e, true))
	}
	return yaml.MarshalWithOptions(f, yaml.IndentSequence(true))
}

// NewTable builds the effective table from the layers (any may be empty).
// publishedVersion is the version of the published table in use (embedded or
// downloaded); the user layer adds "+<sha256 of the user file>[:8]".
func NewTable(publishedVersion string, layers map[string][]Entry, infos []LayerInfo) *Table {
	t := &Table{Version: publishedVersion, Layers: infos, layers: layers}
	for _, li := range infos {
		if li.Name == LayerUser && li.Entries > 0 && len(li.SHA256) >= 8 {
			t.Version += "+" + li.SHA256[:8]
		}
	}
	return t
}

// CompareVersions orders published table versions "YYYY-MM-DD.N".
func CompareVersions(a, b string) int {
	ad, an, _ := strings.Cut(a, ".")
	bd, bn, _ := strings.Cut(b, ".")
	if c := cmp.Compare(ad, bd); c != 0 {
		return c
	}
	ai, _ := strconv.Atoi(an)
	bi, _ := strconv.Atoi(bn)
	return cmp.Compare(ai, bi)
}

// Entries returns the entries of a layer.
func (t *Table) Entries(layer string) []Entry { return t.layers[layer] }

// AllEntries returns every entry, highest layer first.
func (t *Table) AllEntries() []Entry {
	var out []Entry
	for _, l := range []string{LayerUser, LayerFetched, LayerEmbedded} {
		out = append(out, t.layers[l]...)
	}
	return out
}

// HashBytes returns the hex SHA-256 of data.
func HashBytes(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}
