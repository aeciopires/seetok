// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package collectortest is the conformance suite every collector brick must
// pass (plan 7.2): empty sources emit nothing, one pass equals many
// incremental passes, source bytes never change, canary text never reaches an
// event, cancellation leaves checkpoints unchanged.
package collectortest

import (
	"context"
	json "encoding/json/v2"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/privacy"
	"github.com/aeciopires/seetok/internal/testutil"
)

// Sink records events and checkpoints in memory.
type Sink struct {
	mu     sync.Mutex
	Events map[string]model.UsageEvent
	CPs    map[string]model.SourceFile
	Order  []string // "e:<key>" / "c:<file id>" in emission order
}

// NewSink returns an empty sink.
func NewSink() *Sink {
	return &Sink{Events: map[string]model.UsageEvent{}, CPs: map[string]model.SourceFile{}}
}

// Event implements collectors.Sink with the "more complete wins" rule.
func (s *Sink) Event(ev model.UsageEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.Events[ev.Key]; !ok || ev.Tokens.MoreCompleteThan(old.Tokens) {
		s.Events[ev.Key] = ev
	}
	s.Order = append(s.Order, "e:"+ev.Key)
	return nil
}

// Checkpoint implements collectors.Sink.
func (s *Sink) Checkpoint(sf model.SourceFile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.CPs[sf.ID] = sf
	s.Order = append(s.Order, "c:"+sf.ID)
	return nil
}

// Fixture describes the data a brick is tested with.
type Fixture struct {
	Dir   string   // fixture directory (copied; *.sql become SQLite files)
	Paths []string // custom paths inside the copy (empty = the copy itself)
}

func discover(t *testing.T, c collectors.Collector, home string, paths []string) []model.Source {
	t.Helper()
	cfg := collectors.SourceConfig{Home: home, Env: func(string) string { return "" }}
	for _, p := range paths {
		cfg.Paths = append(cfg.Paths, collectors.PathSpec{Path: p, Origin: model.OriginFlag})
	}
	srcs, err := c.Discover(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(srcs, func(s model.Source) bool { return s.Status != model.SourceOK })
}

func collect(t *testing.T, c collectors.Collector, srcs []model.Source, sink *Sink, cps collectors.Checkpoints) model.SourceStats {
	t.Helper()
	var total model.SourceStats
	for _, s := range srcs {
		st, err := c.Collect(context.Background(), s, cps, sink)
		if err != nil {
			t.Fatalf("collect %s: %v", s.Kind, err)
		}
		total.Add(st)
	}
	return total
}

// Run executes the conformance suite.
func Run(t *testing.T, c collectors.Collector, fx Fixture) {
	d := c.Descriptor()
	t.Run("descriptor", func(t *testing.T) {
		if d.ID == "" || d.Short == "" || d.DisplayName == "" || d.DocsURL == "" || d.IconSVG == "" {
			t.Fatalf("incomplete descriptor: %+v", d)
		}
		if d.EmptyStates[model.SourceNotInstalled] == "" {
			t.Error("missing not_installed empty state")
		}
	})
	t.Run("empty source emits nothing", func(t *testing.T) {
		home := t.TempDir()
		srcs := discover(t, c, home, []string{t.TempDir()})
		sink := NewSink()
		collect(t, c, srcs, sink, collectors.Checkpoints{})
		if len(sink.Events) != 0 {
			t.Fatalf("%d events from an empty source", len(sink.Events))
		}
	})
	home := t.TempDir()
	testutil.CopyTree(t, fx.Dir, home+"/src")
	paths := []string{home + "/src"}
	if len(fx.Paths) > 0 {
		paths = nil
		for _, p := range fx.Paths {
			paths = append(paths, home+"/src/"+p)
		}
	}
	before := testutil.TreeState(t, home+"/src")
	srcs := discover(t, c, home, paths)
	if len(srcs) == 0 {
		t.Fatal("fixture produced no source")
	}
	one := NewSink()
	collect(t, c, srcs, one, collectors.Checkpoints{})
	t.Run("emits events", func(t *testing.T) {
		if len(one.Events) == 0 {
			t.Fatal("no events from the fixture")
		}
		for _, ev := range one.Events {
			if ev.Key == "" || string(ev.Tool) != d.ID || ev.Model == "" || ev.Timestamp.IsZero() || !strings.HasPrefix(ev.SessionID, d.ID+":") {
				t.Errorf("incomplete event %+v", ev)
			}
		}
	})
	t.Run("incremental equals one pass", func(t *testing.T) {
		again := NewSink()
		collect(t, c, srcs, again, collectors.Checkpoints(one.CPs))
		if len(again.Events) != 0 && len(one.CPs) > 0 {
			t.Errorf("unchanged sources emitted %d events", len(again.Events))
		}
		full := NewSink()
		collect(t, c, srcs, full, collectors.Checkpoints{})
		if !slices.Equal(slices.Sorted(maps.Keys(full.Events)), slices.Sorted(maps.Keys(one.Events))) {
			t.Error("two full passes differ")
		}
	})
	t.Run("no canary in events", func(t *testing.T) {
		for _, ev := range one.Events {
			b, _ := json.Marshal(ev)
			if strings.Contains(string(b), privacy.CanaryPrefix) || strings.Contains(ev.ProjectPath, privacy.CanaryPrefix) ||
				strings.Contains(ev.Origin.RowRef, privacy.CanaryPrefix) {
				t.Fatalf("canary leaked into an event: %s", b)
			}
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		sink := NewSink()
		for _, s := range srcs {
			_, _ = c.Collect(ctx, s, collectors.Checkpoints{}, sink)
		}
		// A canceled run must not advance any checkpoint.
		if len(sink.CPs) != 0 {
			t.Fatalf("%d checkpoints emitted after cancellation", len(sink.CPs))
		}
	})
	t.Run("sources untouched", func(t *testing.T) {
		after := testutil.TreeState(t, home+"/src")
		if len(after) != len(before) {
			t.Fatalf("files changed: %d -> %d", len(before), len(after))
		}
		for p, st := range before {
			if after[p] != st {
				t.Errorf("%s modified", p)
			}
		}
	})
}
