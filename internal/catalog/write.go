// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package catalog

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/aeciopires/seetok/internal/model"
)

// UpsertResult tells what happened to one event.
type UpsertResult int

// Upsert results.
const (
	ResultNew UpsertResult = iota
	ResultUpdated
	ResultDuplicate
)

type rollupKey struct {
	bucket                                      int64
	tool, provider, model, projectID, sessionID string
}

type rollupDelta struct {
	events, input, output, cacheRead, cw5, cw1h, reasoning, webSearch, cost, unknown, partial int64
}

func eventDelta(ev *model.UsageEvent, sign int64) (rollupKey, rollupDelta) {
	k := rollupKey{
		bucket: ev.Timestamp.UTC().Truncate(time.Hour).Unix(),
		tool:   string(ev.Tool), provider: ev.Provider, model: ev.Model,
		projectID: ev.ProjectID, sessionID: ev.SessionID,
	}
	t := ev.Tokens.Totals()
	d := rollupDelta{
		events: sign, input: sign * t.Input, output: sign * t.Output, cacheRead: sign * t.CacheRead,
		cw5: sign * t.CacheWrite5m, cw1h: sign * t.CacheWrite1h, reasoning: sign * t.Reasoning,
		webSearch: sign * ev.ServerTools.WebSearch,
	}
	if ev.CostPicoUSD != nil {
		d.cost = sign * *ev.CostPicoUSD
	}
	switch ev.PriceStatus {
	case model.PriceUnknownModel:
		d.unknown = sign
	case model.PricePartial:
		d.partial = sign
	}
	return k, d
}

func (d *rollupDelta) add(o rollupDelta) {
	d.events += o.events
	d.input += o.input
	d.output += o.output
	d.cacheRead += o.cacheRead
	d.cw5 += o.cw5
	d.cw1h += o.cw1h
	d.reasoning += o.reasoning
	d.webSearch += o.webSearch
	d.cost += o.cost
	d.unknown += o.unknown
	d.partial += o.partial
}

// Batch is one write transaction: events, checkpoints and rollup deltas
// commit together, so a checkpoint never advances past uncommitted data.
type Batch struct {
	c                                               *Catalog
	tx                                              *sql.Tx
	snapshot                                        int64
	deltas                                          map[rollupKey]*rollupDelta
	projects                                        map[string]bool
	sel, ins, upd, insOrigin, updOrigin, insProject *sql.Stmt
	n                                               int
}

