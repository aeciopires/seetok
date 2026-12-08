# CLAUDE.md

<!-- TOC -->

- [CLAUDE.md](#claudemd)
  - [Project](#project)
  - [Non-negotiable rules](#non-negotiable-rules)
  - [Architecture rules (modular architecture)](#architecture-rules-modular-architecture)
  - [Engineering rules](#engineering-rules)
  - [Workflow](#workflow)

<!-- TOC -->

Rules for AI assistants (and humans) working on seetok. The plan is `plans/plan_20261205.md`.

## Project

seetok reads, read-only, the usage data AI coding tools keep locally (Claude Code, OpenCode, Cursor), stores metadata in a local SQLite catalog and shows a dashboard of tokens and estimated cost. Go module `github.com/aeciopires/seetok`, license GPL-3.0-only.

## Non-negotiable rules

1. **en-US everywhere**: docs, code comments, CLI help, UI strings.
2. **Privacy (plan 7.6)**: decoders declare only metadata fields; never declare content fields (`content`, `text`, `prompt`, `title`, ...); never log a record, a line fragment or a decoder error message; the canary suite (`make test-privacy`) must pass.
3. **Read-only sources**: never write, chmod, touch, lock or rename a tool's file. SQLite sources are read through `internal/sqlitesrc` snapshots with a statement allow-list.
4. **No credentials ever**: never read, ask for, store or send API keys, cookies, tokens or keychain entries. No Cursor web API.
5. **Network only through `internal/netclient`**: host allow-list (`raw.githubusercontent.com` for the published price table every 30 days, `olinda.bcb.gov.br` for PTAX every 6 hours; `github.com` and GitHub's release-asset hosts only while the user runs `seetok update`, never on their own), `GET` only, no cookies or `Authorization`, `--offline` disables everything. No tracing in 1.0.0.
6. **Never invent a price**: unknown model means `unknown_model` and a nil cost; unknown modifier means `partial`. Provider pricing pages are read only by `tools/pricefetch` (CI and `make prices-fetch`), never by the binary; no LiteLLM.
7. **Session token**: every data route requires `X-Seetok-Token`; the token is printed only in the URL fragment and never logged.
8. **No Ollama support**: records with provider `ollama` are skipped as `unsupported_provider`.
9. **Clean room (plan 4.1, 4.2)**: implement from the plan, public docs and our fixtures. Never open tokscale's source. Never copy code, CSS, icons or fixtures from reference projects.
10. **Registry credentials never in CI**: no `docker login`, `--push` or registry secret in workflows (`make check-ci-secrets`). Docker Hub pushes are local (`docs/release.md`).

## Architecture rules (modular architecture)

- Harness-specific code lives only in its brick: `internal/collectors/<id>/` and optionally `web/src/bricks/<id>.ts`, plus one import file in `internal/collectors/all/` behind a `no_<id>` build tag.
- The core and the core UI never name a harness (`TestNoHarnessNamesInCore`).
- The UI is strict TypeScript in `web/src/`, bundled by esbuild into the committed `web/dist/app.js` (`make web-build`, `make web-typecheck`, `make web-check`). New UI features are widgets in `web/src/widgets/` placed in `web/views/*.json`; per-harness UI goes in `web/src/bricks/<id>.ts`.
- Price providers are dev-only fetcher bricks in `tools/pricefetch/sources/<provider>/`.

## Engineering rules

- Use the **modern-go-guidelines** skill when writing, reviewing or testing Go code (Go 1.27: `encoding/json/v2`, `t.Context()`, `b.Loop()`, `testing/synctest`, `wg.Go`, `errors.AsType`, `new(expr)`).
- Every Go file starts with `// SPDX-License-Identifier: GPL-3.0-only`.
- Coverage gates (`make test-coverage`): domain packages (`internal/collectors/...`, `internal/aggregate`, `internal/pricing`) at least 85% each, the whole module at least 75%; the mandatory suites of plan 8.1 stay green.
- Every Markdown file has the TOC markers `<!-- TOC -->` (twice).
- Docker-first: do not install tools on the host; `NATIVE=1` uses `.mise.toml`. macOS tests run natively on a Mac (`make test-platform NATIVE=1`).
- Versions: `VERSION` is the only source of the app version (`make sync-version`, `make check-versions`); tags have no `v`. Tool versions and image digests live in `tools.mk`; pin the newest release with its digest.
- Update `docs/collectors/compatibility.md` with every new fixture. UI changes need the e2e suite and screenshots updated.
- **Upgrades**: when a dependency, pinned tool, image, GitHub Action, runner OS or supported AI tool (harness) gets a new version, follow the checklist in `docs/maintenance.md` and add a line to its "Lessons learned" when something non-obvious breaks.

## Workflow

```bash
make help              # every target
make lint test         # quick loop (Docker); add NATIVE=1 to use mise tools
make test-coverage     # coverage gate
make test-e2e-offline  # browser tests with the network blocked
make ci                # everything CI runs
```
