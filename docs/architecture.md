# Architecture

<!-- TOC -->

- [Architecture](#architecture)
  - [Overview](#overview)
  - [Packages](#packages)
  - [Modular architecture](#modular-architecture)
  - [Operating modes](#operating-modes)
  - [Design decisions](#design-decisions)

<!-- TOC -->

## Overview

seetok is a single Go binary. The web UI, the price table and the SQL migrations are embedded with `go:embed`; there is no download at startup.

```mermaid
flowchart TB
  subgraph Sources[AI tools' files, read-only]
    CC[Claude Code JSONL]
    OC[OpenCode SQLite / JSON]
    CU[Cursor state.vscdb]
  end
  subgraph seetok
    COL[Collector bricks] --> PIPE[Pipeline: pricing, single writer]
    PIPE --> CAT[(Catalog SQLite)]
    CAT --> AGG[Aggregation]
    AGG --> SRV[HTTP server and API]
    AGG --> GEN[Static HTML / JSON export]
    NET[netclient allow-list] --> PRICES[Published price table and PTAX]
    NET -.->|only seetok update| REL[GitHub Releases]
    PRICES --> PIPE
  end
  CC --> COL
  OC --> COL
  CU --> COL
  SRV --> BR[Browser]
  GEN --> FILE[seetok.html]
```

## Packages

| Package | Role |
|---------|------|
| `cmd/seetok` | entry point |
| `internal/cli` | cobra commands, default run, app wiring |
| `internal/config` | flags > env > `seetok.yaml` > defaults |
| `internal/model` | normalized types (`UsageEvent`, `Session`, `Source`...), money helpers |
| `internal/collectors` | brick contract, skip reasons, path helpers |
| `internal/collectors/<id>` | one brick per harness |
| `internal/collectors/registry`, `all` | brick registration and the import list |
| `internal/sourcefs` | read-only file access, JSONL reader, checkpoints |
| `internal/sqlitesrc` | private snapshot copies of SQLite sources, statement allow-list |
| `internal/pipeline` | one collection run: discovery, collectors, pricing, batched writer |
| `internal/catalog` | seetok's SQLite store, migrations, locks, rollups, maintenance |
| `internal/pricing` | price table, layers, resolver, cost formula, download of the published table (30-day cache) |
| `tools/pricefetch` | dev-only: fetcher bricks (`sources/<provider>`) that read the official pricing pages and rewrite `internal/pricing/prices.yaml` |
| `internal/currency` | display currency, PTAX |
| `internal/aggregate` | periods in any timezone, summaries, rankings |
| `internal/generator` | dataset payload, offline HTML, JSON export |
| `internal/server` | HTTP server, API, protections, runtime file |
| `internal/refresh` | watch loop |
| `internal/doctor` | diagnostics |
| `internal/netclient` | the only outbound HTTP client |
| `internal/selfupdate` | `seetok update`: latest release, offline Sigstore verification of `SHA256SUMS` (standard library, embedded trusted root), SHA-256 check, binary replacement |
| `internal/observability` | slog and Prometheus text |
| `web` | embedded UI: `web/src` (strict TypeScript) bundled by esbuild into the committed `web/dist/app.js`, Material 3 CSS, SVG icons |

## Modular architecture

Each harness is a brick: a package that registers a `Collector` with a pure-data `Descriptor` (id, display name, icon, default paths, capabilities, empty-state texts). The core iterates over the registry and never names a harness; a test enforces it.

```mermaid
flowchart TB
  C1[claude brick] --> ALL
  C2[opencode brick] --> ALL
  C3[cursor brick] --> ALL
  CN[new brick] -.->|one import line| ALL
  ALL[internal/collectors/all] --> REG[registry]
  REG --> CORE[pipeline, catalog, doctor, metrics]
  REG --> API[/api/v1/tools descriptors/] --> UI[dashboard widgets]
```

Everything derives from the descriptor: the `--<short>-path` flag, `SEETOK_<SHORT>_PATHS`, the `sources.<id>` config section, `--tools` values, the doctor section, metrics labels, the dashboard's filter options, source cards and colors. The UI is built from widgets (`web/widgets/`) placed by declarative views (`web/views/*.json`). A widget declares the capabilities it needs and shows "not reported by `<tool>`" instead of zeros.

Removing a brick (`go build -tags no_cursor`) keeps its stored events visible as a tool "not available in this build".

## Operating modes

| Mode | Catalog | Collection | Server |
|------|---------|------------|--------|
| `seetok` / `seetok watch` | read-write, single writer lock | at startup, every interval, on demand | yes |
| `seetok serve` | read-only | no | yes |
| `seetok collect` | read-write | once | no |
| `seetok export` | read-only (read-write with `--collect`) | optional | no |

## Design decisions

The decisions D1 to D18 are recorded in the plan (`plans/plan_20261205.md`, section 0.3). The most visible ones: the default run prints the URL and never opens a browser (D1); prices come only from official pages (D3); Cursor is read from local data only (D5); SQLite sources are read from private copies (D6); exports hash project names (D7); dark theme first (D13).
