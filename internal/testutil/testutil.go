// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

// Package testutil builds isolated environments from the committed fixtures:
// a fake home with the AI tools' files, a data directory, the fixture price
// table and a pipeline runner. Used by tests only.
package testutil

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/catalog"
	"github.com/aeciopires/seetok/internal/collectors/registry"
	"github.com/aeciopires/seetok/internal/config"
	"github.com/aeciopires/seetok/internal/pipeline"
	"github.com/aeciopires/seetok/internal/pricing"
	"github.com/aeciopires/seetok/internal/sqlitesrc"

	_ "modernc.org/sqlite"
)

// Root returns the repository root.
func Root() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// Testdata returns a path under testdata/.
func Testdata(parts ...string) string {
	return filepath.Join(append([]string{Root(), "testdata"}, parts...)...)
}

// CopyTree copies a directory, turning every *.sql file into a SQLite file
// next to it (opencode.sql -> opencode.db, state.sql -> state.vscdb).
func CopyTree(t testing.TB, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if strings.HasSuffix(p, ".sql") {
			name := strings.TrimSuffix(target, ".sql")
			if filepath.Base(name) == "state" {
				name += ".vscdb"
			} else {
				name += ".db"
			}
			return BuildSQLite(p, name)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
	if err != nil {
		t.Fatalf("copy %s: %v", src, err)
	}
}

// BuildSQLite creates a SQLite database from a SQL script (WAL mode, like the
// real tools, so -wal files exist).
func BuildSQLite(script, dbPath string) error {
	body, err := os.ReadFile(script)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(context.Background(), string(body))
	return err
}

// FileState is what TreeState records per file.
type FileState struct {
	SHA256 string
	MTime  time.Time
	Mode   fs.FileMode
	Size   int64
}

// TreeState hashes every file of a tree (content, mtime, mode), including
// SQLite -wal/-shm files, to prove sources are never modified.
func TreeState(t testing.TB, root string) map[string]FileState {
	t.Helper()
	out := map[string]FileState{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		rel, _ := filepath.Rel(root, p)
		out[rel] = FileState{SHA256: hex.EncodeToString(sum[:]), MTime: info.ModTime(), Mode: info.Mode(), Size: info.Size()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Env is an isolated environment.
type Env struct {
	Home, DataDir, CatalogPath string
	Config                     *config.Config
	Catalog                    *catalog.Catalog
	Runner                     *pipeline.Runner
	Table                      *pricing.Table
	Log                        *slog.Logger
	LogBuf                     *strings.Builder
}

// Fixture is a fixture directory and the paths inside it passed to the
// collector (empty = the directory itself).
type Fixture struct {
	Dir   string
	Paths []string
}

// Sources maps a tool id to its fixture, copied into the fake home and passed
// as custom paths (default paths are disabled).
type Sources map[string]Fixture

// NewEnv copies fixtures into a fake home and opens a catalog.
func NewEnv(t testing.TB, srcs Sources) *Env {
	t.Helper()
	base := t.TempDir()
	e := &Env{Home: filepath.Join(base, "home"), DataDir: filepath.Join(base, "data")}
	e.CatalogPath = filepath.Join(e.DataDir, "catalog.db")
	if err := os.MkdirAll(e.Home, 0o755); err != nil {
		t.Fatal(err)
	}
	flags := config.Flags{DataDir: &e.DataDir, NoDefaultPaths: new(true), ToolPaths: map[string][]string{}}
	for id, fx := range srcs {
		dst := filepath.Join(e.Home, "src-"+id)
		CopyTree(t, fx.Dir, dst)
		if len(fx.Paths) == 0 {
			flags.ToolPaths[id] = []string{dst}
		}
		for _, p := range fx.Paths {
			flags.ToolPaths[id] = append(flags.ToolPaths[id], filepath.Join(dst, p))
		}
	}
	cfg, err := config.Load(flags, func(k string) string {
		if k == "TZ" {
			return "UTC"
		}
		return ""
	}, registry.Refs())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Timezone, cfg.TimezoneName = time.UTC, "UTC"
	cfg.ParseWorkers = 4
	e.Config = cfg
	e.Table = FixtureTable(t)
	e.LogBuf = &strings.Builder{}
	e.Log = slog.New(slog.NewJSONHandler(&syncWriter{b: e.LogBuf}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sqlitesrc.SnapshotRoot = filepath.Join(e.DataDir, "snapshots")
	e.Open(t)
	return e
}

type syncWriter struct {
	mu sync.Mutex
	b  *strings.Builder
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// Open (re)opens the catalog read-write and builds the runner.
func (e *Env) Open(t testing.TB) {
	t.Helper()
	if err := os.MkdirAll(e.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Open(context.Background(), e.CatalogPath, catalog.ReadWrite)
	if err != nil {
		t.Fatal(err)
	}
	e.Catalog = cat
	e.Runner = &pipeline.Runner{Catalog: cat, Config: e.Config, Prices: func() *pricing.Table { return e.Table },
		Log: e.Log, Home: e.Home, Env: func(string) string { return "" }, GOOS: runtime.GOOS}
	t.Cleanup(func() { _ = cat.Close() })
}

// Collect runs one collection and fails the test on error.
func (e *Env) Collect(t testing.TB) *pipeline.Result {
	t.Helper()
	res, err := e.Runner.Run(context.Background(), "cli")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	return res
}

// SourceDir returns the copied fixture directory of a tool.
func (e *Env) SourceDir(id string) string { return filepath.Join(e.Home, "src-"+id) }

// FixtureTable loads testdata/prices/fixture.yaml as the only layer.
func FixtureTable(t testing.TB) *pricing.Table {
	t.Helper()
	data, err := os.ReadFile(Testdata("prices", "fixture.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f, entries, err := pricing.ParseFile(data, pricing.LayerEmbedded)
	if err != nil {
		t.Fatal(err)
	}
	return pricing.NewTable(f.Version, map[string][]pricing.Entry{pricing.LayerEmbedded: entries},
		[]pricing.LayerInfo{{Name: pricing.LayerEmbedded, Source: "fixture", Entries: len(entries)}})
}

// AllSources returns fixtures for every 1.0.0 brick.
func AllSources() Sources {
	return Sources{
		"claude-code": {Dir: Testdata("claude", "2.1")},
		"opencode":    {Dir: Testdata("opencode"), Paths: []string{"sqlite-message", "sqlite-session-message", "sqlite-2.4.5", "legacy"}},
		"cursor":      {Dir: Testdata("cursor")},
	}
}

// Day formats a UTC day.
func Day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// Must fails on error.
func Must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
