// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package observability

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Metrics is a tiny Prometheus registry (counters, gauges, histograms with
// labels) written with the standard library. Labels never include project or
// session values (cardinality and privacy).
type Metrics struct {
	mu       sync.Mutex
	families map[string]*family
	// Collect is called on every scrape to refresh gauge families computed
	// from the catalog (e.g. seetok_usage_tokens_total).
	collectors []func(*Metrics)
}

type family struct {
	name, help, kind string
	labels           []string
	buckets          []float64
	series           map[string]*series
}

type series struct {
	labelValues []string
	value       float64
	counts      []uint64 // histogram buckets
	sum         float64
	count       uint64
}

// DefaultBuckets for durations in seconds.
var DefaultBuckets = []float64{0.005, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300}

// ForbiddenLabels must never be used (tested).
var ForbiddenLabels = []string{"project", "project_id", "session", "session_id", "path", "user", "host"}

// NewMetrics returns an empty registry.
func NewMetrics() *Metrics { return &Metrics{families: map[string]*family{}} }

func (m *Metrics) fam(name, help, kind string, labels []string, buckets []float64) *family {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.families[name]
	if !ok {
		for _, l := range labels {
			if slices.Contains(ForbiddenLabels, l) {
				panic("forbidden metric label " + l)
			}
		}
		f = &family{name: name, help: help, kind: kind, labels: labels, buckets: buckets, series: map[string]*series{}}
		m.families[name] = f
	}
	return f
}

// Declare registers a family so it is exposed even before the first sample.
func (m *Metrics) Declare(name, help, kind string, labels ...string) {
	var b []float64
	if kind == "histogram" {
		b = DefaultBuckets
	}
	m.fam(name, help, kind, labels, b)
}

func (m *Metrics) get(f *family, values []string) *series {
	if len(values) != len(f.labels) {
		panic(fmt.Sprintf("metric %s: want %d label values, got %d", f.name, len(f.labels), len(values)))
	}
	key := strings.Join(values, "\x00")
	s, ok := f.series[key]
	if !ok {
		s = &series{labelValues: slices.Clone(values)}
		if f.kind == "histogram" {
			s.counts = make([]uint64, len(f.buckets))
		}
		f.series[key] = s
	}
	return s
}

// Add increments a counter.
func (m *Metrics) Add(name string, v float64, labelValues ...string) {
	f := m.mustFam(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.get(f, labelValues).value += v
}

// Set sets a gauge.
func (m *Metrics) Set(name string, v float64, labelValues ...string) {
	f := m.mustFam(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.get(f, labelValues).value = v
}

// ResetFamily removes every series of a family (used by scrape-time gauges).
func (m *Metrics) ResetFamily(name string) {
	f := m.mustFam(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(f.series)
}

// Observe records a histogram sample.
func (m *Metrics) Observe(name string, v float64, labelValues ...string) {
	f := m.mustFam(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.get(f, labelValues)
	for i, b := range f.buckets {
		if v <= b {
			s.counts[i]++
		}
	}
	s.sum += v
	s.count++
}

// OnScrape registers a function run before each exposition.
func (m *Metrics) OnScrape(fn func(*Metrics)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collectors = append(m.collectors, fn)
}

func (m *Metrics) mustFam(name string) *family {
	m.mu.Lock()
	f, ok := m.families[name]
	m.mu.Unlock()
	if !ok {
		panic("undeclared metric " + name)
	}
	return f
}

// Families returns the declared family names and labels (golden test).
func (m *Metrics) Families() map[string][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]string{}
	for n, f := range m.families {
		out[n] = slices.Clone(f.labels)
	}
	return out
}

// WriteText writes the Prometheus text exposition format 0.0.4.
func (m *Metrics) WriteText(w io.Writer) error {
	m.mu.Lock()
	cols := slices.Clone(m.collectors)
	m.mu.Unlock()
	for _, c := range cols {
		c(m)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range m.families {
			if !yield(n) {
				return
			}
		}
	})
	var b strings.Builder
	for _, n := range names {
		f := m.families[n]
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.name, escapeHelp(f.help), f.name, f.kind)
		ss := make([]*series, 0, len(f.series))
		for _, s := range f.series {
			ss = append(ss, s)
		}
		slices.SortFunc(ss, func(a, b *series) int {
			return cmp.Compare(strings.Join(a.labelValues, "\x00"), strings.Join(b.labelValues, "\x00"))
		})
		for _, s := range ss {
			if f.kind == "histogram" {
				for i, bound := range f.buckets {
					fmt.Fprintf(&b, "%s_bucket%s %d\n", f.name, labels(f.labels, s.labelValues, "le", fmtFloat(bound)), s.counts[i])
				}
				fmt.Fprintf(&b, "%s_bucket%s %d\n", f.name, labels(f.labels, s.labelValues, "le", "+Inf"), s.count)
				fmt.Fprintf(&b, "%s_sum%s %s\n", f.name, labels(f.labels, s.labelValues), fmtFloat(s.sum))
				fmt.Fprintf(&b, "%s_count%s %d\n", f.name, labels(f.labels, s.labelValues), s.count)
				continue
			}
			fmt.Fprintf(&b, "%s%s %s\n", f.name, labels(f.labels, s.labelValues), fmtFloat(s.value))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func labels(names, values []string, extra ...string) string {
	if len(names) == 0 && len(extra) == 0 {
		return ""
	}
	parts := make([]string, 0, len(names)+1)
	for i, n := range names {
		parts = append(parts, n+`="`+escapeLabel(values[i])+`"`)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		parts = append(parts, extra[i]+`="`+extra[i+1]+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func escapeLabel(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func escapeHelp(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
}

func fmtFloat(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// DeclareSeetok declares every seetok metric family (plan 7.13).
func DeclareSeetok(m *Metrics) {
	m.Declare("seetok_build_info", "Build information.", "gauge", "version", "commit", "goversion")
	m.Declare("seetok_collect_runs_total", "Collection runs by trigger and status.", "counter", "trigger", "status")
	m.Declare("seetok_collect_duration_seconds", "Duration of collection runs.", "histogram")
	m.Declare("seetok_collect_records_total", "Records processed by result.", "counter", "tool", "result")
	m.Declare("seetok_collect_skipped_total", "Skipped records by reason.", "counter", "tool", "reason")
	m.Declare("seetok_source_status", "Source status (1 = current status).", "gauge", "tool", "status")
	m.Declare("seetok_source_bytes_read_total", "Bytes read from sources.", "counter", "tool")
	m.Declare("seetok_usage_tokens_total", "Tokens in the catalog.", "gauge", "tool", "provider", "model", "type")
	m.Declare("seetok_usage_cost_usd_total", "Estimated cost in USD in the catalog.", "gauge", "tool", "provider", "model")
	m.Declare("seetok_price_unknown_models", "Models seen without a price.", "gauge")
	m.Declare("seetok_http_requests_total", "HTTP requests.", "counter", "route", "method", "code")
	m.Declare("seetok_http_request_duration_seconds", "HTTP request duration.", "histogram", "route")
}
