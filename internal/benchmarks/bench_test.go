// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package benchmarks

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aeciopires/seetok/internal/aggregate"
	"github.com/aeciopires/seetok/internal/catalog"
	_ "github.com/aeciopires/seetok/internal/collectors/all"
	"github.com/aeciopires/seetok/internal/generator"
	"github.com/aeciopires/seetok/internal/testutil"
)

// genTree writes files × lines assistant lines shaped like Claude Code 2.1.
func genTree(b *testing.B, root string, files, lines int) {
	b.Helper()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for f := range files {
		dir := filepath.Join(root, fmt.Sprintf("-p-%d", f%50))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		fh, err := os.Create(filepath.Join(dir, fmt.Sprintf("%08d-0000-4000-8000-000000000000.jsonl", f)))
		if err != nil {
			b.Fatal(err)
		}
		w := bufio.NewWriterSize(fh, 1<<20)
		for l := range lines {
			ts := base.Add(time.Duration(f*lines+l) * time.Minute).Format(time.RFC3339Nano)
			fmt.Fprintf(w, `{"type":"assistant","timestamp":%q,"sessionId":"s%d","cwd":"/w/p%d","version":"2.1.332","requestId":"r%d-%d","message":{"id":"m%d-%d","model":"claude-opus-5-5","content":[{"type":"text","text":"%0200d"}],"usage":{"input_tokens":3,"output_tokens":120,"cache_creation_input_tokens":40,"cache_read_input_tokens":9000,"cache_creation":{"ephemeral_5m_input_tokens":40,"ephemeral_1h_input_tokens":0},"service_tier":"standard"}}}`+"\n",
				ts, f, f%50, f, l, f, l, 0)
		}
		w.Flush()
		fh.Close()
	}
}

func env(b *testing.B, files, lines int) *testutil.Env {
	src := b.TempDir()
	genTree(b, filepath.Join(src, "projects"), files, lines)
	return testutil.NewEnv(b, testutil.Sources{"claude-code": {Dir: src}})
}

func benchCollect(b *testing.B, files, lines int) {
	e := env(b, files, lines)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		e.Catalog.Close()
		os.RemoveAll(e.DataDir)
		e.Open(b)
		b.StartTimer()
		res := e.Collect(b)
		if res.EventsNew != int64(files*lines) {
			b.Fatalf("events %d", res.EventsNew)
		}
	}
	b.ReportMetric(float64(files*lines)/b.Elapsed().Seconds()*float64(b.N), "events/s")
}

func BenchmarkCollectClaude(b *testing.B) { benchCollect(b, 100, 1000) }

func BenchmarkCollectIncremental(b *testing.B) {
	e := env(b, 100, 1000)
	e.Collect(b)
	b.ResetTimer()
	for b.Loop() {
		e.Collect(b)
	}
}

func BenchmarkQueries(b *testing.B) {
	e := env(b, 100, 1000)
	e.Collect(b)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		rows, _ := e.Catalog.Rollups(ctx, catalog.Filter{}, false)
		aggregate.Summarize(rows)
		aggregate.Series(rows, aggregate.Day, time.UTC, time.Monday, "model")
		aggregate.Breakdown(rows, "project")
	}
}

func BenchmarkExportHTML(b *testing.B) {
	e := env(b, 100, 1000)
	e.Collect(b)
	b.ResetTimer()
	for b.Loop() {
		p, err := generator.Build(context.Background(), e.Catalog, generator.Options{Timezone: time.UTC, Prices: e.Table, Mode: "export", ProjectNames: "hash"})
		if err != nil {
			b.Fatal(err)
		}
		_ = generator.WriteHTML(nopWriter{}, p)
	}
}

func BenchmarkLargeCollect(b *testing.B) {
	if os.Getenv("SEETOK_BENCH_LARGE") == "" {
		b.Skip("set SEETOK_BENCH_LARGE=1")
	}
	benchCollect(b, 1000, 1000) // 1,000 files, 1M assistant lines
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }
