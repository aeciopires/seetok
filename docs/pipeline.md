# Processing pipeline

<!-- TOC -->

- [Processing pipeline](#processing-pipeline)
  - [Stages](#stages)
  - [Incremental collection](#incremental-collection)
  - [Idempotency](#idempotency)
  - [Concurrency and cancellation](#concurrency-and-cancellation)
  - [Periods and timezones](#periods-and-timezones)

<!-- TOC -->

## Stages

```mermaid
flowchart LR
  P[Path resolution] --> S[Source probe]
  S --> K{Changed since the checkpoint?}
  K -->|no| SKIP[one stat, nothing read]
  K -->|yes| R[Parse allow-listed fields]
  R --> N[Normalize to UsageEvent]
  N --> T[Price]
  T --> W[(Batched upsert + checkpoint)]
  W --> RU[Hourly rollups]
```

1. **Discovery** resolves default and custom paths, checks types and ownership, and never opens content.
2. **Parsing** decodes only allow-listed fields and counts every skipped record by reason (`malformed_json`, `missing_usage`, `unknown_format`, `synthetic`, `unsupported_provider`, ...).
3. **Pricing** fills the estimated cost, the price status and the price table version.
4. **Catalog** upserts events in transactions of 1,000 together with the checkpoints, so a checkpoint never moves past data that was not committed.
5. **Aggregation** updates hourly UTC rollups in the same transaction.

## Incremental collection

- A JSONL file keeps (device, inode, size, mtime, byte offset of the last complete line, SHA-256 of its first 4 KiB). An unchanged file costs one `stat`. A grown file is read from the offset. A rotated, rewritten or truncated file is read again from the start (idempotency makes that safe).
- A final line without a newline is not consumed: the tool may still be writing it.
- A SQLite source keeps (inode, size, mtime) of the database and its `-wal`. When they change, seetok copies both into a private snapshot directory, checks they did not change during the copy, queries the copy and deletes it.

## Idempotency

Every event has a key `sha256(tool | natural id)`. Claude Code uses `message.id` plus `requestId` (streaming writes several lines for one response); OpenCode uses the message id (shared by its stores); Cursor uses composer and bubble ids. When a key already exists, the stored event is replaced only if the new one is "more complete" (greater or equal on every token count, greater on one). Collecting the same data any number of times, in any order, through any number of paths, gives the same catalog.

## Concurrency and cancellation

- One goroutine per brick; Claude Code files are parsed by `--parse-workers` (default `min(8, CPUs)`).
- One writer goroutine owns the catalog connection; readers use a separate pool (WAL).
- `Ctrl+C` cancels the run: the current batch is rolled back, earlier batches stay, the run is recorded as `canceled`.
- A second writer fails fast (`flock` on `catalog.db.write.lock`).

## Periods and timezones

Rollups are hourly UTC buckets. Days, weeks and months in your timezone are built from them; daylight-saving days have 23 or 25 hours and are tested. Timezones with half-hour or quarter-hour offsets (for example `Asia/Kolkata`, `Asia/Kathmandu`) use event-level queries instead.
