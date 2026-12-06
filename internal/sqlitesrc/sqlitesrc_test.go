// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package sqlitesrc

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mkdb(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "src.db")
	db, err := sql.Open("sqlite", "file:"+p+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE t(a TEXT); INSERT INTO t VALUES ('x');"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() }) // keep the -wal alive like a running tool
	return p
}

func TestSnapshotQueryAllowList(t *testing.T) {
	src := mkdb(t)
	root := t.TempDir()
	st, err := State(src)
	if err != nil || st.Size == 0 {
		t.Fatal(st, err)
	}
	s, err := Open(context.Background(), src, Options{SnapshotRoot: root, Allowed: []string{"SELECT a FROM t"}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.Query(context.Background(), "SELECT a FROM t")
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for rows.Next() {
		n++
	}
	rows.Close()
	if n != 1 {
		t.Fatalf("rows %d (WAL content not copied?)", n)
	}
	if _, err := s.Query(context.Background(), "SELECT * FROM t"); !errors.Is(err, ErrStatementNotAllowed) {
		t.Fatalf("got %v", err)
	}
	tables, _ := s.Tables(context.Background())
	cols, _ := s.Columns(context.Background(), "t")
	if len(tables) != 1 || len(cols) != 1 || len(s.Statements()) != 1 {
		t.Fatal(tables, cols, s.Statements())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal("snapshot not deleted")
	}
	after, _ := State(src)
	if after != st {
		t.Fatal("source changed")
	}
}

func TestSnapshotErrors(t *testing.T) {
	root := t.TempDir()
	if _, err := Open(context.Background(), filepath.Join(root, "missing.db"), Options{SnapshotRoot: root}); err == nil {
		t.Fatal("missing source")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, mkdb(t), Options{SnapshotRoot: root}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal("leftovers after a failed open")
	}
}

func TestCleanupStale(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "snap-old")
	os.Mkdir(old, 0o700)
	past := time.Now().Add(-2 * time.Hour)
	os.Chtimes(old, past, past)
	os.Mkdir(filepath.Join(root, "snap-new"), 0o700)
	CleanupStale(root, time.Hour)
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != "snap-new" {
		t.Fatal(entries)
	}
	CleanupStale(filepath.Join(root, "missing"), time.Hour)
}

func TestSnapshotRootNotUsable(t *testing.T) {
	src := mkdb(t)
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	if _, err := Open(context.Background(), src, Options{SnapshotRoot: filepath.Join(file, "sub")}); err == nil {
		t.Fatal("snapshot root under a file")
	}
	if _, err := State(filepath.Join(t.TempDir(), "none.db")); err == nil {
		t.Fatal("state of a missing db")
	}
}
