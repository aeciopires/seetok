// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package catalog is seetok's own SQLite store (plan 7.9): events, sources and
// checkpoints, collection runs, hourly rollups. One writer process at a time.
package catalog

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	_ "modernc.org/sqlite" // CGO-free SQLite driver
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// SchemaVersion is the newest schema this binary knows.
const SchemaVersion = 1

// Errors.
var (
	ErrLocked        = errors.New("another seetok process is writing this catalog")
	ErrMaintenance   = errors.New("the catalog is open by another seetok process")
	ErrNewerSchema   = errors.New("the catalog was created by a newer seetok")
	ErrNotACatalog   = errors.New("not a seetok catalog")
	ErrReadOnlyWrite = errors.New("catalog opened read-only")
)

// Mode selects read-write (single writer) or read-only access.
type Mode int

// Modes.
const (
	ReadWrite Mode = iota
	ReadOnly
)

// Catalog is an open catalog.
type Catalog struct {
	path      string
	mode      Mode
	w         *sql.DB // single writer connection (nil when read-only)
	r         *sql.DB // reader pool
	writeLock *os.File
	maintLock *os.File
}

// Path returns the catalog file path.
func (c *Catalog) Path() string { return c.path }

// Writable reports whether the catalog was opened read-write.
func (c *Catalog) Writable() bool { return c.mode == ReadWrite }

func dsn(path string, ro bool) string {
	q := []string{
		"_pragma=busy_timeout(5000)",
		"_pragma=foreign_keys(1)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=temp_store(MEMORY)",
	}
	if ro {
		q = append(q, "mode=ro", "_pragma=query_only(1)")
	} else {
		q = append(q, "_pragma=journal_mode(WAL)")
	}
	return "file:" + path + "?" + strings.Join(q, "&")
}

func flock(path string, how int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Open opens (and, read-write, creates and migrates) a catalog.
func Open(ctx context.Context, path string, mode Mode) (*Catalog, error) {
	c := &Catalog{path: path, mode: mode}
	dir := filepath.Dir(path)
	var err error
	if c.maintLock, err = flock(path+".maint.lock", syscall.LOCK_SH); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrMaintenance
		}
		return nil, err
	}
	fail := func(e error) (*Catalog, error) {
		c.Close()
		return nil, e
	}
	if mode == ReadWrite {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fail(err)
		}
		if c.writeLock, err = flock(path+".write.lock", syscall.LOCK_EX); err != nil {
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return fail(ErrLocked)
			}
			return fail(err)
		}
		// Self-healing: a catalog deleted while its -wal/-shm survived must not
		// replay those frames into the new file.
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(path + "-wal")
			_ = os.Remove(path + "-shm")
		}
		// Create the file with 0600 so SQLite's -wal/-shm inherit it.
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return fail(err)
		}
		f.Close()
		if c.w, err = sql.Open("sqlite", dsn(path, false)); err != nil {
			return fail(err)
		}
		c.w.SetMaxOpenConns(1)
		if err := c.migrate(ctx); err != nil {
			return fail(err)
		}
	} else if _, err := os.Stat(path); err != nil {
		return fail(err)
	}
	if c.r, err = sql.Open("sqlite", dsn(path, mode == ReadOnly)); err != nil {
		return fail(err)
	}
	c.r.SetMaxOpenConns(8)
	if mode == ReadOnly {
		v, err := c.schemaVersion(ctx, c.r)
		if err != nil {
			return fail(err)
		}
		if v > SchemaVersion {
			return fail(ErrNewerSchema)
		}
		if v == 0 {
			return fail(ErrNotACatalog)
		}
	}
	return c, nil
}

// Close releases connections and locks.
func (c *Catalog) Close() error {
	var errs []error
	if c.r != nil {
		errs = append(errs, c.r.Close())
	}
	if c.w != nil {
		errs = append(errs, c.w.Close())
	}
	for _, f := range []*os.File{c.writeLock, c.maintLock} {
		if f != nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			errs = append(errs, f.Close())
		}
	}
	return errors.Join(errs...)
}

func (c *Catalog) schemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='meta'").Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNotACatalog, err)
	}
	if n == 0 {
		return 0, nil
	}
	var v string
	err = db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='schema_version'").Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(v)
}

func (c *Catalog) migrate(ctx context.Context) error {
	v, err := c.schemaVersion(ctx, c.w)
	if err != nil {
		return err
	}
	if v > SchemaVersion {
		return fmt.Errorf("%w (schema %d, this binary knows %d)", ErrNewerSchema, v, SchemaVersion)
	}
	names, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		n, err := strconv.Atoi(strings.SplitN(filepath.Base(name), "_", 2)[0])
		if err != nil {
			return fmt.Errorf("bad migration name %s", name)
		}
		if n <= v {
			continue
		}
		body, err := migrationsFS.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := c.w.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO meta(key, value) VALUES('schema_version', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
			strconv.Itoa(n)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Meta returns a meta value ("" when absent).
func (c *Catalog) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := c.r.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta stores a meta value.
func (c *Catalog) SetMeta(ctx context.Context, key, value string) error {
	if c.w == nil {
		return ErrReadOnlyWrite
	}
	_, err := c.w.ExecContext(ctx,
		"INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}
