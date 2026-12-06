// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package refresh

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aeciopires/seetok/internal/pipeline"
)

type fakeRunner struct {
	mu       sync.Mutex
	running  bool
	triggers []string
	dur      time.Duration
}

func (f *fakeRunner) Begin(_ context.Context, trigger string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running {
		return 0, pipeline.ErrRunning
	}
	f.running = true
	f.triggers = append(f.triggers, trigger)
	return int64(len(f.triggers)), nil
}

func (f *fakeRunner) Execute(ctx context.Context, id int64, _ string) (*pipeline.Result, error) {
	select {
	case <-time.After(f.dur):
	case <-ctx.Done():
	}
	f.mu.Lock()
	f.running = false
	f.mu.Unlock()
	return &pipeline.Result{SnapshotID: id}, nil
}

func TestRefreshLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fr := &fakeRunner{dur: 5 * time.Second}
		var maint atomic.Int32
		l := &Loop{Runner: fr, Interval: time.Minute, Maintenance: func(context.Context) { maint.Add(1) }}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		defer func() { cancel(); <-done }()
		go func() { l.Run(ctx); close(done) }()
		time.Sleep(3*time.Minute + 10*time.Second) // three interval runs, all finished
		synctest.Wait()
		// A manual refresh during a run is refused; between runs it starts one.
		fr.dur = 50 * time.Second
		id, err := l.Trigger(ctx, "manual")
		if err != nil || id == 0 {
			t.Fatal(id, err)
		}
		if _, err := l.Trigger(ctx, "manual"); err != pipeline.ErrRunning {
			t.Fatalf("overlap: %v", err)
		}
		if next := l.NextRun(); next.IsZero() {
			t.Error("next run unknown")
		}
		cancel()
		<-done
		fr.mu.Lock()
		defer fr.mu.Unlock()
		want := []string{"startup", "interval", "interval", "interval", "manual"}
		if len(fr.triggers) != len(want) {
			t.Fatalf("triggers %v", fr.triggers)
		}
		if maint.Load() != 4 {
			t.Errorf("maintenance ran %d times", maint.Load())
		}
	})
}

func TestManualOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fr := &fakeRunner{}
		l := &Loop{Runner: fr, Interval: 0}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { l.Run(ctx); close(done) }()
		time.Sleep(time.Hour)
		cancel()
		<-done
		if len(fr.triggers) != 1 || !l.NextRun().IsZero() {
			t.Fatalf("interval 0 must only run at startup: %v", fr.triggers)
		}
	})
}
