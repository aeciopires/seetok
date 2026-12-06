// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package pipeline runs one collection: discovery, parsing (one goroutine per
// brick), pricing and the single catalog writer with batched transactions
// (plan 5.3, 5.4). It never names a harness.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/collectors"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/model"
	"github.com/aeciopires/seetok/internal/observability"
	"github.com/aeciopires/seetok/internal/pricing"
)

// BatchSize is the number of events per write transaction.
const BatchSize = 1000

// UnsupportedProviders are provider ids whose records are skipped (no Ollama
// support, plan 0.1).
var UnsupportedProviders = []string{"ollama"}

// Workers is implemented by bricks that parse files in parallel.
type Workers interface{ SetWorkers(int) }

// Runner runs collections. It is safe for concurrent use; runs never overlap.
type Runner struct {
	Catalog *catalog.Catalog
	Config  *config.Config
	Prices  func() *pricing.Table
	Log     *slog.Logger
	Metrics *observability.Metrics
	Home    string
	Env     func(string) string
	GOOS    string

	mu      sync.Mutex
	running bool
	current int64
	last    *Result
}

// Result summarizes one run.
type Result struct {
	SnapshotID int64                        `json:"snapshot_id"`
	Trigger    string                       `json:"trigger"`
	Status     model.SnapshotStatus         `json:"status"`
	Error      string                       `json:"error,omitempty"`
	StartedAt  time.Time                    `json:"started_at"`
	Duration   time.Duration                `json:"duration_ns"`
	PerSource  map[string]model.SourceStats `json:"sources"`
	Sources    []model.Source               `json:"-"`
	EventsNew  int64                        `json:"events_new"`
	Skipped    int64                        `json:"skipped"`
}

// ErrRunning is returned when a run is already in progress.
var ErrRunning = errors.New("a collection is already running")

// Running returns the id of the running snapshot (0 when idle).
func (r *Runner) Running() (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current, r.running
}

// Last returns the result of the last finished run.
func (r *Runner) Last() *Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Begin reserves the runner and records a snapshot; the caller must call
// Execute with the returned id. It lets the API answer 202 with the id.
func (r *Runner) Begin(ctx context.Context, trigger string) (int64, error) {
	r.mu.Lock()
	if r.running {
		id := r.current
		r.mu.Unlock()
		return id, ErrRunning
	}
	r.running = true
	r.mu.Unlock()
	id, err := r.Catalog.StartSnapshot(context.WithoutCancel(ctx), trigger)
	r.mu.Lock()
	if err != nil {
		r.running = false
	} else {
		r.current = id
	}
	r.mu.Unlock()
	return id, err
}

// Run is Begin + Execute.
func (r *Runner) Run(ctx context.Context, trigger string) (*Result, error) {
	id, err := r.Begin(ctx, trigger)
	if err != nil {
		return nil, err
	}
	return r.Execute(ctx, id, trigger)
}

type item struct {
	ev       *model.UsageEvent
	cp       *model.SourceFile
	sourceID string
}

type counts struct{ new, updated, dup int64 }

