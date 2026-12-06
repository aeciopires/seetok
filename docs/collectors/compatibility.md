# Compatibility matrix

<!-- TOC -->

- [Compatibility matrix](#compatibility-matrix)
  - [By source and tool version](#by-source-and-tool-version)
  - [By operating system](#by-operating-system)
  - [Notes](#notes)
  - [How to add a row](#how-to-add-a-row)

<!-- TOC -->

## By source and tool version

One row per fixture set under `testdata/`. Updated whenever a fixture is added.

| Source | Tool versions covered | Format label | Fixture | Status |
|--------|-----------------------|--------------|---------|--------|
| Claude Code | `2.1.x` (observed `2.1.304` to `2.1.332`) | `claude-jsonl/2.1` | `testdata/claude/2.1` | observed locally; hand-written fixture |
| Claude Code | older lines without the `cache_creation` breakdown (`1.0.80` in the fixture) | `claude-jsonl/legacy` | `testdata/claude/2.1/projects/-home-user-project-2` | inferred; hand-written fixture |
| OpenCode | legacy JSON `storage/message` | `opencode-json/legacy` | `testdata/opencode/legacy` | third-party docs; hand-written fixture; reasoning semantics unverified (R3) |
| OpenCode | SQLite `message` table (1.x) | `opencode-sqlite/message` | `testdata/opencode/sqlite-message` | third-party docs; hand-written fixture; reasoning semantics unverified (R3) |
| OpenCode | `2.0.32` (`message` + `session_message`, ids inside `data`) | `opencode-sqlite/session_message` | `testdata/opencode/sqlite-session-message` | third-party docs; hand-written fixture |
| OpenCode | `2.4.5` (`session_message` + `session_v2`, no `message` table) | `opencode-sqlite/session_message` | `testdata/opencode/sqlite-2.4.5` | **verified on a real install** (2026-12-06, Linux x64 release binary in Docker against a mock endpoint): output excludes reasoning, input excludes cache reads (R2, R3 closed) |
| Cursor | `3.32.25` (`composerData._v = 18`) | `cursor-vscdb/_v18` | `testdata/cursor` | observed locally (schema); hand-written fixture |

## By operating system

Data locations are resolved per OS. Rows marked **probed** are covered by unit tests with a fake home directory but have **not** been checked on a real Mac before 1.0.0; a report from a macOS user (`seetok doctor` output, no data) moves them to **community-verified**.

| Source | Linux | macOS | Status on macOS |
|--------|-------|-------|-----------------|
| Claude Code | `~/.claude/projects/` (observed), `~/.config/claude/projects/` (probed) | `~/.claude/projects/` | documented default, same as Linux |
| OpenCode | `~/.local/share/opencode/` (observed with 2.4.5) | `~/.local/share/opencode/` and `~/Library/Application Support/opencode/`, plus `OPENCODE_DB`, `OPENCODE_DATA_DIR`, `XDG_DATA_HOME` | **probed** (unit tests with a fake home); not natively verified on macOS before 1.0.0 (R4) |
| Cursor | `~/.config/Cursor/User/globalStorage/state.vscdb` (observed on 3.32.25) | `~/Library/Application Support/Cursor/User/globalStorage/state.vscdb` | **probed** (unit tests with a fake home, path from community docs); not natively verified on macOS before 1.0.0 (R7) |

## Notes

Unknown but compatible structures are parsed and labeled `<family>/unknown`; incompatible ones are counted as `unknown_format` and the source shows "unsupported format".

## How to add a row

1. Create the fixture (anonymizer or by hand, see [CONTRIBUTING.md](../../CONTRIBUTING.md#adding-a-fixture)).
2. Add `expected.json` totals computed by hand.
3. Add the row here and run `make test`.
