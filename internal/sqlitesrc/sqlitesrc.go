// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package sqlitesrc reads AI tools' SQLite databases without ever touching
// them (decision D6): <db> and <db>-wal are copied with O_RDONLY into a private
// snapshot directory, checked for consistency, queried through a fixed
// statement allow-list and deleted afterwards.
package sqlitesrc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/aeciopires/seetok/internal/sourcefs"

	_ "modernc.org/sqlite" // CGO-free SQLite driver
)

// ErrStatementNotAllowed is returned for any statement outside the allow-list.
var ErrStatementNotAllowed = errors.New("statement not in the allow-list")

// ErrInconsistent is returned when the source kept changing during the copy.
var ErrInconsistent = errors.New("source changed during snapshot copy")

// SnapshotRoot is the private directory for source snapshots; the CLI sets
// it to <data dir>/snapshots.
var SnapshotRoot = filepath.Join(os.TempDir(), fmt.Sprintf("seetok-%d", os.Getuid()), "snapshots")

// FileState is the (inode, size, mtime) of the db and its -wal.
type FileState struct {
	Inode    uint64
	Size     int64
	MTime    time.Time
	WALSize  int64
	WALMTime time.Time
}

// State stats a database and its -wal without opening them.
func State(db string) (FileState, error) {
	st, err := sourcefs.StatPath(db)
	if err != nil {
		return FileState{}, err
	}
	state := FileState{Inode: st.Inode, Size: st.Size, MTime: st.ModTime}
	if w, err := sourcefs.StatPath(db + "-wal"); err == nil {
		state.WALSize, state.WALMTime = w.Size, w.ModTime
	}
	return state, nil
}

// Snapshot is a private, consistent copy of a source database.
type Snapshot struct {
	dir string
	db  *sql.DB
	al  *allow
}

// Options for Open.
type Options struct {
	SnapshotRoot string   // <data dir>/snapshots
	Allowed      []string // exact statements allowed on this snapshot
	Retries      int      // default 3
}

// Open copies src (and src-wal) into a new directory under SnapshotRoot and
// opens the copy. The caller must Close it, which deletes the copy.
func Open(ctx context.Context, src string, o Options) (*Snapshot, error) {
	if o.Retries == 0 {
		o.Retries = 3
	}
	if err := os.MkdirAll(o.SnapshotRoot, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(o.SnapshotRoot, "snap-")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	dst := filepath.Join(dir, "db.sqlite")
	var lastErr error
	for range o.Retries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lastErr = copyConsistent(src, dst)
		if lastErr == nil {
			break
		}
		if !errors.Is(lastErr, ErrInconsistent) {
			return nil, lastErr
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	db, err := sql.Open("sqlite", "file:"+dst+"?_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	ok = true
	return &Snapshot{dir: dir, db: db, al: &allow{set: slices.Clone(o.Allowed)}}, nil
}

func copyConsistent(src, dst string) error {
	before, err := State(src)
	if err != nil {
		return err
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	os.Remove(dst + "-wal")
	if _, err := os.Stat(src + "-wal"); err == nil {
		if err := copyFile(src+"-wal", dst+"-wal"); err != nil {
			return err
		}
	}
	after, err := State(src)
	if err != nil {
		return err
	}
	if before != after {
		return ErrInconsistent
	}
	return nil
}

func copyFile(src, dst string) error {
	in, _, err := sourcefs.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Close closes and deletes the snapshot.
func (s *Snapshot) Close() error {
	err := s.db.Close()
	return errors.Join(err, os.RemoveAll(s.dir))
}

var (
	obsMu    sync.Mutex
	observer func(stmt string)
)

// SetQueryObserver installs a hook called with every statement executed on a
// source snapshot (tests assert the exact allow-list). It returns a restore
// function.
func SetQueryObserver(fn func(stmt string)) func() {
	obsMu.Lock()
	prev := observer
	observer = fn
	obsMu.Unlock()
	return func() {
		obsMu.Lock()
		observer = prev
		obsMu.Unlock()
	}
}

// Query runs an allow-listed statement.
func (s *Snapshot) Query(ctx context.Context, stmt string, args ...any) (*sql.Rows, error) {
	if err := s.al.check(stmt); err != nil {
		return nil, err
	}
	obsMu.Lock()
	if observer != nil {
		observer(stmt)
	}
	obsMu.Unlock()
	return s.db.QueryContext(ctx, stmt, args...)
}

// Statements returns every statement executed (tests).
func (s *Snapshot) Statements() []string { return s.al.executed() }

// Tables lists the table names (schema introspection is always allowed).
func (s *Snapshot) Tables(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Columns lists the columns of a table (PRAGMA table_info).
func (s *Snapshot) Columns(ctx context.Context, table string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

type allow struct {
	mu   sync.Mutex
	set  []string
	runs []string
}

func (a *allow) check(stmt string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.set, stmt) {
		return fmt.Errorf("%w: %.60q", ErrStatementNotAllowed, stmt)
	}
	a.runs = append(a.runs, stmt)
	return nil
}

func (a *allow) executed() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.runs)
}

// CleanupStale removes snapshot directories older than maxAge (leftovers of a
// crash), run at startup.
func CleanupStale(root string, maxAge time.Duration) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !e.IsDir() {
			continue
		}
		if time.Since(info.ModTime()) > maxAge {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}