// Execute performs a reserved run.
func (r *Runner) Execute(ctx context.Context, snapshotID int64, trigger string) (*Result, error) {
	start := time.Now()
	res := &Result{SnapshotID: snapshotID, Trigger: trigger, StartedAt: start.UTC(), PerSource: map[string]model.SourceStats{}}
	defer func() {
		r.mu.Lock()
		r.running, r.current, r.last = false, 0, res
		r.mu.Unlock()
	}()
	log := r.Log.With("component", "collect", "snapshot_id", snapshotID)
	table := r.Prices()

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	// 1. Discovery.
	type job struct {
		c       collectors.Collector
		sources []model.Source
	}
	var jobs []job
	for _, c := range registry.All() {
		d := c.Descriptor()
		ts := r.Config.Sources[d.ID]
		scfg := r.sourceConfig(ts)
		if !slices.Contains(r.Config.Tools, d.ID) {
			res.Sources = append(res.Sources, model.Source{ID: model.SourceIDFor(model.Tool(d.ID), ""), Tool: model.Tool(d.ID), Kind: "none", Origin: model.OriginDefault, Status: model.SourceDisabled})
			continue
		}
		if w, ok := c.(Workers); ok {
			w.SetWorkers(r.Config.ParseWorkers)
		}
		srcs, err := c.Discover(ctx, scfg)
		if err != nil {
			log.Warn("discovery failed", "tool", d.ID, "error", err.Error())
		}
		var usable []model.Source
		for _, s := range srcs {
			if s.Status == model.SourceOK {
				usable = append(usable, s)
			} else {
				res.Sources = append(res.Sources, s)
			}
		}
		if len(srcs) == 0 {
			st := model.SourceNotInstalled
			if c.Installed(ctx, scfg).Installed {
				st = model.SourceInstalledNoData
			}
			res.Sources = append(res.Sources, model.Source{ID: model.SourceIDFor(model.Tool(d.ID), ""), Tool: model.Tool(d.ID), Kind: "none", Origin: model.OriginDefault, Status: st})
		}
		jobs = append(jobs, job{c: c, sources: usable})
	}

	// Register the sources first: checkpoints reference them.
	for _, j := range jobs {
		for _, src := range j.sources {
			if err := r.Catalog.UpsertSource(ctx, src, model.SourceStats{}); err != nil {
				log.Warn("cannot register a source", "source_id", src.ID, "error_class", errClass(err))
			}
		}
	}

	// 2. Writer.
	ch := make(chan item, 4*BatchSize)
	results := map[string]*counts{}
	writerDone := make(chan error, 1)
	go func() { writerDone <- r.write(ctx, snapshotID, ch, results) }()

	// 3. Collectors, one goroutine per brick.
	var wg sync.WaitGroup
	var mu sync.Mutex
	collectErr := map[string]error{}
	formats := map[string]string{}
	toolVersions := map[string]string{}
	for _, j := range jobs {
		wg.Go(func() {
			for _, src := range j.sources {
				if ctx.Err() != nil {
					return
				}
				sctx := ctx
				cps, err := r.Catalog.LoadCheckpoints(sctx, src.ID)
				var st model.SourceStats
				var sk *sink
				if err == nil {
					sk = &sink{ctx: sctx, ch: ch, src: src, table: table, formats: map[string]int64{}}
					st, err = safeCollect(sctx, j.c, src, cps, sk)
					st.Add(sk.extra)
				}
				mu.Lock()
				res.PerSource[src.ID] = st
				collectErr[src.ID] = err
				if sk != nil {
					formats[src.ID] = sk.format()
					toolVersions[src.ID] = sk.toolVersion()
				}
				mu.Unlock()
				if err != nil && !errors.Is(err, context.Canceled) {
					log.Warn("source collection failed", "tool", string(src.Tool), "source_id", src.ID, "error_class", errClass(err))
				}
			}
		})
	}
	wg.Wait()
	close(ch)
	werr := <-writerDone

	// 4. Status per source.
	status := model.SnapshotCompleted
	var errMsg string
	switch {
	case ctx.Err() != nil || errors.Is(werr, context.Canceled):
		status, errMsg = model.SnapshotCanceled, "canceled"
	case werr != nil:
		status, errMsg = model.SnapshotFailed, "catalog write failed: "+errClass(werr)
	}
	prev := map[string]catalog.SourceRow{}
	if rows, err := r.Catalog.Sources(context.WithoutCancel(ctx)); err == nil {
		for _, s := range rows {
			prev[s.ID] = s
		}
	}
	now := time.Now().UTC()
	for _, j := range jobs {
		for _, src := range j.sources {
			st := res.PerSource[src.ID]
			if c := results[src.ID]; c != nil {
				st.EventsNew, st.EventsUpdated, st.EventsDuplicate = c.new, c.updated, c.dup
			}
			res.PerSource[src.ID] = st
			src.LastSeenAt = now
			src.Status = r.statusOf(context.WithoutCancel(ctx), src, st, collectErr[src.ID], prev[src.ID])
			if f := formats[src.ID]; f != "" {
				src.FormatVersion = f
			}
			if v := toolVersions[src.ID]; v != "" {
				src.ToolVersion = v
			}
			res.Sources = append(res.Sources, src)
		}
	}
	for _, s := range res.Sources {
		if err := r.Catalog.UpsertSource(context.WithoutCancel(ctx), s, res.PerSource[s.ID]); err != nil && status == model.SnapshotCompleted {
			status, errMsg = model.SnapshotFailed, "catalog write failed: "+errClass(err)
		}
	}
	for _, st := range res.PerSource {
		res.EventsNew += st.EventsNew
		for k, v := range st.Skipped {
			if k != collectors.CountFallbackKey && k != collectors.CountReasoningUnverif {
				res.Skipped += v
			}
		}
	}
	res.Status, res.Error, res.Duration = status, errMsg, time.Since(start)
	if err := r.Catalog.FinishSnapshot(ctx, snapshotID, status, errMsg, res.PerSource); err != nil {
		log.Warn("cannot record the collection run", "error_class", errClass(err))
	}
	if status == model.SnapshotCompleted && r.Config.Retention > 0 {
		if n, err := r.Catalog.Prune(ctx, now.Add(-r.Config.Retention)); err == nil && n > 0 {
			log.Info("retention pruned old events", "events", n)
		}
	}
	r.observe(res)
	log.Info("collection finished", "status", string(status), "trigger", trigger, "events_new", res.EventsNew,
		"skipped", res.Skipped, "duration_ms", res.Duration.Milliseconds())
	if status == model.SnapshotFailed {
		return res, fmt.Errorf("%s", errMsg)
	}
	if status == model.SnapshotCanceled {
		return res, context.Canceled
	}
	return res, nil
}

