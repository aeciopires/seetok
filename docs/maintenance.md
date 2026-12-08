# Maintenance: upgrade checklist

<!-- TOC -->

- [Maintenance: upgrade checklist](#maintenance-upgrade-checklist)
  - [When to use this checklist](#when-to-use-this-checklist)
  - [Every upgrade](#every-upgrade)
  - [Go toolchain](#go-toolchain)
  - [Go modules](#go-modules)
  - [Container images and pinned tools](#container-images-and-pinned-tools)
  - [GitHub Actions and runners](#github-actions-and-runners)
  - [Sigstore trusted root](#sigstore-trusted-root)
  - [Web UI and e2e toolchain (Node, TypeScript, esbuild, Playwright)](#web-ui-and-e2e-toolchain-node-typescript-esbuild-playwright)
  - [Supported AI tools (harnesses)](#supported-ai-tools-harnesses)
  - [Price table and exchange rate sources](#price-table-and-exchange-rate-sources)
  - [Operating systems](#operating-systems)
  - [Lessons learned](#lessons-learned)

<!-- TOC -->

## When to use this checklist

Use it whenever something seetok depends on gets a new version:

- a Dependabot pull request (Go modules, GitHub Actions, e2e npm packages, weekly);
- a Renovate pull request (images pinned by version and digest in `tools.mk` and the `Dockerfile`);
- a new release of a tool pinned in `tools.mk` or `.mise.toml`;
- a new version of a supported AI tool (Claude Code, OpenCode, Cursor), which can change the local data format seetok reads;
- a change in a provider's pricing page or in the PTAX API.

Tick each item in the pull request description. Skip a section only when nothing in it changed.

## Every upgrade

- [ ] Read the release notes and changelog of the new version; note breaking changes and deprecations.
- [ ] Pin the newest release with its digest (images) or exact version (tools); never a floating tag (`latest`, `v5`, `1.x`) except where the action major tag is the documented pin.
- [ ] Keep the single source of truth: tool versions and image digests in `tools.mk`, app version in `VERSION`. Propagate with `make sync-version` and verify with `make check-versions`.
- [ ] Run the quick loop: `make lint test`.
- [ ] Run the coverage gate: `make test-coverage` (domain packages at least 85%, module at least 75%).
- [ ] Run the privacy canary: `make test-privacy` (must pass; plan 7.6).
- [ ] Run `make vuln`, `make license-check` and `make notices`; update `THIRD_PARTY_NOTICES.md` when a dependency or its license changed.
- [ ] Run `make ci` locally when the upgrade touches the toolchain, images or the UI.
- [ ] Add a line to `CHANGELOG.md` under the open section.
- [ ] Confirm the network rules still hold: no new host outside `internal/netclient`'s allow-list, no credentials, no tracing (CLAUDE.md rules 4 and 5).

## Go toolchain

- [ ] Update `GO_VERSION` in `tools.mk` and the `golang` image digest (`GOLANG_IMAGE`).
- [ ] Update `.mise.toml` (`go = ...`) and the `go` / `toolchain` lines in `go.mod`.
- [ ] Update every `go-version:` in `.github/workflows/*.yml` (`ci.yml`, `prices.yml`).
- [ ] Update the `Dockerfile` `ARG` defaults if they carry the Go version.
- [ ] Re-read the Go release notes for new idioms; apply them where the **modern-go-guidelines** skill asks (for example `encoding/json/v2`, `t.Context()`, `b.Loop()`, `testing/synctest`, `wg.Go`, `errors.AsType`, `new(expr)`).
- [ ] Bump `golangci-lint` if the new Go version needs it (`GOLANGCI_LINT_VERSION`, `GOLANGCI_IMAGE`, `.mise.toml`), then fix new findings rather than disabling linters.
- [ ] `make check-versions`, `make lint test test-race`.

## Go modules

- [ ] `go mod tidy` in the Go image; commit `go.mod` and `go.sum` together.
- [ ] Check the module license is still allowed (`make license-check`) and regenerate notices (`make notices`).
- [ ] `modernc.org/sqlite` or anything under `internal/sqlitesrc`: run the read-only and snapshot tests; the statement allow-list must still block writes (CLAUDE.md rule 3).
- [ ] YAML, JSON or CLI libraries: check that `seetok --help` output, config parsing and `prices.yaml` validation (`make prices-check`) are unchanged.
- [ ] `make vuln`.

## Container images and pinned tools

Applies to every image and tool in `tools.mk` (golang, distroless, golangci-lint, hadolint, trivy, markdownlint, mermaid-cli, playwright, shellcheck, syft, node, binfmt) and to the OpenCode release used by `make opencode-fixture`.

- [ ] Resolve the new digest with `docker buildx imagetools inspect <image>:<tag>` and update the version **and** the digest together; update the "Resolved ... on" date comment in `tools.mk`.
- [ ] For OpenCode, update `OPENCODE_VERSION` and both `OPENCODE_SHA256_*` checksums from the official release assets.
- [ ] Keep `.mise.toml` in step with `tools.mk` for `NATIVE=1` runs.
- [ ] `make check-deps check-versions`, then the target that uses the image (`make lint`, `make hadolint`, `make docs-lint`, `make mermaid-validate`, `make docker-build docker-scan`, `make test-e2e-offline`).
- [ ] Distroless or base image change: rebuild the release image and check it still runs as `nonroot` with no shell (`docs/docker.md`).

## GitHub Actions and runners

- [ ] Bump actions to a major version that supports this repository's settings. **This repository uses SHA-256 object format**: `actions/checkout` must support SHA-256 repositories (v7 or later), otherwise checkout fails with `mismatched algorithms: client sha1; server sha256`.
- [ ] Check that the ref exists before using it (`gh api repos/<owner>/<repo>/git/matching-refs/tags/v<N>`): not every action publishes a floating major tag. When it does not, pin the exact release (`@v4.1.4`).
- [ ] Bump every workflow that uses the action (`ci.yml`, `prices.yml`, `release.yml`), not only the one Dependabot touched.
- [ ] Actions that warn about a deprecated Node.js runtime (for example `jdx/mise-action`): move to a release built for the current runtime.
- [ ] Container jobs (`container:`): pin the image by digest and install what the bare image lacks: `ca-certificates` (Go cannot download modules without it) and `git` (integration tests run it).
- [ ] New or removed runner labels (`ubuntu-*`, `*-arm`): update the `test` matrix and `docs/collectors/compatibility.md`.
- [ ] `make check-ci-secrets`: still no `docker login`, `--push` or registry secret (CLAUDE.md rule 10).
- [ ] Watch the first run on the pull request and on `main` after the merge (`gh run list`, `gh run view --log-failed`).
- [ ] `sigstore/cosign-installer` or cosign: `seetok update` verifies the release bundle itself and supports Sigstore bundles with a Rekor v1 `hashedrekord` 0.0.1 entry and a signed entry timestamp (what `cosign sign-blob --bundle` writes today). Before a release, sign a test blob with the new cosign in a workflow or check its release notes: if it moves to Rekor v2 entries, ed25519 log keys or RFC 3161 timestamps only, the verifier in `internal/selfupdate/verify.go` needs the new format first. The `release` workflow runs `make release-verify-signature` after signing, so an unsupported bundle stops the release before publishing.

## Sigstore trusted root

- [ ] `make sigstore-root` refreshes `internal/selfupdate/trusted_root.json` (Fulcio CAs and Rekor keys that `seetok update` trusts) from `sigstore/root-signing` and checks that it still verifies the 1.0.0 release. Run it before each release and when Sigstore announces a key rotation; review `git diff` (new keys or CAs only, with `validFor` dates) before committing. A seetok built before a rotation cannot verify releases signed after it: users then install that release by hand once.

## Web UI and e2e toolchain (Node, TypeScript, esbuild, Playwright)

- [ ] Update `NODE_VERSION`, `TYPESCRIPT_VERSION`, `ESBUILD_VERSION`, `PLAYWRIGHT_VERSION` and their image digests in `tools.mk`; `.mise.toml` for Node; `test/e2e/package.json` and its lockfile.
- [ ] `make web-typecheck` (strict TypeScript must stay clean).
- [ ] `make web-build`, then commit the rebuilt `web/dist/app.js`; `make web-check` must pass.
- [ ] `make test-e2e-offline` (network blocked).
- [ ] If rendering changed, refresh screenshots with `make screenshots` and review them in both themes.
- [ ] Core UI still names no harness (`TestNoHarnessNamesInCore`).

## Supported AI tools (harnesses)

Run this section when Claude Code, OpenCode or Cursor ships a new version, or when a user reports `unknown_format` / "unsupported format".

- [ ] Install or run the new version **in a container or throwaway profile**; never point seetok tests at a real user's data, and never read credentials, cookies or keychain entries (CLAUDE.md rule 4).
- [ ] Inspect the new on-disk format (files, SQLite tables and columns, JSON keys) and list what changed for **metadata only**: tokens, model, provider, timestamps, session and project ids, working directory.
- [ ] Never add a content field to a decoder (`content`, `text`, `prompt`, `title`, ...); never log a record, a line fragment or a decoder error message (CLAUDE.md rule 2).
- [ ] SQLite sources: any new table or statement goes through the `internal/sqlitesrc` allow-list; still snapshot-then-read, never open in place.
- [ ] Add a **hand-written** fixture under `testdata/<id>/<version-or-format>/` with fake ids, paths and numbers (never copied from a real install or from another project); `make fixtures-check` must pass.
- [ ] Add or adjust the format label (`<family>/<version>`) in the collector brick `internal/collectors/<id>/`; unknown but compatible structures keep the `<family>/unknown` label.
- [ ] Check token semantics again (does output include reasoning? does input include cache reads or writes?) and record the answer in `docs/collectors/<id>.md`.
- [ ] Add a row to `docs/collectors/compatibility.md` (tool version, format label, fixture, status); this is mandatory for every new fixture.
- [ ] Check data locations per OS (Linux, macOS) and environment variables the tool honors; update the OS table in `compatibility.md`.
- [ ] Per-harness UI changes go only in `web/src/bricks/<id>.ts`.
- [ ] `make test-bricks test-privacy test-coverage` (collector packages at least 85%).
- [ ] OpenCode only: bump the pinned release in `tools.mk` and run `make opencode-fixture` to verify against a real binary in Docker.
- [ ] New provider seen in the data: `ollama` stays skipped as `unsupported_provider` (CLAUDE.md rule 8); other providers need prices first (next section).

## Price table and exchange rate sources

- [ ] New model or new price modifier: run `make prices-fetch` (dev only; the binary never reads provider pages) and review the diff of `internal/pricing/prices.yaml`.
- [ ] Never invent a price: a model without an official price stays `unknown_model` with a nil cost; an unknown modifier stays `partial` (CLAUDE.md rule 6).
- [ ] A provider changed its pricing page layout: fix the fetcher brick in `tools/pricefetch/sources/<provider>/` and its tests.
- [ ] `make prices-check`.
- [ ] PTAX API (`olinda.bcb.gov.br`) or the published table URL changed: update `internal/netclient`'s allow-list and the docs (`docs/pricing.md`, `docs/security.md`); keep `GET` only and `--offline` honored.

## Operating systems

- [ ] New Ubuntu LTS or macOS release: add it to the CI matrix (or a pinned container job) and to the OS table in `docs/collectors/compatibility.md`.
- [ ] macOS: run `make test-platform NATIVE=1` on a Mac.
- [ ] Update `REQUIREMENTS-ubuntu.md` / `REQUIREMENTS-macos.md` if install steps changed.

## Lessons learned

Add one line here whenever an upgrade breaks something non-obvious.

- 2026-12-06: `actions/checkout@v5` cannot fetch a SHA-256 repository (`mismatched algorithms: client sha1; server sha256`); fixed with `actions/checkout@v7`.
- 2026-12-06: Dependabot opens one pull request per action, and each one failed on unrelated breakage already on `main` (checkout and CA bundle). Fix `main` first, or apply all pending bumps in one branch; then close the Dependabot pull requests. Same day: `actions/setup-go@v7`, `jdx/mise-action@v5` (Node.js 24 runtime, 24h `minimum_release_age` default for the mise binary), `actions/attest-build-provenance@v4` (wrapper on `actions/attest`, same permissions) and `sigstore/cosign-installer@v4` (Cosign v3 needs `sign-blob --bundle`, already used).
- 2026-12-06: `sigstore/cosign-installer` has no floating `v4` tag, so the `release` workflow of tag `1.0.0` failed at job setup (`unable to find version v4`); it is pinned to `v4.1.4`. The `release` workflow only runs on tags, so a pull request never exercises it: check its action refs by hand.
- 2026-12-07: Google moved the Gemini pricing page from `ai.google.dev/gemini-api/docs/pricing.md.txt` to `aistudio.google.com/docs/pricing.md` (301). The fetcher's netclient refuses redirects to hosts outside its allow-list, so the `prices` workflow failed with `host not in the allow-list`; the fix is the new URL in the fetcher brick, never a wider allow-list. Check with `curl -sI <url>` which host a page ends on.
- 2026-12-07: `encoding/json/v2` (Go 1.27) has no default representation for `time.Duration` and fails at encode time, so a `time.Duration` field in a JSON response made the dashboard answer 500 only when that field was set (a downloaded price table). Encode durations as `int64` nanoseconds and test the non-zero case.
- 2026-12-06: the `ubuntu:26.04` container has no CA bundle, so `go test` failed with `x509: certificate signed by unknown authority`; fixed by installing `ca-certificates` first. The image has no `git` either, which `TestDockerPushScript` needs; it is installed in the same step.
- 2026-12-07: `sigstore-go` would have verified release bundles in a few lines, but it links OpenTelemetry, gRPC and go-containerregistry into the binary (about 40 modules; plan forbids tracing and `TestReleaseBinaryDeps` rejects `go.opentelemetry.io`). `seetok update` verifies the bundle with the standard library instead (`internal/selfupdate/verify.go`), cross-checked with `cosign verify-blob` on the real 1.0.0 bundle. Go 1.27's `encoding/json/v2` matches field names case-sensitively: protobuf-JSON names such as `keyId` and `kindVersion` need explicit tags.
- 2026-12-08: the `ci` run of tag `1.0.0` failed in `make lint` with `could not import ... golang.org/x/sys@v0.49.0: read "https://proxy.golang.org/...": stream error ... INTERNAL_ERROR`: a transient proxy error while golangci-lint downloaded modules, not a code problem (the test jobs of the same commit passed). `make mod-download` (run first by `make ci` and by `make lint`) now fills the module cache with `go mod download`, retrying up to 5 times; golangci-lint then reads the cache. A failed job of this kind can also just be re-run (`gh run rerun <id> --failed`).
- 2026-12-08: `make docker-sign` failed with `cosign: command not found`: `scripts/docker-push.sh` called a host `cosign`, against the Docker-first rule. cosign now runs from `COSIGN_IMAGE` (pinned in `tools.mk`, not in `IMAGES` because CI never signs images) with `--fulcio-auth-flow=device`, since a container cannot open a browser nor receive the `localhost` OIDC callback; it runs as the host user with `HOME=/tmp` and reads registry credentials from a `config.json` the script writes in its temporary directory (a credential helper such as the macOS keychain is not reachable from the container). When bumping cosign, update `COSIGN_VERSION` and the digest together.
