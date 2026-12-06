// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package example is a minimal collector brick that reads a toy JSONL format.
// It exists to prove that a harness can be added without touching the core
// (TestAddBrickWithoutCoreChanges) and as the worked example of
// docs/collectors/adding-a-collector.md. It is compiled only with -tags example.
//
// Format: one JSON object per line in <root>/*.toy.jsonl:
//
//	{"id":"r1","session":"s1","cwd":"/work/p","model":"toy-1","ts":"2026-01-02T03:04:05Z","in":10,"out":5}
package example

import (
	"context"
	json "encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/sourcefs"
)

// ID is the stable tool id.
const ID = "example"

// Collector implements collectors.Collector.
type Collector struct{}

func init() { registry.Register(Collector{}) }

// Descriptor implements collectors.Collector.
func (Collector) Descriptor() collectors.Descriptor {
	return collectors.Descriptor{
		ID: ID, Order: 90, Short: "example", DisplayName: "Example Tool", Vendor: "seetok tests",
		IconSVG:      "M12 3 3 21h18z",
		DocsURL:      "https://github.com/aeciopires/seetok/blob/main/docs/collectors/adding-a-collector.md",
		UpstreamURL:  "https://github.com/aeciopires/seetok",
		DefaultPaths: map[string][]string{"linux": {"~/.example-tool"}, "darwin": {"~/.example-tool"}},
		Capabilities: []string{collectors.CapBillable},
		EmptyStates: map[model.SourceStatus]string{
			model.SourceNotInstalled: "Example Tool was not found.",
		},
	}
}

// Installed implements collectors.Collector.
func (Collector) Installed(context.Context, collectors.SourceConfig) collectors.InstallInfo {
	return collectors.InstallInfo{}
}

// Discover implements collectors.Collector.
func (c Collector) Discover(_ context.Context, cfg collectors.SourceConfig) ([]model.Source, error) {
	var out []model.Source
	for _, ps := range collectors.CandidatePaths(c.Descriptor(), cfg) {
		if st, err := os.Stat(ps.Path); err == nil && st.IsDir() {
			out = append(out, model.Source{ID: model.SourceIDFor(ID, ps.Path), Tool: ID, Kind: "jsonl-tree", Path: ps.Path, Origin: ps.Origin, Status: model.SourceOK})
		}
	}
	return out, nil
}

type line struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	Cwd     string `json:"cwd"`
	Model   string `json:"model"`
	TS      string `json:"ts"`
	In      int64  `json:"in"`
	Out     int64  `json:"out"`
}

// Collect implements collectors.Collector (no incremental checkpoints: the
// idempotent upsert makes full re-reads safe).
func (Collector) Collect(ctx context.Context, src model.Source, _ collectors.Checkpoints, sink collectors.Sink) (model.SourceStats, error) {
	var stats model.SourceStats
	entries, err := os.ReadDir(src.Path)
	if err != nil {
		return stats, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".toy.jsonl") || !e.Type().IsRegular() {
			continue
		}
		stats.FilesSeen++
		f, _, err := sourcefs.Open(filepath.Join(src.Path, e.Name()))
		if err != nil {
			continue
		}
		r := sourcefs.NewJSONL(f, 0)
		for l := range r.Lines() {
			stats.RecordsRead++
			var v line
			if l.TooLong || json.Unmarshal(l.Data, &v) != nil {
				stats.Skip(collectors.SkipMalformedJSON)
				continue
			}
			ts, err := time.Parse(time.RFC3339, v.TS)
			if err != nil || v.ID == "" || v.Model == "" {
				stats.Skip(collectors.SkipUnknownFormat)
				continue
			}
			ev := model.UsageEvent{
				Key: model.EventKey(ID, v.ID), Tool: ID, Provider: "unknown", Model: v.Model,
				SessionID: ID + ":" + v.Session, Timestamp: ts.UTC(), ProjectPath: v.Cwd,
				Tokens: model.TokenCounts{Input: v.In, Output: v.Out},
				Origin: model.Origin{FormatVersion: "example/1"},
			}
			if err := sink.Event(ev); err != nil {
				f.Close()
				return stats, err
			}
		}
		stats.BytesRead += r.BytesRead()
		f.Close()
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
	}
	return stats, nil
}