// Begin starts a write batch for a collection run.
func (c *Catalog) Begin(ctx context.Context, snapshotID int64) (*Batch, error) {
	if c.w == nil {
		return nil, ErrReadOnlyWrite
	}
	tx, err := c.w.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	b := &Batch{c: c, tx: tx, snapshot: snapshotID, deltas: map[rollupKey]*rollupDelta{}, projects: map[string]bool{}}
	prep := func(dst **sql.Stmt, q string) {
		if err != nil {
			return
		}
		*dst, err = tx.PrepareContext(ctx, q)
	}
	prep(&b.sel, `SELECT `+eventCols+` FROM events WHERE key=?`)
	prep(&b.ins, `INSERT INTO events(`+eventCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(key) DO NOTHING`)
	prep(&b.upd, `UPDATE events SET tool=?, provider=?, model=?, model_raw=?, project_id=?, session_id=?, ts=?,
		input=?, output=?, cache_read=?, cache_write_5m=?, cache_write_1h=?, reasoning=?, rio=?, ttl_known=?,
		web_search=?, web_fetch=?, tier=?, speed=?, geo=?, sidechain=?, ctx_peak=?, cost=?, rcost=?, price_status=?, ptv=?
		WHERE key=?`)
	prep(&b.insOrigin, `INSERT INTO event_origins(key, source_id, file_id, offset, row_ref, format, tool_version, snapshot_id, collected_at)
		VALUES(?,?,?,?,?,?,?,?,?)`)
	prep(&b.updOrigin, `UPDATE event_origins SET source_id=?, file_id=?, offset=?, row_ref=?, format=?, tool_version=?, snapshot_id=?, collected_at=? WHERE key=?`)
	prep(&b.insProject, `INSERT INTO projects(id, path) VALUES(?, ?) ON CONFLICT(id) DO NOTHING`)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return b, nil
}

// Len is the number of events written in this batch.
func (b *Batch) Len() int { return b.n }

// Upsert applies the idempotent upsert rule (plan 6.2).
func (b *Batch) Upsert(ctx context.Context, ev model.UsageEvent) (UpsertResult, error) {
	ev.Timestamp = ev.Timestamp.UTC()
	if ev.ProjectID == "" {
		ev.ProjectID = model.ProjectIDFor(ev.ProjectPath)
	}
	if ev.ProjectPath != "" && !b.projects[ev.ProjectID] {
		if _, err := b.insProject.ExecContext(ctx, ev.ProjectID, ev.ProjectPath); err != nil {
			return 0, err
		}
		b.projects[ev.ProjectID] = true
	}
	// Most events are new: try the insert first and compare only on conflict.
	res, err := b.ins.ExecContext(ctx, eventArgs(&ev)...)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if _, err := b.insOrigin.ExecContext(ctx, originArgs(&ev, b.snapshot)...); err != nil {
			return 0, err
		}
		b.addDelta(&ev, 1)
		b.n++
		return ResultNew, nil
	}
	old, err := scanEvent(b.sel.QueryRowContext(ctx, ev.Key))
	if err != nil {
		return 0, err
	}
	if !ev.Tokens.MoreCompleteThan(old.Tokens) {
		return ResultDuplicate, nil
	}
	args := slices.Concat(eventArgs(&ev)[1:], []any{ev.Key})
	if _, err := b.upd.ExecContext(ctx, args...); err != nil {
		return 0, err
	}
	oa := originArgs(&ev, b.snapshot)
	if _, err := b.updOrigin.ExecContext(ctx, slices.Concat(oa[1:], []any{ev.Key})...); err != nil {
		return 0, err
	}
	b.addDelta(&old, -1)
	b.addDelta(&ev, 1)
	b.n++
	return ResultUpdated, nil
}

func (b *Batch) addDelta(ev *model.UsageEvent, sign int64) {
	k, d := eventDelta(ev, sign)
	cur, ok := b.deltas[k]
	if !ok {
		cur = &rollupDelta{}
		b.deltas[k] = cur
	}
	cur.add(d)
}

// SaveCheckpoint stores a file checkpoint in the same transaction.
func (b *Batch) SaveCheckpoint(ctx context.Context, sf model.SourceFile) error {
	hw, err := json.Marshal(sf.HighWater)
	if err != nil {
		return err
	}
	if sf.HighWater == nil {
		hw = []byte("{}")
	}
	_, err = b.tx.ExecContext(ctx, `INSERT INTO source_files(id, source_id, rel_path, device, inode, size, mtime, offset, head_hash, wal_size, wal_mtime, high_water)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET source_id=excluded.source_id, rel_path=excluded.rel_path, device=excluded.device,
		inode=excluded.inode, size=excluded.size, mtime=excluded.mtime, offset=excluded.offset, head_hash=excluded.head_hash,
		wal_size=excluded.wal_size, wal_mtime=excluded.wal_mtime, high_water=excluded.high_water`,
		sf.ID, sf.SourceID, sf.RelPath, int64(sf.Device), int64(sf.Inode), sf.Size, nanos(sf.ModTime), sf.Offset,
		sf.HeadHash, sf.WALSize, nanos(sf.WALMTime), string(hw))
	return err
}

// Commit applies the rollup deltas and commits.
func (b *Batch) Commit(ctx context.Context) error {
	if err := applyDeltas(ctx, b.tx, b.deltas); err != nil {
		_ = b.tx.Rollback()
		return err
	}
	return b.tx.Commit()
}

// Rollback discards the batch.
func (b *Batch) Rollback() { _ = b.tx.Rollback() }

func applyDeltas(ctx context.Context, tx *sql.Tx, deltas map[rollupKey]*rollupDelta) error {
	if len(deltas) == 0 {
		return nil
	}
	st, err := tx.PrepareContext(ctx, `INSERT INTO rollup_hourly(bucket_utc, tool, provider, model, project_id, session_id,
		events, input, output, cache_read, cache_write_5m, cache_write_1h, reasoning, web_search, cost_pico, cost_unknown_events, cost_partial_events)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(bucket_utc, tool, provider, model, project_id, session_id) DO UPDATE SET
		events=events+excluded.events, input=input+excluded.input, output=output+excluded.output,
		cache_read=cache_read+excluded.cache_read, cache_write_5m=cache_write_5m+excluded.cache_write_5m,
		cache_write_1h=cache_write_1h+excluded.cache_write_1h, reasoning=reasoning+excluded.reasoning,
		web_search=web_search+excluded.web_search, cost_pico=cost_pico+excluded.cost_pico,
		cost_unknown_events=cost_unknown_events+excluded.cost_unknown_events,
		cost_partial_events=cost_partial_events+excluded.cost_partial_events`)
	if err != nil {
		return err
	}
	defer st.Close()
	for k, d := range deltas {
		if _, err := st.ExecContext(ctx, k.bucket, k.tool, k.provider, k.model, k.projectID, k.sessionID,
			d.events, d.input, d.output, d.cacheRead, d.cw5, d.cw1h, d.reasoning, d.webSearch, d.cost, d.unknown, d.partial); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM rollup_hourly WHERE events <= 0")
	return err
}

const eventCols = `key, tool, provider, model, model_raw, project_id, session_id, ts, input, output, cache_read,
	cache_write_5m, cache_write_1h, reasoning, rio, ttl_known, web_search, web_fetch, tier, speed, geo, sidechain,
	ctx_peak, cost, rcost, price_status, ptv`

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func nullable(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nanos(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromNanos(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

func eventArgs(ev *model.UsageEvent) []any {
	t := ev.Tokens
	return []any{ev.Key, string(ev.Tool), ev.Provider, ev.Model, ev.ModelRaw, ev.ProjectID, ev.SessionID,
		ev.Timestamp.UnixMilli(), t.Input, t.Output, t.CacheRead, t.CacheWrite5m, t.CacheWrite1h, t.Reasoning,
		b2i(t.ReasoningInOutput), b2i(t.CacheWriteTTLKnown), ev.ServerTools.WebSearch, ev.ServerTools.WebFetch,
		ev.ServiceTier, ev.Speed, ev.Geo, b2i(ev.Sidechain), ev.ContextPeak,
		nullable(ev.CostPicoUSD), nullable(ev.ReportedCostPicoUSD), string(ev.PriceStatus), ev.PriceTableVersion}
}

func originArgs(ev *model.UsageEvent, snapshot int64) []any {
	o := ev.Origin
	return []any{ev.Key, o.SourceID, o.FileID, o.Offset, o.RowRef, o.FormatVersion, o.ToolVersion, snapshot,
		time.Now().UTC().UnixMilli()}
}

type scanner interface{ Scan(dest ...any) error }

func scanEvent(s scanner) (model.UsageEvent, error) {
	var ev model.UsageEvent
	var tool, pst string
	var ts, rio, ttl, side int64
	var cost, rcost sql.NullInt64
	t := &ev.Tokens
	err := s.Scan(&ev.Key, &tool, &ev.Provider, &ev.Model, &ev.ModelRaw, &ev.ProjectID, &ev.SessionID, &ts,
		&t.Input, &t.Output, &t.CacheRead, &t.CacheWrite5m, &t.CacheWrite1h, &t.Reasoning, &rio, &ttl,
		&ev.ServerTools.WebSearch, &ev.ServerTools.WebFetch, &ev.ServiceTier, &ev.Speed, &ev.Geo, &side,
		&ev.ContextPeak, &cost, &rcost, &pst, &ev.PriceTableVersion)
	if err != nil {
		return ev, err
	}
	ev.Tool, ev.PriceStatus = model.Tool(tool), model.PriceStatus(pst)
	ev.Timestamp = time.UnixMilli(ts).UTC()
	t.ReasoningInOutput, t.CacheWriteTTLKnown, ev.Sidechain = rio == 1, ttl == 1, side == 1
	if cost.Valid {
		ev.CostPicoUSD = new(cost.Int64)
	}
	if rcost.Valid {
		ev.ReportedCostPicoUSD = new(rcost.Int64)
	}
	return ev, nil
}

// LoadCheckpoints returns the checkpoints of a source by file id.
func (c *Catalog) LoadCheckpoints(ctx context.Context, sourceID string) (map[string]model.SourceFile, error) {
	rows, err := c.r.QueryContext(ctx, `SELECT id, source_id, rel_path, device, inode, size, mtime, offset, head_hash,
		wal_size, wal_mtime, high_water FROM source_files WHERE source_id=?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.SourceFile{}
	for rows.Next() {
		var sf model.SourceFile
		var dev, ino, mt, wmt int64
		var hw string
		if err := rows.Scan(&sf.ID, &sf.SourceID, &sf.RelPath, &dev, &ino, &sf.Size, &mt, &sf.Offset, &sf.HeadHash,
			&sf.WALSize, &wmt, &hw); err != nil {
			return nil, err
		}
		sf.Device, sf.Inode = uint64(dev), uint64(ino)
		sf.ModTime, sf.WALMTime = fromNanos(mt), fromNanos(wmt)
		_ = json.Unmarshal([]byte(hw), &sf.HighWater)
		out[sf.ID] = sf
	}
	return out, rows.Err()
}

// UpsertSource stores a source with the stats of the last run and the
// accumulated stats.
func (c *Catalog) UpsertSource(ctx context.Context, s model.Source, run model.SourceStats) error {
	if c.w == nil {
		return ErrReadOnlyWrite
	}
	var total model.SourceStats
	var raw string
	err := c.w.QueryRowContext(ctx, "SELECT total_stats FROM sources WHERE id=?", s.ID).Scan(&raw)
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &total)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	total.Add(run)
	lr, err := json.Marshal(run)
	if err != nil {
		return err
	}
	tr, err := json.Marshal(total)
	if err != nil {
		return err
	}
	_, err = c.w.ExecContext(ctx, `INSERT INTO sources(id, tool, kind, path, origin, status, format, tool_version, detail, last_seen, last_stats, total_stats)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET tool=excluded.tool, kind=excluded.kind, path=excluded.path, origin=excluded.origin,
		status=excluded.status, format=CASE WHEN excluded.format='' THEN sources.format ELSE excluded.format END,
		tool_version=CASE WHEN excluded.tool_version='' THEN sources.tool_version ELSE excluded.tool_version END,
		detail=excluded.detail, last_seen=excluded.last_seen, last_stats=excluded.last_stats, total_stats=excluded.total_stats`,
		s.ID, string(s.Tool), s.Kind, s.Path, string(s.Origin), string(s.Status), s.FormatVersion, s.ToolVersion, s.Detail,
		nanos(s.LastSeenAt), string(lr), string(tr))
	return err
}

