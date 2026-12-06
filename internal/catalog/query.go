// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package catalog

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/aeciopires/seetok/internal/model"
)

// Filter restricts queries. Empty slices mean "all".
type Filter struct {
	From, To  time.Time // [From, To); zero = unbounded
	Tools     []string
	Providers []string
	Models    []string
	Projects  []string
	Sessions  []string
}

// Row is an aggregated (hourly) or event-level row.
type Row struct {
	Time      time.Time // UTC hour bucket, or event time for event-level rows
	Tool      string
	Provider  string
	Model     string
	ProjectID string
	SessionID string
	Events    int64
	Tokens    model.TokenTotals
	WebSearch int64
	CostPico  int64
	Unknown   int64
	Partial   int64
}

func (f Filter) where(tsCol string, tsScale int64) (string, []any) {
	var conds []string
	var args []any
	if !f.From.IsZero() {
		conds = append(conds, tsCol+" >= ?")
		args = append(args, f.From.UTC().UnixMilli()/tsScale)
	}
	if !f.To.IsZero() {
		conds = append(conds, tsCol+" < ?")
		args = append(args, ceilDiv(f.To.UTC().UnixMilli(), tsScale))
	}
	in := func(col string, vals []string) {
		if len(vals) == 0 {
			return
		}
		conds = append(conds, col+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")+")")
		for _, v := range vals {
			args = append(args, v)
		}
	}
	in("tool", f.Tools)
	in("provider", f.Providers)
	in("model", f.Models)
	in("project_id", f.Projects)
	in("session_id", f.Sessions)
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func ceilDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a > 0 {
		q++
	}
	return q
}

