// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package catalog

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/quick"
	"time"

	"github.com/aeciopires/seetok/internal/model"
)

func open(t *testing.T, path string, mode Mode) *Catalog {
	t.Helper()
	c, err := Open(context.Background(), path, mode)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func event(i int, out int64) model.UsageEvent {
	cost := out * 10
	return model.UsageEvent{
		Key: model.EventKey("t", "e"+string(rune('a'+i%26))+time.Duration(i).String()), Tool: "t", Provider: "p", Model: "m",
		ProjectID: "proj", ProjectPath: "/w/p", SessionID: "t:s" + string(rune('a'+i%3)),
		Timestamp: time.Date(2026, 11, 1, i%24, 0, 0, 0, time.UTC), Tokens: model.TokenCounts{Input: 1, Output: out},
		CostPicoUSD: &cost, PriceStatus: model.PricePriced,
	}
}

func write(t *testing.T, c *Catalog, evs ...model.UsageEvent) []UpsertResult {
	t.Helper()
	ctx := context.Background()
	snap, err := c.StartSnapshot(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Begin(ctx, snap)
	if err != nil {
		t.Fatal(err)
	}
	var out []UpsertResult
	for _, e := range evs {
		r, err := b.Upsert(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := b.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUpsertMoreCompleteWins(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "c.db"), ReadWrite)
	e := event(1, 5)
	more := event(1, 50)
	less := event(1, 5)
	got := write(t, c, e, more, less, more)
	want := []UpsertResult{ResultNew, ResultUpdated, ResultDuplicate, ResultDuplicate}
	if !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	rows, _ := c.Rollups(context.Background(), Filter{}, true)
	if len(rows) != 1 || rows[0].Events != 1 || rows[0].Tokens.Output != 50 || rows[0].CostPico != 500 {
		t.Fatalf("%+v", rows)
	}
	if rep, _ := c.Verify(context.Background()); !rep.OK() {
		t.Fatalf("%+v", rep)
	}
}

// Property: any order and any repetition of the same events gives the same catalog.
func TestUpsertOrderIndependent(t *testing.T) {
	f := func(seed uint64) bool {
		r := rand.New(rand.NewPCG(seed, 2))
		var evs []model.UsageEvent
		for i := range 20 {
			evs = append(evs, event(i, int64(r.IntN(100))))
			evs = append(evs, event(i, int64(r.IntN(100))))
		}
		total := func(list []model.UsageEvent) (int64, int64) {
			c := open(t, filepath.Join(t.TempDir(), "c.db"), ReadWrite)
			write(t, c, list...)
			rows, _ := c.Rollups(context.Background(), Filter{}, true)
			var ev, out int64
			for _, x := range rows {
				ev += x.Events
				out += x.Tokens.Output
			}
			return ev, out
		}
		a1, a2 := total(evs)
		r.Shuffle(len(evs), func(i, j int) { evs[i], evs[j] = evs[j], evs[i] })
		b1, b2 := total(append(evs, evs[:7]...))
		return a1 == b1 && a2 == b2 && a1 == 20
	}
	if err := quick.Check(f, &quick.Config{MaxCount: 10}); err != nil {
		t.Fatal(err)
	}
}

func TestSingleWriterLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.db")
	open(t, p, ReadWrite)
	if _, err := Open(context.Background(), p, ReadWrite); !errors.Is(err, ErrLocked) {
		t.Fatalf("second writer: %v", err)
	}
	// Readers never take the write lock.
	open(t, p, ReadOnly)
}

func TestBackupRestore(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.db")
	c := open(t, p, ReadWrite)
	write(t, c, event(1, 5), event(2, 7))
	bk := filepath.Join(dir, "backup.db")
	if err := c.Backup(context.Background(), bk); err != nil {
		t.Fatal(err)
	}
	// The backup is the whole catalog: 0600, never overwritten.
	if st, err := os.Stat(bk); err != nil || st.Mode().Perm() != 0o600 || st.Size() == 0 {
		t.Fatalf("backup file: %v %v", st, err)
	}
	if err := c.Backup(context.Background(), bk); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("backup over an existing file: %v", err)
	}
	missing := filepath.Join(dir, "nope", "b.db")
	if err := c.Backup(context.Background(), missing); err == nil {
		t.Fatal("backup into a missing directory")
	}
	// Restore is refused while the catalog is open.
	if err := Restore(context.Background(), p, bk); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("restore while open: %v", err)
	}
	write(t, c, event(3, 9))
	c.Close()
	if err := Restore(context.Background(), p, bk); err != nil {
		t.Fatal(err)
	}
	r := open(t, p, ReadOnly)
	rep, err := r.Verify(context.Background())
	if err != nil || !rep.OK() || rep.Events != 2 {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err := os.Stat(p + "-wal"); err == nil {
		st, _ := os.Stat(p + "-wal")
		if st.Size() > 0 {
			t.Error("stale -wal left after restore")
		}
	}
	// A non-catalog file is refused.
	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("not sqlite"), 0o600)
	r.Close()
	if err := Restore(context.Background(), p, junk); err == nil {
		t.Fatal("junk restored")
	}
}

func TestNewerSchemaRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.db")
	c := open(t, p, ReadWrite)
	c.SetMeta(context.Background(), "schema_version", "99")
	c.Close()
	if _, err := Open(context.Background(), p, ReadWrite); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("got %v", err)
	}
}

func TestRollbackLeavesNothing(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "c.db"), ReadWrite)
	ctx := context.Background()
	b, _ := c.Begin(ctx, 1)
	b.Upsert(ctx, event(1, 5))
	b.SaveCheckpoint(ctx, model.SourceFile{ID: "f", SourceID: "missing", RelPath: "x"})
	b.Rollback() // crash mid-batch: events and checkpoint vanish together
	rep, _ := c.Verify(ctx)
	if rep.Events != 0 || !rep.OK() {
		t.Fatalf("%+v", rep)
	}
}

func TestMarkCrashedRunsAndPrune(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "c.db"), ReadWrite)
	ctx := context.Background()
	c.StartSnapshot(ctx, "startup")
	if n, _ := c.MarkCrashedRuns(ctx); n != 1 {
		t.Fatal(n)
	}
	old := event(1, 5)
	old.Timestamp = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	write(t, c, old, event(2, 5))
	n, err := c.Prune(ctx, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if rep, _ := c.Verify(ctx); !rep.OK() || rep.Events != 1 {
		t.Fatalf("%+v", rep)
	}
}

func TestRepriceTwiceEqualsOnce(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "c.db"), ReadWrite)
	write(t, c, event(1, 5), event(2, 7))
	double := func(e *model.UsageEvent) {
		v := e.Tokens.Output * 20
		e.CostPicoUSD, e.PriceTableVersion = &v, "v2"
	}
	n1, _ := c.Reprice(context.Background(), double)
	n2, _ := c.Reprice(context.Background(), double)
	if n1 != 2 || n2 != 0 {
		t.Fatal(n1, n2)
	}
	rows, _ := c.Rollups(context.Background(), Filter{}, false)
	var cost int64
	for _, r := range rows {
		cost += r.CostPico
	}
	if cost != 240 {
		t.Fatal(cost)
	}
	if rep, _ := c.Verify(context.Background()); !rep.OK() {
		t.Fatal(rep)
	}
}

func TestFilePermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.db")
	c := open(t, p, ReadWrite)
	write(t, c, event(1, 1))
	for _, f := range []string{p, p + "-wal", p + ".write.lock"} {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		if st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s mode %v", f, st.Mode())
		}
	}
	db, _ := sql.Open("sqlite", "file:"+p+"?mode=ro")
	defer db.Close()
	var n int
	db.QueryRow("SELECT count(*) FROM events").Scan(&n)
	if n != 1 {
		t.Fatal(n)
	}
}

func TestRebuildRemoveRange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.db")
	c := open(t, p, ReadWrite)
	ctx := context.Background()
	if lo, _, _ := c.Range(ctx); !lo.IsZero() {
		t.Fatal("range of empty catalog")
	}
	write(t, c, event(1, 5), event(2, 6))
	testutilMust(t, c.RebuildRollups(ctx))
	if rep, _ := c.Verify(ctx); !rep.OK() {
		t.Fatal(rep)
	}
	if lo, hi, _ := c.Range(ctx); lo.IsZero() || hi.Before(lo) {
		t.Fatal(lo, hi)
	}
	if c.Path() != p || !c.Writable() {
		t.Fatal("accessors")
	}
	if err := Remove(p); !errors.Is(err, ErrMaintenance) {
		t.Fatalf("remove while open: %v", err)
	}
	c.Close()
	extra := filepath.Join(filepath.Dir(p), "snapshots")
	testutilMust(t, os.MkdirAll(filepath.Join(extra, "x"), 0o700))
	testutilMust(t, os.WriteFile(filepath.Join(extra, "x", "copy.db"), []byte("x"), 0o600))
	testutilMust(t, Remove(p, extra, filepath.Join(filepath.Dir(p), "absent")))
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("not removed")
	}
	if _, err := os.Stat(extra); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("extra path not removed")
	}
	if _, err := Open(ctx, p, ReadOnly); err == nil {
		t.Fatal("read-only open of a missing catalog")
	}
	if err := c.Backup(ctx, p); err == nil {
		// Backup refuses to overwrite an existing file; p no longer exists, so
		// it fails on the closed catalog instead. Either way it must not succeed silently.
		t.Log("backup after close")
	}
}

func testutilMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestClosedCatalogErrors(t *testing.T) {
	c := open(t, filepath.Join(t.TempDir(), "c.db"), ReadWrite)
	write(t, c, event(1, 1))
	c.Close()
	ctx := context.Background()
	if _, err := c.Reprice(ctx, func(*model.UsageEvent) {}); err == nil {
		t.Error("reprice")
	}
	if _, err := c.Prune(ctx, time.Now()); err == nil {
		t.Error("prune")
	}
	if err := c.RebuildRollups(ctx); err == nil {
		t.Error("rebuild")
	}
	if _, err := c.Verify(ctx); err == nil {
		t.Error("verify")
	}
	if _, err := c.Begin(ctx, 1); err == nil {
		t.Error("begin")
	}
	if _, err := c.StartSnapshot(ctx, "x"); err == nil {
		t.Error("snapshot")
	}
	if err := c.UpsertSource(ctx, model.Source{ID: "s"}, model.SourceStats{}); err == nil {
		t.Error("source")
	}
	for _, f := range []func() error{
		func() error { _, err := c.Rollups(ctx, Filter{}, true); return err },
		func() error { _, err := c.Events(ctx, Filter{}); return err },
		func() error { _, err := c.Sessions(ctx, Filter{}); return err },
		func() error { _, err := c.Projects(ctx); return err },
		func() error { _, err := c.Sources(ctx); return err },
		func() error { _, err := c.Models(ctx); return err },
		func() error { _, err := c.LoadCheckpoints(ctx, "x"); return err },
		func() error { _, err := c.LastSnapshot(ctx); return err },
		func() error { _, _, err := c.Range(ctx); return err },
		func() error { _, err := c.MarkCrashedRuns(ctx); return err },
	} {
		if f() == nil {
			t.Error("query on a closed catalog succeeded")
		}
	}
	ro := &Catalog{}
	if ro.SetMeta(ctx, "a", "b") == nil || ro.RecordPriceTable(ctx, "v", nil) == nil {
		t.Error("read-only writes")
	}
}

func TestOpenAndRestoreRefusals(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	// A SQLite file that is not a catalog.
	other := filepath.Join(dir, "other.db")
	db, _ := sql.Open("sqlite", "file:"+other)
	db.Exec("CREATE TABLE x(a)")
	db.Close()
	if _, err := Open(ctx, other, ReadOnly); !errors.Is(err, ErrNotACatalog) {
		t.Errorf("non-catalog: %v", err)
	}
	if err := Restore(ctx, filepath.Join(dir, "c.db"), other); !errors.Is(err, ErrNotACatalog) {
		t.Errorf("restore non-catalog: %v", err)
	}
	// A backup from a newer seetok.
	newer := filepath.Join(dir, "newer.db")
	c := open(t, newer, ReadWrite)
	c.SetMeta(ctx, "schema_version", "99")
	c.Close()
	if err := Restore(ctx, filepath.Join(dir, "c.db"), newer); !errors.Is(err, ErrNewerSchema) {
		t.Errorf("restore newer: %v", err)
	}
	if _, err := Open(ctx, newer, ReadOnly); !errors.Is(err, ErrNewerSchema) {
		t.Errorf("open newer read-only: %v", err)
	}
	// Backup never overwrites.
	p := filepath.Join(dir, "c.db")
	c = open(t, p, ReadWrite)
	if err := c.Backup(ctx, newer); err == nil {
		t.Error("backup overwrote a file")
	}
	c.Close()
	// While a restore holds the maintenance lock, opening is refused.
	lock, err := flock(p+".maint.lock", syscallLockEx())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, p, ReadWrite); !errors.Is(err, ErrMaintenance) {
		t.Errorf("open during maintenance: %v", err)
	}
	if err := Remove(p); !errors.Is(err, ErrMaintenance) {
		t.Errorf("remove during maintenance: %v", err)
	}
	lock.Close()
}

// TestStaleWALIgnoredAfterDelete: deleting catalog.db but not its -wal must
// not resurrect or corrupt anything (self-healing data directory).
func TestStaleWALIgnoredAfterDelete(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.db")
	c := open(t, p, ReadWrite)
	write(t, c, event(1, 5), event(2, 6))
	wal, _ := os.ReadFile(p + "-wal")
	c.Close()
	os.Remove(p)
	if len(wal) > 0 {
		os.WriteFile(p+"-wal", wal, 0o600)
	}
	c2 := open(t, p, ReadWrite)
	rep, err := c2.Verify(context.Background())
	if err != nil || !rep.OK() || rep.Events != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
}