// safeCollect protects the run against a panicking brick.
func safeCollect(ctx context.Context, c collectors.Collector, src model.Source, cps map[string]model.SourceFile, sk *sink) (st model.SourceStats, err error) {
	defer func() {
		if r := recover(); r != nil {
			st.Skip(collectors.SkipPanicRecovered)
			err = errors.New("collector panicked")
		}
	}()
	return c.Collect(ctx, src, collectors.Checkpoints(cps), sk)
}

func (r *Runner) sourceConfig(ts config.ToolSources) collectors.SourceConfig {
	cfg := collectors.SourceConfig{DefaultPaths: ts.DefaultPaths, Home: r.Home, Env: r.Env, GOOS: r.GOOS}
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	for _, p := range ts.Paths {
		cfg.Paths = append(cfg.Paths, collectors.PathSpec{Path: p, Origin: model.SourceOrigin(ts.PathsOrigin)})
	}
	return cfg
}

func (r *Runner) statusOf(ctx context.Context, src model.Source, st model.SourceStats, err error, prev catalog.SourceRow) model.SourceStatus {
	if err != nil && !errors.Is(err, context.Canceled) {
		return collectors.StatusFromError(err)
	}
	n, _ := r.Catalog.SourceEventCount(ctx, src.ID)
	if n > 0 {
		return model.SourceOK
	}
	if st.RecordsRead > 0 && st.Skipped[collectors.SkipUnknownFormat] == st.RecordsRead {
		return model.SourceUnsupportedFormat
	}
	if st.RecordsRead == 0 && prev.Status == model.SourceUnsupportedFormat {
		return prev.Status
	}
	return model.SourceInstalledNoData
}

func (r *Runner) write(ctx context.Context, snapshotID int64, ch <-chan item, results map[string]*counts) error {
	var b *catalog.Batch
	var err error
	flush := func() error {
		if b == nil {
			return nil
		}
		e := b.Commit(context.WithoutCancel(ctx))
		b = nil
		return e
	}
	drain := func() {
		for range ch {
		}
	}
	for it := range ch {
		if ctx.Err() != nil {
			if b != nil {
				b.Rollback()
			}
			drain()
			return context.Canceled
		}
		if b == nil {
			if b, err = r.Catalog.Begin(ctx, snapshotID); err != nil {
				drain()
				return err
			}
		}
		switch {
		case it.ev != nil:
			res, err := b.Upsert(ctx, *it.ev)
			if err != nil {
				b.Rollback()
				drain()
				return err
			}
			c := results[it.sourceID]
			if c == nil {
				c = &counts{}
				results[it.sourceID] = c
			}
			switch res {
			case catalog.ResultNew:
				c.new++
			case catalog.ResultUpdated:
				c.updated++
			default:
				c.dup++
			}
		case it.cp != nil:
			if err := b.SaveCheckpoint(ctx, *it.cp); err != nil {
				b.Rollback()
				drain()
				return err
			}
		}
		if b.Len() >= BatchSize {
			if err := flush(); err != nil {
				drain()
				return err
			}
		}
	}
	if ctx.Err() != nil {
		if b != nil {
			b.Rollback()
		}
		return context.Canceled
	}
	return flush()
}

