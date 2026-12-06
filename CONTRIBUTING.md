# Contributing to seetok

<!-- TOC -->

- [Contributing to seetok](#contributing-to-seetok)
  - [Setup](#setup)
  - [Everyday workflow](#everyday-workflow)
  - [Coding rules](#coding-rules)
  - [Adding a fixture](#adding-a-fixture)
  - [Adding a collector](#adding-a-collector)
  - [Commits, changelog and versions](#commits-changelog-and-versions)
  - [Privacy and clean-room rules](#privacy-and-clean-room-rules)

<!-- TOC -->

Thank you for helping. This guide is for people who want to change seetok's code or docs.

## Setup

You need Docker, `make` and [mise](https://mise.jdx.dev/) (see [REQUIREMENTS.md](REQUIREMENTS.md)). Everything else runs in pinned containers.

```bash
git clone https://github.com/aeciopires/seetok.git
cd seetok
make install-deps   # pulls the pinned images and installs the mise tools
make test
```

Prefer native tools? Add `NATIVE=1` to any target: it runs the same versions from `.mise.toml` through `mise exec`.

## Everyday workflow

| Goal | Command |
|------|---------|
| Format, lint, vet | `make fmt lint vet` |
| Tests (and the brick add/remove builds) | `make test` |
| Race detector | `make test-race` |
| Coverage gates (domain 85%, module 75%) | `make test-coverage` |
| Privacy suite | `make test-privacy` |
| Browser tests, network blocked | `make test-e2e-offline` |
| UI: bundle, type check, freshness | `make web-build`, `make web-typecheck`, `make web-check` |
| Prices: fetch from the official pages, validate | `make prices-fetch`, `make prices-check` |
| Everything CI runs | `make ci` |

## Coding rules

- Go code follows the modern-go-guidelines skill and the rules in [CLAUDE.md](CLAUDE.md).
- Every Go file starts with `// SPDX-License-Identifier: GPL-3.0-only` and a copyright line.
- Library code never prints (`fmt.Print*` is forbidden by the linter) and never dials out except through `internal/netclient`.
- The UI is strict TypeScript in `web/src/`. After changing it run `make web-build` and commit `web/dist/app.js` (CI checks it is fresh). No framework and no runtime npm package.
- Tests are table-driven where possible, use `t.TempDir()`, `t.Context()`, `b.Loop()` and `testing/synctest` for time.
- New dependencies need a row in plan 4.3 explaining why the standard library is not enough, and an allowed license (`make license-check`).

## Adding a fixture

Fixtures are our own data: written by hand or produced from **your own** files by the anonymizer, then reviewed line by line.

```bash
go run -tags tools ./tools/anonymize -in ~/.claude/projects/<dir>/<session>.jsonl -out testdata/claude/<version>/projects/-home-user-project-9/<id>.jsonl
make fixtures-check   # no home path, email or token-like string
```

The anonymizer keeps the structure and every number, replaces every other string with `SEETOK_CANARY_<n>`, re-maps ids consistently, shifts timestamps and rewrites paths. Update the matching `expected.json` (computed by hand) and [docs/collectors/compatibility.md](docs/collectors/compatibility.md).

SQLite fixtures are committed as SQL scripts (`*.sql`); tests turn them into databases.

For OpenCode, `make opencode-fixture` runs the release pinned in `tools.mk` against a local mock in Docker (no internet, no real key) and writes a report and a raw SQL dump to `bin/opencode-fixture/<version>/`; see [docs/collectors/opencode.md](docs/collectors/opencode.md#how-the-245-layout-was-verified).

## Adding a collector

Follow [docs/collectors/adding-a-collector.md](docs/collectors/adding-a-collector.md). In short: one package, one import line, fixtures, a docs page, and the conformance suite.

## Commits, changelog and versions

- Write commit messages in the imperative ("Add OpenCode legacy reader").
- Add a line under `## [<VERSION>] - Unreleased` in [CHANGELOG.md](CHANGELOG.md) for user-visible changes.
- `VERSION` is the only place with the version. Never hardcode it elsewhere: `make sync-version` propagates it and `make check-versions` checks it. Tags have no `v` prefix.

## Privacy and clean-room rules

- Never add a decoder field for content (`content`, `text`, `prompt`, `title`...). The canary suite fails if content leaks anywhere.
- Never log a record or a decoder error message; log ids, offsets and the skip reason.
- Do not copy code, CSS, icons, docs or fixtures from other projects. tokscale's source must never be opened (license unclear). Ideas from the projects in [docs/inspirations.md](docs/inspirations.md) are re-implemented from the plan.
