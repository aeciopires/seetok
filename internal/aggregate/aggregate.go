// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package aggregate turns hourly UTC rollups (or event-level rows) into
// periods in the user's timezone, summaries, rankings and derived metrics.
package aggregate

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/model"
)

// Granularity of a time series.
type Granularity string

// Granularities.
const (
	Hour  Granularity = "hour"
	Day   Granularity = "day"
	Week  Granularity = "week"
	Month Granularity = "month"
)

// ParseGranularity validates a granularity.
func ParseGranularity(s string) (Granularity, error) {
	switch g := Granularity(s); g {
	case Hour, Day, Week, Month:
		return g, nil
	case "":
		return Day, nil
	}
	return "", fmt.Errorf("granularity %q: must be hour, day, week or month", s)
}

// BucketStart returns the start of the period containing t in loc.
func BucketStart(t time.Time, g Granularity, loc *time.Location, weekStart time.Weekday) time.Time {
	l := t.In(loc)
	switch g {
	case Hour:
		return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), 0, 0, 0, loc)
	case Week:
		d := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
		back := (int(d.Weekday()) - int(weekStart) + 7) % 7
		return d.AddDate(0, 0, -back)
	case Month:
		return time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
	default:
		return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	}
}

// NeedsEventLevel reports whether hourly UTC buckets cannot be mapped to
// local periods exactly (a zone offset that is not a whole hour in the range).
func NeedsEventLevel(loc *time.Location, from, to time.Time) bool {
	if loc == nil {
		return false
	}
	probe := []time.Time{from, to}
	if from.IsZero() || to.IsZero() {
		probe = []time.Time{time.Now().AddDate(-3, 0, 0), time.Now()}
	}
	start, end := probe[0], probe[1]
	if start.After(end) {
		start, end = end, start
	}
	for t := start; !t.After(end); t = t.Add(30 * 24 * time.Hour) {
		if _, off := t.In(loc).Zone(); off%3600 != 0 {
			return true
		}
	}
	_, off := end.In(loc).Zone()
	return off%3600 != 0
}

// Metrics are the summed values of a group.
type Metrics struct {
	Events    int64             `json:"events"`
	Tokens    model.TokenTotals `json:"tokens"`
	Total     int64             `json:"total_tokens"`
	WebSearch int64             `json:"web_search,omitzero"`
	CostPico  int64             `json:"cost_pico"`
	Unknown   int64             `json:"unpriced_events"`
	Partial   int64             `json:"partial_events"`
}

func (m *Metrics) add(r catalog.Row) {
	m.Events += r.Events
	m.Tokens.Add(r.Tokens)
	m.Total = m.Tokens.Total()
	m.WebSearch += r.WebSearch
	m.CostPico += r.CostPico
	m.Unknown += r.Unknown
	m.Partial += r.Partial
}

// Dimension returns a row's value for a dimension.
func Dimension(r catalog.Row, dim string) string {
	switch dim {
	case "tool":
		return r.Tool
	case "provider":
		return r.Provider
	case "model":
		return r.Model
	case "project":
		return r.ProjectID
	case "session":
		return r.SessionID
	}
	return ""
}

// ValidDimension reports whether dim is a known dimension ("" = none).
func ValidDimension(dim string) bool {
	return slices.Contains([]string{"", "tool", "provider", "model", "project", "session"}, dim)
}

// Point is one period of one group.
type Point struct {
	Start time.Time `json:"start"`
	Group string    `json:"group,omitempty"`
	Metrics
}

// Series buckets rows by period in loc and by groupBy ("" = single series).
func Series(rows []catalog.Row, g Granularity, loc *time.Location, weekStart time.Weekday, groupBy string) []Point {
	type key struct {
		start int64
		group string
	}
	acc := map[key]*Point{}
	for _, r := range rows {
		s := BucketStart(r.Time, g, loc, weekStart)
		k := key{s.Unix(), Dimension(r, groupBy)}
		p, ok := acc[k]
		if !ok {
			p = &Point{Start: s, Group: k.group}
			acc[k] = p
		}
		p.add(r)
	}
	out := make([]Point, 0, len(acc))
	for _, p := range acc {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Point) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Group, b.Group))
	})
	return out
}

// Summary is the KPI block of the overview.
type Summary struct {
	Metrics
	ActiveHours       int64     `json:"active_hours"`
	Sessions          int64     `json:"sessions"`
	CacheHitRatio     float64   `json:"cache_hit_ratio"`
	BurnTokensPerHour float64   `json:"burn_tokens_per_hour"`
	BurnCostPerHour   int64     `json:"burn_cost_pico_per_hour"`
	First             time.Time `json:"first,omitzero"`
	Last              time.Time `json:"last,omitzero"`
}

// Summarize sums rows. Active hours are distinct UTC hours with events.
func Summarize(rows []catalog.Row) Summary {
	var s Summary
	hours := map[int64]bool{}
	sessions := map[string]bool{}
	for _, r := range rows {
		s.add(r)
		if r.Events > 0 {
			hours[r.Time.Truncate(time.Hour).Unix()] = true
		}
		if r.SessionID != "" {
			sessions[r.SessionID] = true
		}
		if s.First.IsZero() || r.Time.Before(s.First) {
			s.First = r.Time
		}
		if r.Time.After(s.Last) {
			s.Last = r.Time
		}
	}
	s.ActiveHours, s.Sessions = int64(len(hours)), int64(len(sessions))
	s.CacheHitRatio = CacheHitRatio(s.Tokens)
	if s.ActiveHours > 0 {
		s.BurnTokensPerHour = float64(s.Total) / float64(s.ActiveHours)
		s.BurnCostPerHour = s.CostPico / s.ActiveHours
	}
	return s
}

// CacheHitRatio is cache_read / (input + cache_read + cache_write).
func CacheHitRatio(t model.TokenTotals) float64 {
	den := t.Input + t.CacheRead + t.CacheWrite5m + t.CacheWrite1h
	if den == 0 {
		return 0
	}
	return float64(t.CacheRead) / float64(den)
}

// Item is one ranked value of a dimension.
type Item struct {
	Key string `json:"key"`
	Metrics
	Sessions int64 `json:"sessions"`
}

// Breakdown ranks the values of a dimension by total tokens, then cost.
func Breakdown(rows []catalog.Row, dim string) []Item {
	acc := map[string]*Item{}
	sess := map[string]map[string]bool{}
	for _, r := range rows {
		k := Dimension(r, dim)
		it, ok := acc[k]
		if !ok {
			it = &Item{Key: k}
			acc[k] = it
			sess[k] = map[string]bool{}
		}
		it.add(r)
		if r.SessionID != "" {
			sess[k][r.SessionID] = true
		}
	}
	out := make([]Item, 0, len(acc))
	for k, it := range acc {
		it.Sessions = int64(len(sess[k]))
		out = append(out, *it)
	}
	slices.SortFunc(out, func(a, b Item) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(b.CostPico, a.CostPico), cmp.Compare(a.Key, b.Key))
	})
	return out
}