// Rollups returns hourly rows. withSession keeps the session dimension.
// Hour buckets are selected when they start inside [From, To) rounded to whole
// hours; callers needing exact boundaries use Events.
func (c *Catalog) Rollups(ctx context.Context, f Filter, withSession bool) ([]Row, error) {
	where, args := f.where("bucket_utc", 1000)
	sess := "''"
	group := "bucket_utc, tool, provider, model, project_id"
	if withSession {
		sess = "session_id"
		group += ", session_id"
	}
	q := `SELECT bucket_utc, tool, provider, model, project_id, ` + sess + `, SUM(events), SUM(input), SUM(output),
		SUM(cache_read), SUM(cache_write_5m), SUM(cache_write_1h), SUM(reasoning), SUM(web_search), SUM(cost_pico),
		SUM(cost_unknown_events), SUM(cost_partial_events) FROM rollup_hourly` + where + ` GROUP BY ` + group + ` ORDER BY bucket_utc`
	rows, err := c.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var b int64
		t := &r.Tokens
		if err := rows.Scan(&b, &r.Tool, &r.Provider, &r.Model, &r.ProjectID, &r.SessionID, &r.Events, &t.Input, &t.Output,
			&t.CacheRead, &t.CacheWrite5m, &t.CacheWrite1h, &t.Reasoning, &r.WebSearch, &r.CostPico, &r.Unknown, &r.Partial); err != nil {
			return nil, err
		}
		r.Time = time.Unix(b, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// Events returns event-level rows (used for timezones with non-whole-hour
// offsets and exact range boundaries).
func (c *Catalog) Events(ctx context.Context, f Filter) ([]Row, error) {
	where, args := f.where("ts", 1)
	q := `SELECT ts, tool, provider, model, project_id, session_id, input, output, cache_read, cache_write_5m,
		cache_write_1h, reasoning, rio, web_search, cost, price_status FROM events` + where + ` ORDER BY ts`
	rows, err := c.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var ts, in, outT, cr, c5, c1, rs, rio int64
		var cost sql.NullInt64
		var pst string
		if err := rows.Scan(&ts, &r.Tool, &r.Provider, &r.Model, &r.ProjectID, &r.SessionID, &in, &outT, &cr, &c5, &c1,
			&rs, &rio, &r.WebSearch, &cost, &pst); err != nil {
			return nil, err
		}
		tc := model.TokenCounts{Input: in, Output: outT, CacheRead: cr, CacheWrite5m: c5, CacheWrite1h: c1, Reasoning: rs, ReasoningInOutput: rio == 1}
		r.Time, r.Events, r.Tokens = time.UnixMilli(ts).UTC(), 1, tc.Totals()
		if cost.Valid {
			r.CostPico = cost.Int64
		}
		switch model.PriceStatus(pst) {
		case model.PriceUnknownModel:
			r.Unknown = 1
		case model.PricePartial:
			r.Partial = 1
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Sessions returns sessions matching the filter with their totals.
func (c *Catalog) Sessions(ctx context.Context, f Filter) ([]model.Session, error) {
	where, args := f.where("ts", 1)
	q := `SELECT session_id, tool, project_id, MIN(ts), MAX(ts), COUNT(*), SUM(sidechain),
		SUM(input), SUM(output + CASE WHEN rio=1 THEN 0 ELSE reasoning END), SUM(cache_read), SUM(cache_write_5m),
		SUM(cache_write_1h), SUM(reasoning), COALESCE(SUM(cost),0), SUM(cost IS NULL AND price_status != 'not_billable'),
		GROUP_CONCAT(DISTINCT model), MAX(ctx_peak)
		FROM events` + where + ` GROUP BY session_id ORDER BY MIN(ts) DESC`
	rows, err := c.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Session
	for rows.Next() {
		var s model.Session
		var tool, models string
		var start, end int64
		t := &s.Tokens
		if err := rows.Scan(&s.ID, &tool, &s.ProjectID, &start, &end, &s.Events, &s.Subagents, &t.Input, &t.Output,
			&t.CacheRead, &t.CacheWrite5m, &t.CacheWrite1h, &t.Reasoning, &s.CostPico, &s.Unpriced, &models, &s.ContextPeak); err != nil {
			return nil, err
		}
		s.Tool = model.Tool(tool)
		s.StartedAt, s.EndedAt = time.UnixMilli(start).UTC(), time.UnixMilli(end).UTC()
		s.Models = strings.Split(models, ",")
		out = append(out, s)
	}
	return out, rows.Err()
}

// Projects returns project id -> canonical path.
func (c *Catalog) Projects(ctx context.Context) (map[string]string, error) {
	rows, err := c.r.QueryContext(ctx, "SELECT id, path FROM projects")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// SourceRow is a stored source with its counters.
type SourceRow struct {
	model.Source
	LastStats  model.SourceStats `json:"last_stats"`
	TotalStats model.SourceStats `json:"total_stats"`
	Events     int64             `json:"events"`
}

// Sources returns every stored source.
func (c *Catalog) Sources(ctx context.Context) ([]SourceRow, error) {
	rows, err := c.r.QueryContext(ctx, `SELECT s.id, s.tool, s.kind, s.path, s.origin, s.status, s.format, s.tool_version,
		s.detail, s.last_seen, s.last_stats, s.total_stats, (SELECT COUNT(*) FROM event_origins o WHERE o.source_id = s.id)
		FROM sources s ORDER BY s.tool, s.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceRow
	for rows.Next() {
		var r SourceRow
		var tool, origin, status, ls, ts string
		var seen int64
		if err := rows.Scan(&r.ID, &tool, &r.Kind, &r.Path, &origin, &status, &r.FormatVersion, &r.ToolVersion,
			&r.Detail, &seen, &ls, &ts, &r.Events); err != nil {
			return nil, err
		}
		r.Tool, r.Origin, r.Status = model.Tool(tool), model.SourceOrigin(origin), model.SourceStatus(status)
		r.LastSeenAt = fromNanos(seen)
		_ = json.Unmarshal([]byte(ls), &r.LastStats)
		_ = json.Unmarshal([]byte(ts), &r.TotalStats)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SourceEventCount returns the number of events of a source.
func (c *Catalog) SourceEventCount(ctx context.Context, sourceID string) (int64, error) {
	var n int64
	err := c.reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM event_origins WHERE source_id=?", sourceID).Scan(&n)
	return n, err
}

// reader returns the writer connection when available so a writer sees its
// own committed data immediately; otherwise the reader pool.
func (c *Catalog) reader() *sql.DB {
	if c.w != nil {
		return c.w
	}
	return c.r
}

// LastSnapshot returns the newest run (nil when none).
func (c *Catalog) LastSnapshot(ctx context.Context, status ...model.SnapshotStatus) (*model.Snapshot, error) {
	q := "SELECT id, trigger, status, started_at, finished_at, error, per_source FROM snapshots"
	var args []any
	if len(status) > 0 {
		q += " WHERE status IN (" + strings.TrimSuffix(strings.Repeat("?,", len(status)), ",") + ")"
		for _, s := range status {
			args = append(args, string(s))
		}
	}
	q += " ORDER BY id DESC LIMIT 1"
	var s model.Snapshot
	var st string
	var started int64
	var finished sql.NullInt64
	var per string
	err := c.r.QueryRowContext(ctx, q, args...).Scan(&s.ID, &s.Trigger, &st, &started, &finished, &s.Error, &per)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Status, s.StartedAt = model.SnapshotStatus(st), time.UnixMilli(started).UTC()
	if finished.Valid {
		s.FinishedAt = new(time.UnixMilli(finished.Int64).UTC())
	}
	_ = json.Unmarshal([]byte(per), &s.PerSource)
	return &s, nil
}

// ModelRow is a model seen in the catalog.
type ModelRow struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Tool      string `json:"tool"`
	Events    int64  `json:"events"`
	Unknown   int64  `json:"unpriced_events"`
	Partial   int64  `json:"partial_events"`
	Billable  bool   `json:"billable"`
	FirstSeen int64  `json:"-"`
}

// Models returns every (provider, model, tool) seen.
func (c *Catalog) Models(ctx context.Context) ([]ModelRow, error) {
	rows, err := c.r.QueryContext(ctx, `SELECT provider, model, tool, COUNT(*), SUM(price_status='unknown_model'),
		SUM(price_status='partial'), SUM(price_status!='not_billable') FROM events GROUP BY provider, model, tool ORDER BY COUNT(*) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelRow
	for rows.Next() {
		var m ModelRow
		var billable int64
		if err := rows.Scan(&m.Provider, &m.Model, &m.Tool, &m.Events, &m.Unknown, &m.Partial, &billable); err != nil {
			return nil, err
		}
		m.Billable = billable > 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// Range returns the oldest and newest event times (zero when empty).
func (c *Catalog) Range(ctx context.Context) (time.Time, time.Time, error) {
	var lo, hi sql.NullInt64
	if err := c.r.QueryRowContext(ctx, "SELECT MIN(ts), MAX(ts) FROM events").Scan(&lo, &hi); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !lo.Valid {
		return time.Time{}, time.Time{}, nil
	}
	return time.UnixMilli(lo.Int64).UTC(), time.UnixMilli(hi.Int64).UTC(), nil
}
