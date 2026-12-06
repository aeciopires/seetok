// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package refresh drives `seetok watch`: a collection at startup, one every
// interval (default 1m, 0 = manual only) and on demand. Runs never overlap;
// a tick that finds a run in progress is skipped. Price and exchange-rate
// maintenance runs in the background on the same ticks and never delays a
// collection.
package refresh

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aeciopires/seetok/internal/pipeline"
)

// Runner is what the loop needs from pipeline.Runner (an interface for tests).
type Runner interface {
	Begin(ctx context.Context, trigger string) (int64, error)
	Execute(ctx context.Context, id int64, trigger string) (*pipeline.Result, error)
}

// Loop schedules collections.
type Loop struct {
	Runner      Runner
	Interval    time.Duration
	Maintenance func(ctx context.Context) // price/FX refresh when due; may be nil
	Log         *slog.Logger

	mu          sync.Mutex
	next        time.Time
	wg          sync.WaitGroup
	maintaining atomic.Bool
}

// Trigger starts a run in the background and returns its snapshot id.
func (l *Loop) Trigger(ctx context.Context, trigger string) (int64, error) {
	id, err := l.Runner.Begin(ctx, trigger)
	if err != nil {
		return id, err
	}
	l.wg.Go(func() {
		if _, err := l.Runner.Execute(ctx, id, trigger); err != nil && !errors.Is(err, context.Canceled) && l.Log != nil {
			l.Log.Warn("collection failed", "component", "refresh", "trigger", trigger, "error", err.Error())
		}
	})
	return id, nil
}

// NextRun returns the time of the next scheduled collection (zero when the
// interval is 0).
func (l *Loop) NextRun() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.next
}

// maintain starts price/FX maintenance unless a previous run is still going.
func (l *Loop) maintain(ctx context.Context) {
	if l.Maintenance == nil || !l.maintaining.CompareAndSwap(false, true) {
		return
	}
	l.wg.Go(func() {
		defer l.maintaining.Store(false)
		l.Maintenance(ctx)
	})
}

// Run blocks until ctx is canceled, then waits for the running collection
// (which is canceled and rolled back) to finish.
func (l *Loop) Run(ctx context.Context) {
	defer l.wg.Wait()
	l.maintain(ctx)
	if _, err := l.Trigger(ctx, "startup"); err != nil && l.Log != nil {
		l.Log.Warn("startup collection not started", "component", "refresh", "error", err.Error())
	}
	if l.Interval <= 0 {
		<-ctx.Done()
		return
	}
	t := time.NewTicker(l.Interval)
	defer t.Stop()
	l.setNext(time.Now().Add(l.Interval))
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			l.setNext(now.Add(l.Interval))
			l.maintain(ctx)
			if _, err := l.Trigger(ctx, "interval"); err != nil && !errors.Is(err, pipeline.ErrRunning) && l.Log != nil {
				l.Log.Warn("scheduled collection not started", "component", "refresh", "error", err.Error())
			}
		}
	}
}

func (l *Loop) setNext(t time.Time) {
	l.mu.Lock()
	l.next = t
	l.mu.Unlock()
}
