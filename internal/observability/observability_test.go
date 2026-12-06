// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package observability

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestMetricsGolden(t *testing.T) {
	m := NewMetrics()
	DeclareSeetok(m)
	want := map[string][]string{
		"seetok_build_info":                    {"version", "commit", "goversion"},
		"seetok_collect_runs_total":            {"trigger", "status"},
		"seetok_collect_duration_seconds":      nil,
		"seetok_collect_records_total":         {"tool", "result"},
		"seetok_collect_skipped_total":         {"tool", "reason"},
		"seetok_source_status":                 {"tool", "status"},
		"seetok_source_bytes_read_total":       {"tool"},
		"seetok_usage_tokens_total":            {"tool", "provider", "model", "type"},
		"seetok_usage_cost_usd_total":          {"tool", "provider", "model"},
		"seetok_price_unknown_models":          nil,
		"seetok_http_requests_total":           {"route", "method", "code"},
		"seetok_http_request_duration_seconds": {"route"},
	}
	got := m.Families()
	if len(got) != len(want) {
		t.Fatalf("%d families", len(got))
	}
	for name, labels := range want {
		if !slices.Equal(got[name], labels) && (len(labels) != 0 || len(got[name]) != 0) {
			t.Errorf("%s labels %v, want %v", name, got[name], labels)
		}
		for _, l := range got[name] {
			if slices.Contains(ForbiddenLabels, l) {
				t.Errorf("forbidden label %s", l)
			}
		}
	}
	m.Add("seetok_collect_runs_total", 2, "cli", "completed")
	m.Observe("seetok_collect_duration_seconds", 0.2)
	m.Set("seetok_source_status", 1, `a"b`, "ok")
	m.OnScrape(func(m *Metrics) { m.Set("seetok_price_unknown_models", 3) })
	var buf bytes.Buffer
	m.WriteText(&buf)
	out := buf.String()
	for _, s := range []string{`seetok_collect_runs_total{trigger="cli",status="completed"} 2`, `seetok_collect_duration_seconds_bucket{le="0.25"} 1`,
		`seetok_collect_duration_seconds_count 1`, `tool="a\"b"`, "seetok_price_unknown_models 3", "# TYPE seetok_usage_tokens_total gauge"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q", s)
		}
	}
	m.ResetFamily("seetok_source_status")
	defer func() {
		if recover() == nil {
			t.Error("forbidden label accepted")
		}
	}()
	m.Declare("x", "x", "gauge", "project")
}

func TestLogger(t *testing.T) {
	var buf bytes.Buffer
	for _, lv := range []string{"debug", "warn", "error", "info"} {
		NewLogger(&buf, lv, "text").Error("x")
	}
	NewLogger(&buf, "info", "json").Info("y", "k", 1)
	if !strings.Contains(buf.String(), `"msg":"y"`) {
		t.Fatal(buf.String())
	}
	home, _ := os.UserHomeDir()
	if home != "" && RedactHome(home+"/a/b") != "~/a/b" {
		t.Error("redact")
	}
	if RedactHome("/etc/x") != "/etc/x" {
		t.Error("redact non-home")
	}
}
