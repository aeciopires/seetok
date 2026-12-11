# Changelog

<!-- TOC -->

- [Changelog](#changelog)
  - [\[1.0.1\] - 2026-12-10](#101---2026-12-10)
    - [Changed](#changed)
  - [\[1.0.0\] - 2026-12-06](#100---2026-12-06)
    - [Added](#added)
    - [Fixed](#fixed)
    - [Security](#security)

<!-- TOC -->

All notable changes to this project are documented in this file. The format is based on [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/) and the project follows [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html). Versions have no `v` prefix.

## [1.0.1] - 2026-12-10

### Changed

- Go 1.27.4 -> 1.27.5 (`tools.mk`, `.mise.toml`, `go.mod`, the `golang:1.27.5-bookworm` image pinned by digest and `go-version` in the CI and prices workflows).
- Go modules: `modernc.org/libc` 1.83.1, `modernc.org/memory` 1.13.1, `golang.org/x/sys` 0.51.0, `spf13/pflag` 1.1.0, `ncruces/go-strftime` 1.2.0 (`THIRD_PARTY_NOTICES.md` regenerated).
- Pinned tools and images: golangci-lint 2.16.0, Node 26.15.0 (`node:26.15.0-bookworm-slim` and `.mise.toml`) and the new digest of the republished `hadolint/hadolint:v2.16.1` tag.

## [1.0.0] - 2026-12-06

### Added

- Collector bricks for Claude Code (JSONL transcripts and subagents), OpenCode (SQLite `message` and `session_message`, legacy JSON; the 2.4.5 layout and its reasoning semantics verified on a real install) and Cursor (local `state.vscdb`, activity only). The macOS paths of OpenCode and Cursor are probed but not natively verified (see `docs/collectors/compatibility.md`).
- Local SQLite catalog with incremental checkpoints, idempotent upserts ("more complete wins"), hourly rollups, backup, restore, verify, rebuild, reprice and opt-in retention.
- Default run: collect, serve the dashboard on `127.0.0.1:8742` (next free port when busy), print the URL with a per-start session token, refresh every minute and on demand; a second run prints the running instance's URL.
- Data directory `~/seetok` (`--data-dir`), self-healing: deleting it, in whole or in part, makes the next run rebuild everything from the tools' files.
- Static offline dashboard (`seetok export`) with a hash-based Content-Security-Policy, gzip for large payloads and hashed project names by default.
- Material 3 web UI written in strict TypeScript and bundled with esbuild at dev time (dark and light themes) with overview, timeline, tools, providers, models, projects, sessions, sources and about views; own SVG charts with table alternatives; keyboard shortcuts; JSON export of the current view.
- Published price table: the project's fetchers read the official Anthropic, OpenAI and Google pricing pages in a weekly workflow that opens a pull request; clients download the reviewed `prices.yaml` (30-day cache, ETag, no downgrade), fall back to the embedded copy and accept user overrides. Price history by date, long-context tiers, fast mode, US-only inference and web search.
- Currency display: USD, BRL from the Banco Central do Brasil PTAX rate (6-hour cache), any ISO 4217 code with a user rate.
- `seetok doctor`, `/metrics` (Prometheus text), JSON logs. Every doctor check line starts with `[OK]`, `[WARN]`, `[ERROR]`, `[MISSING]` or `[INFO]`, with a "What to do" list and a summary at the end.
- `seetok catalog delete`: erase all of seetok's history (catalog and leftover snapshots) after typing `yes`, or with `--yes`.
- `seetok export --anonymize` (and `anonymize=1` on `/api/v1/export`): session, project and source ids and project names become ordinals; `seetok export --private` writes the file `0600` instead of the default `0644`. The dashboard's "Export this view" dialog has the same **Anonymize** option.
- Distroless, non-root Docker image with a healthcheck; reproducible release archives with checksums, SBOM, provenance and a keyless signature.
- Logo lockups centered in their rectangle (`docs/logo/seetok-*-centered.svg`), used by the README in both themes; upgrade checklist for dependencies, tools, CI and supported AI tools (`docs/maintenance.md`).
- CI on GitHub Actions: `actions/checkout@v7` (needed for this SHA-256 repository), `actions/setup-go@v7`, `jdx/mise-action@v5`, `actions/attest-build-provenance@v4`, `sigstore/cosign-installer@v4.1.4` (no floating `v4` tag); the `ubuntu:26.04` container job is pinned by digest and installs `ca-certificates` and `git`. The `ci` workflow runs on pull requests and release tags, no longer on pushes to `main`.

### Fixed

These fixes went into 1.0.0 before its artifacts were republished on 2026-12-07 (see `docs/release.md`).

- The dashboard answered HTTP 500 once a downloaded price table was in use: `encoding/json/v2` has no default format for `time.Duration`, so the price status (`cache_age_ns`) is now an `int64` of nanoseconds. A JSON encoding failure is now logged with its error class and a request id.
- `make build` builds for the host system: on macOS it produced a Linux binary because Go ran in the Linux container. New `make install` and `make uninstall` (`PREFIX`, default `~/.local`).
- The weekly `prices` workflow failed because Google moved its pricing page to `aistudio.google.com`, a host not in the fetcher's allow-list; the Google fetcher now reads <https://aistudio.google.com/docs/pricing.md>.
- `seetok` (no subcommand) no longer holds the terminal: on a host it starts in the background, prints the dashboard URL, the PID and the log file, and returns; `seetok stop` stops it (`--foreground` or `SEETOK_FOREGROUND=1` keeps the old behavior; `seetok watch` is always in the foreground). On a host, logs go to `/tmp/seetok.log` by default (`0600`, rotated above 10 MiB; only a regular file of the user, never a symlink or FIFO; stderr with a notice when it cannot be used), changed with `--log-file`, `SEETOK_LOG_FILE` or `log_file` (new) in that order of precedence; in a container (`SEETOK_CONTAINER=1` in the image, or detected) seetok stays in the foreground and logs to stdout for `docker logs`. The session token never reaches the log.
- Defaults: collection every 5 minutes (was 1 minute) and log level `error` (was `info`). The dashboard URL and the security warnings (listening beyond loopback, `--metrics-listen`) are printed on the terminal whatever the log level. The `--data-dir` help showed a wrong default; it is `~/seetok`.
- The live dashboard shows the last and the next collection, with a countdown, next to **Refresh now**; data from a scheduled collection appears without reloading the page (the next status check runs right after the scheduled time, and again when the tab becomes visible).
- `seetok update`: checks the latest GitHub release and, after confirmation (or `--yes`; `--check` only checks), updates seetok. It first verifies the release's keyless cosign (Sigstore) signature of `SHA256SUMS` inside the binary, offline and without cosign: it must come from this repository's `release` workflow for that tag. A binary from a release archive, `make install` or `go install` is replaced by the archive for its platform after its SHA-256 matches the signed `SHA256SUMS` and the new binary reports the expected version; an install managed by mise runs `mise use -g github:aeciopires/seetok@<version>`; in a container it prints the image to pull. seetok never checks for updates on its own; GitHub's hosts are allowed only while the command runs.
- Install with mise: `mise use -g github:aeciopires/seetok@<version>`.
- Installation guide for Ubuntu and macOS (`docs/install.md`): release binary, build with `make`, Docker Hub image with Docker Engine or Colima.

### Security

- Sources are opened read-only; SQLite sources are read from private snapshot copies; a test proves no source byte, mode or mtime changes.
- Only metadata is decoded; a canary suite proves no content reaches the catalog, exports, API, metrics, doctor or logs.
- Outbound requests only through a host allow-list (`GET` only, no cookies, no credentials); `--offline` disables them.
- Backups are created `0600` before the copy starts, so the catalog copy is never readable by others; the docs list what exports and backups still reveal (timestamps, models, costs, project names or paths, the tools' ids).
- The server binds loopback, requires a per-start session token (URL fragment, `X-Seetok-Token`, constant-time compare) on every data route, rejects foreign `Host` headers (DNS rebinding) and cross-origin `POST`s, and sends a strict CSP without `unsafe-inline`.
