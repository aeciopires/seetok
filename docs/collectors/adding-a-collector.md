# Adding a collector

<!-- TOC -->

- [Adding a collector](#adding-a-collector)
  - [What you touch](#what-you-touch)
  - [Step by step](#step-by-step)
  - [What you get for free](#what-you-get-for-free)
  - [Checklist](#checklist)

<!-- TOC -->

A collector is a **brick**: a self-contained package that snaps into seetok. The worked example is `internal/collectors/example` (built only with `-tags example`); `TestAddBrickWithoutCoreChanges` proves it appears everywhere with no core change.

## What you touch

```mermaid
flowchart LR
  P[internal/collectors/newtool/] --> A[internal/collectors/all/newtool.go: one import]
  P --> F[testdata/newtool/ + expected.json]
  P --> D[docs/collectors/newtool.md]
  P -.-> U[web/bricks/newtool.js: optional UI extension]
```

Nothing else. No core file names your tool.

## Step by step

1. **Package**: create `internal/collectors/newtool/newtool.go` and implement `collectors.Collector`:
   - `Descriptor()`: id (stable, e.g. `newtool`), `Short` (flag/env name), display name, vendor, `IconSVG` (a path you drew; never a vendor logo), docs URLs, `DefaultPaths` per OS (templates with `~` and `$VARS`), `Binaries`, `Capabilities` (`billable`, `cache_tokens`, `reasoning`, `reported_cost`, `context_peak`) and `EmptyStates`.
   - `Discover()`: turn `collectors.CandidatePaths(...)` into `model.Source`s; a missing default path is not a source.
   - `Collect()`: read through `internal/sourcefs` (files) or `internal/sqlitesrc` (SQLite, with a statement allow-list). Decode only metadata fields. Skip bad records with a skip reason, never fail the run. Emit events, then the checkpoint of the data they cover.
   - `Installed()`: `collectors.DetectInstalled` plus any data directory check.
   - Register in `init()`: `registry.Register(&Collector{})`.
2. **Import**: add `internal/collectors/all/newtool.go` with `//go:build !no_newtool` and one blank import.
3. **Fixtures**: `testdata/newtool/` (SQLite as `.sql` scripts), with `SEETOK_CANARY_<n>` in every text field and an `expected.json`.
4. **Tests**: call the conformance suite and add decoder tests for broken records:

   ```go
   func TestConformance(t *testing.T) {
   	collectortest.Run(t, &Collector{}, collectortest.Fixture{Dir: testutil.Testdata("newtool")})
   }
   ```

5. **Docs**: `docs/collectors/newtool.md` (paths, fields, what is never read) and a row in [compatibility.md](compatibility.md).

## What you get for free

`--newtool-path`, `SEETOK_NEWTOOL_PATHS`, `sources.newtool` in `seetok.yaml`, `--tools newtool`, a `doctor` section, metrics labels, a color, filter options, a source card with your empty states, and support in exports and the API.

## Checklist

- [ ] No content field in any decoder struct (the privacy tests check field names).
- [ ] Never opens files outside an explicit allow-list; never writes.
- [ ] Idempotency key from the tool's natural ids.
- [ ] `collectortest.Run` passes; `make test-privacy` passes.
- [ ] `TestNoHarnessNamesInCore` passes (no harness name outside the brick).