// StartSnapshot records a new collection run.
func (c *Catalog) StartSnapshot(ctx context.Context, trigger string) (int64, error) {
	if c.w == nil {
		return 0, ErrReadOnlyWrite
	}
	res, err := c.w.ExecContext(ctx, "INSERT INTO snapshots(trigger, status, started_at) VALUES(?, 'running', ?)",
		trigger, time.Now().UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishSnapshot closes a run and keeps the newest 1,000 runs.
func (c *Catalog) FinishSnapshot(ctx context.Context, id int64, status model.SnapshotStatus, errMsg string, per map[string]model.SourceStats) error {
	ps, err := json.Marshal(per)
	if err != nil {
		return err
	}
	// Use a fresh context: a canceled run must still be recorded.
	ctx = context.WithoutCancel(ctx)
	if _, err := c.w.ExecContext(ctx, "UPDATE snapshots SET status=?, finished_at=?, error=?, per_source=? WHERE id=?",
		string(status), time.Now().UTC().UnixMilli(), errMsg, string(ps), id); err != nil {
		return err
	}
	_, err = c.w.ExecContext(ctx, "DELETE FROM snapshots WHERE id NOT IN (SELECT id FROM snapshots ORDER BY id DESC LIMIT 1000)")
	return err
}

// MarkCrashedRuns marks runs left "running" by a crash as failed.
func (c *Catalog) MarkCrashedRuns(ctx context.Context) (int64, error) {
	res, err := c.w.ExecContext(ctx, "UPDATE snapshots SET status='failed', error='interrupted', finished_at=? WHERE status='running'",
		time.Now().UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RecordPriceTable stores the effective price table version.
func (c *Catalog) RecordPriceTable(ctx context.Context, version string, layers []byte) error {
	if c.w == nil {
		return ErrReadOnlyWrite
	}
	_, err := c.w.ExecContext(ctx, `INSERT INTO price_tables(version, layers, applied_at) VALUES(?,?,?)
		ON CONFLICT(version) DO UPDATE SET layers=excluded.layers, applied_at=excluded.applied_at`,
		version, string(layers), time.Now().UTC().UnixMilli())
	if err != nil {
		return err
	}
	return c.SetMeta(ctx, "price_table_version", version)
}
