// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/aeciopires/seetok/internal/model"
)

const rollupSelectSQL = `SELECT (ts / 3600000) * 3600, tool, provider, model, project_id, session_id, COUNT(*), SUM(input),
	SUM(output + CASE WHEN rio=1 THEN 0 ELSE reasoning END), SUM(cache_read), SUM(cache_write_5m), SUM(cache_write_1h),
	SUM(reasoning), SUM(web_search), COALESCE(SUM(cost), 0), SUM(price_status='unknown_model'), SUM(price_status='partial')
	FROM events GROUP BY 1, 2, 3, 4, 5, 6`

const rebuildRollupsSQL = `INSERT INTO rollup_hourly(bucket_utc, tool, provider, model, project_id, session_id, events, input,
	output, cache_read, cache_write_5m, cache_write_1h, reasoning, web_search, cost_pico, cost_unknown_events, cost_partial_events) ` + rollupSelectSQL

// RebuildRollups recomputes every rollup from events.
func (c *Catalog) RebuildRollups(ctx context.Context) error {
	if c.w == nil {
		return ErrReadOnlyWrite
	}
	tx, err := c.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := rebuildRollupsTx(ctx, tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func rebuildRollupsTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM rollup_hourly"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, rebuildRollupsSQL)
	return err
}

// Reprice recomputes the cost of every event with fn and rebuilds rollups,
// in one transaction. It returns the number of events whose cost changed.
func (c *Catalog) Reprice(ctx context.Context, fn func(*model.UsageEvent)) (int64, error) {
	if c.w == nil {
		return 0, ErrReadOnlyWrite
	}
	tx, err := c.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, "SELECT "+eventCols+" FROM events")
	if err != nil {
		return 0, err
	}
	var events []model.UsageEvent
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		events = append(events, ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	upd, err := tx.PrepareContext(ctx, "UPDATE events SET cost=?, price_status=?, ptv=? WHERE key=?")
	if err != nil {
		return 0, err
	}
	defer upd.Close()
	var changed int64
	for i := range events {
		ev := &events[i]
		before := costKey(ev)
		fn(ev)
		if costKey(ev) == before {
			continue
		}
		if _, err := upd.ExecContext(ctx, nullable(ev.CostPicoUSD), string(ev.PriceStatus), ev.PriceTableVersion, ev.Key); err != nil {
			return 0, err
		}
		changed++
	}
	if changed > 0 {
		if err := rebuildRollupsTx(ctx, tx); err != nil {
			return 0, err
		}
	}
	return changed, tx.Commit()
}

func costKey(ev *model.UsageEvent) string {
	c := "nil"
	if ev.CostPicoUSD != nil {
		c = fmt.Sprint(*ev.CostPicoUSD)
	}
	return c + "|" + string(ev.PriceStatus) + "|" + ev.PriceTableVersion
}

// Prune deletes events older than cutoff and rebuilds rollups. It returns the
// number of deleted events.
func (c *Catalog) Prune(ctx context.Context, cutoff time.Time) (int64, error) {
	if c.w == nil {
		return 0, ErrReadOnlyWrite
	}
	tx, err := c.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, "DELETE FROM events WHERE ts < ?", cutoff.UTC().UnixMilli())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		if err := rebuildRollupsTx(ctx, tx); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}

// VerifyReport is the result of catalog verify.
type VerifyReport struct {
	Integrity       string `json:"integrity"`
	ForeignKeyIssue int    `json:"foreign_key_issues"`
	SchemaVersion   int    `json:"schema_version"`
	RollupMismatch  int    `json:"rollup_mismatches"`
	Events          int64  `json:"events"`
}

// OK reports whether every check passed.
func (r VerifyReport) OK() bool {
	return r.Integrity == "ok" && r.ForeignKeyIssue == 0 && r.SchemaVersion == SchemaVersion && r.RollupMismatch == 0
}

// Verify runs integrity, foreign key, schema and rollup consistency checks.
func (c *Catalog) Verify(ctx context.Context) (VerifyReport, error) {
	var r VerifyReport
	db := c.reader()
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&r.Integrity); err != nil {
		return r, err
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return r, err
	}
	for rows.Next() {
		r.ForeignKeyIssue++
	}
	rows.Close()
	if r.SchemaVersion, err = c.schemaVersion(ctx, db); err != nil {
		return r, err
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events").Scan(&r.Events); err != nil {
		return r, err
	}
	recompute := rollupSelectSQL
	q := `SELECT COUNT(*) FROM (
		SELECT * FROM (` + recompute + `) EXCEPT SELECT * FROM rollup_hourly
		UNION ALL
		SELECT * FROM rollup_hourly EXCEPT SELECT * FROM (` + recompute + `))`
	if err := db.QueryRowContext(ctx, q).Scan(&r.RollupMismatch); err != nil {
		return r, err
	}
	return r, nil
}

// Backup writes a consistent online copy with VACUUM INTO.
func (c *Catalog) Backup(ctx context.Context, out string) error {
	// Create the file 0600 first (VACUUM INTO accepts an empty file), so the
	// copy of the catalog is never readable by others, not even briefly.
	fh, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists", out)
		}
		return err
	}
	if err := fh.Close(); err != nil {
		return err
	}
	if err := c.backupInto(ctx, out); err != nil {
		_ = os.Remove(out)
		return err
	}
	return os.Chmod(out, 0o600)
}

func (c *Catalog) backupInto(ctx context.Context, out string) error {
	// A dedicated connection: VACUUM INTO works on mode=ro databases but not
	// under the readers' query_only pragma.
	db, err := sql.Open("sqlite", "file:"+c.path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", out)
	return err
}

// Restore replaces the catalog at path with the backup at from. It is refused
// while another process has the catalog open (exclusive maintenance lock).
func Restore(ctx context.Context, path, from string) error {
	if err := restoreLocked(ctx, path, from); err != nil {
		return err
	}
	// Reopen and check, after the exclusive lock is released.
	c, err := Open(ctx, path, ReadOnly)
	if err != nil {
		return fmt.Errorf("restored catalog does not open: %w", err)
	}
	return c.Close()
}

func restoreLocked(ctx context.Context, path, from string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := flock(path+".maint.lock", syscall.LOCK_EX)
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrMaintenance
		}
		return err
	}
	defer func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}()
	// Validate the backup.
	src, err := sql.Open("sqlite", "file:"+from+"?mode=ro")
	if err != nil {
		return err
	}
	var integrity string
	err = src.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity)
	var v int
	if err == nil {
		v, err = (&Catalog{}).schemaVersion(ctx, src)
	}
	src.Close()
	if err != nil {
		return fmt.Errorf("backup is not readable: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("backup integrity check: %s", integrity)
	}
	if v == 0 {
		return ErrNotACatalog
	}
	if v > SchemaVersion {
		return ErrNewerSchema
	}
	// Copy to a temp file in the catalog dir, fsync, then rename atomically.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	in, err := os.Open(from)
	if err != nil {
		tmp.Close()
		return err
	}
	_, err = io.Copy(tmp, in)
	in.Close()
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// Remove stale -wal/-shm of the old catalog so they are never applied.
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// Remove deletes a catalog and its side files (catalog rebuild, catalog
// delete) and, under the same exclusive maintenance lock, the extra paths
// given (files or directories, such as the snapshot directory). It is refused
// while another process has the catalog open.
func Remove(path string, extra ...string) error {
	lock, err := flock(path+".maint.lock", syscall.LOCK_EX)
	if err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrMaintenance
		}
		return err
	}
	defer func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}()
	var errs []error
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, p := range extra {
		if err := os.RemoveAll(p); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