type sink struct {
	ctx     context.Context
	ch      chan<- item
	src     model.Source
	table   *pricing.Table
	mu      sync.Mutex
	extra   model.SourceStats
	formats map[string]int64
	toolVer string
	verTime time.Time
}

// toolVersion returns the tool version written by the newest event.
func (s *sink) toolVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toolVer
}

// format returns the most common format label seen.
func (s *sink) format() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	best, n := "", int64(0)
	for f, c := range s.formats {
		if c > n || c == n && f > best {
			best, n = f, c
		}
	}
	return best
}

func (s *sink) Event(ev model.UsageEvent) error {
	if slices.Contains(UnsupportedProviders, strings.ToLower(ev.Provider)) {
		s.mu.Lock()
		s.extra.Skip(collectors.SkipUnsupportedProvide)
		s.mu.Unlock()
		return nil
	}
	ev.Origin.SourceID = s.src.ID
	if ev.ProjectID == "" {
		ev.ProjectID = model.ProjectIDFor(ev.ProjectPath)
	}
	s.table.Price(&ev)
	s.mu.Lock()
	if ev.Origin.FormatVersion != "" {
		s.formats[ev.Origin.FormatVersion]++
	}
	if ev.Origin.ToolVersion != "" && !ev.Timestamp.Before(s.verTime) {
		s.toolVer, s.verTime = ev.Origin.ToolVersion, ev.Timestamp
	}
	s.mu.Unlock()
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case s.ch <- item{ev: &ev, sourceID: s.src.ID}:
		return nil
	}
}

func (s *sink) Checkpoint(sf model.SourceFile) error {
	sf.SourceID = s.src.ID
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case s.ch <- item{cp: &sf, sourceID: s.src.ID}:
		return nil
	}
}

func errClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, catalog.ErrLocked):
		return "locked"
	}
	return fmt.Sprintf("%T", errors.Unwrap(err)) + ":" + firstWords(err.Error())
}

// firstWords keeps a short, path-free error description.
func firstWords(s string) string {
	if i := strings.IndexAny(s, "/\"'"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s[:min(len(s), 80)])
}

func (r *Runner) observe(res *Result) {
	m := r.Metrics
	if m == nil {
		return
	}
	m.Add("seetok_collect_runs_total", 1, res.Trigger, string(res.Status))
	m.Observe("seetok_collect_duration_seconds", res.Duration.Seconds())
	byTool := map[string]model.SourceStats{}
	for _, s := range res.Sources {
		st := byTool[string(s.Tool)]
		st.Add(res.PerSource[s.ID])
		byTool[string(s.Tool)] = st
	}
	for _, c := range registry.All() {
		id := c.Descriptor().ID
		st := byTool[id]
		m.Add("seetok_collect_records_total", float64(st.EventsNew), id, "new")
		m.Add("seetok_collect_records_total", float64(st.EventsUpdated), id, "updated")
		m.Add("seetok_collect_records_total", float64(st.EventsDuplicate), id, "duplicate")
		var skipped int64
		for reason, v := range st.Skipped {
			m.Add("seetok_collect_skipped_total", float64(v), id, reason)
			skipped += v
		}
		m.Add("seetok_collect_records_total", float64(skipped), id, "skipped")
		m.Add("seetok_source_bytes_read_total", float64(st.BytesRead), id)
		for _, s := range model.AllSourceStatuses {
			m.Set("seetok_source_status", 0, id, string(s))
		}
	}
	for _, s := range res.Sources {
		m.Set("seetok_source_status", 1, string(s.Tool), string(s.Status))
	}
}

// EnsurePriced reprices the catalog when the effective price table changed
// (new binary, refreshed prices, edited prices.yaml).
func EnsurePriced(ctx context.Context, cat *catalog.Catalog, table *pricing.Table, log *slog.Logger) error {
	cur, err := cat.Meta(ctx, "price_table_version")
	if err != nil || cur == table.Version {
		return err
	}
	n, err := cat.Reprice(ctx, table.Price)
	if err != nil {
		return err
	}
	if err := cat.RecordPriceTable(ctx, table.Version, nil); err != nil {
		return err
	}
	if log != nil && cur != "" {
		log.Info("events repriced", "component", "pricing", "price_table", table.Version, "events", n)
	}
	return nil
}
