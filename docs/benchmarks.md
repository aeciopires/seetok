# Benchmarks

<!-- TOC -->

- [Benchmarks](#benchmarks)
  - [Machine](#machine)
  - [Baseline (Phase 1 to 6)](#baseline-phase-1-to-6)
  - [Optimizations (Phase 10)](#optimizations-phase-10)
  - [How to run](#how-to-run)

<!-- TOC -->

No performance target was set before measuring (plan 8.1). Numbers are from `go test -bench` with one iteration on generated data shaped like Claude Code 2.1 transcripts.

## Machine

13th Gen Intel Core i7-13650HX (20 threads), Linux, NVMe SSD, Go 1.27.4, 2026-12-06.

## Baseline (Phase 1 to 6)

| Scenario | Volume | Result |
|----------|--------|--------|
| Claude Code first collection (`BenchmarkCollectClaude`) | 100 files, 100,000 assistant lines | 3.30 s, 30,262 events/s, 941 MB allocated |
| Incremental, no change (`BenchmarkCollectIncremental`) | same tree | 7.1 ms (one `stat` per file) |
| Queries: summary, day series, top projects (`BenchmarkQueries`) | 100,000 events | 4.0 ms |
| HTML export (`BenchmarkExportHTML`) | 100,000 events | 234 ms |
| Real data (maintainer's machine) | 9,335 events from 133 transcript files and a Cursor database | 0.45 s first run, 7 ms incremental |

## Optimizations (Phase 10)

The CPU profile of the first collection showed the catalog upsert as the hot path (a `SELECT` plus two `INSERT`s per event, 47% of CPU), then JSON decoding (11%) and pricing (6.5%).

| Change | Before | After |
|--------|--------|-------|
| Upsert tries `INSERT ... ON CONFLICT DO NOTHING` first and compares only on conflict | 3.30 s, 30,262 events/s, 941 MB, 18.5 M allocs | 2.49 s, 40,209 events/s, 566 MB, 9.7 M allocs |

Price lookups were left as they are: a date-sensitive cache was not worth the risk for 6% of CPU.

| Scenario | Volume | Result (after the change) |
|----------|--------|---------------------------|
| `BenchmarkLargeCollect` (`make bench-large`) | 1,000 files, 1,000,000 assistant lines | 33.2 s, 30,153 events/s, 5.6 GB allocated in total over the run |

Throughput drops from 40k to 30k events/s as the catalog grows (larger B-trees). Memory in use stays bounded by the write batch (1,000 events) and the 64 MiB line cap; the allocation figure is cumulative, not peak memory.

## How to run

```bash
make bench         # baseline scenarios
make bench-large   # 1,000 files, 1M lines (SEETOK_BENCH_LARGE=1)
```

Record new results here with the machine description.
