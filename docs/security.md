# Security

<!-- TOC -->

- [Security](#security)
  - [Network surface](#network-surface)
  - [Threat model](#threat-model)
  - [Server hardening](#server-hardening)
  - [Supply chain](#supply-chain)
  - [Review record (Phase 9)](#review-record-phase-9)

<!-- TOC -->

To report a vulnerability, see [SECURITY.md](../SECURITY.md).

## Network surface

| Direction | What | When | Off switch |
|-----------|------|------|-----------|
| out | `GET raw.githubusercontent.com` (seetok's published price table) | last check older than 30 days; a failure is retried after 24 h | `--offline` |
| out | `GET olinda.bcb.gov.br` (PTAX) | display currency BRL, rate older than 6 h | `--offline`, a user rate, or another currency |
| out | `GET github.com` → `release-assets.githubusercontent.com` (latest release's `SHA256SUMS` and its signature `SHA256SUMS.sigstore.json`, then the archive for your platform) | only when you run `seetok update`; these hosts are allowed only during that command | do not run it; `--offline` refuses it |
| in | HTTP on `127.0.0.1:8742`, data routes behind the session token | `seetok`, `watch`, `serve` | do not run the server |

Your machine never contacts the providers' pricing pages: only the project's `tools/pricefetch` reads them, in CI, and publishes the result through a reviewed pull request (decision D3). There is no tracing or any other outbound feature in 1.0.0.

`seetok update` asks before changing anything, and first verifies who published the release. The `release` workflow signs `SHA256SUMS` with keyless cosign (GitHub Actions OIDC, Sigstore's Fulcio CA and Rekor transparency log) and publishes the bundle `SHA256SUMS.sigstore.json`. seetok verifies that bundle itself, offline, with the Go standard library (no cosign or other tool, no extra network request): the certificate must chain to Sigstore's Fulcio CA, be issued by GitHub Actions to `https://github.com/aeciopires/seetok/.github/workflows/release.yml@refs/tags/<version>`, its key must have signed exactly this `SHA256SUMS`, and the Rekor entry for that signature must carry a timestamp signed by Rekor within the certificate's validity. Sigstore's public keys come from its trusted root, embedded in the binary at build time (`internal/selfupdate/trusted_root.json`, refreshed with `make sigstore-root`). If anything fails, nothing is asked or changed. Then the binary is replaced only with the release archive for your platform whose SHA-256 matches the signed `SHA256SUMS`, and only after the new binary runs and reports the expected version (written next to the old one, then renamed over it). Installs managed by mise are updated by mise after the same signature check; a container is updated by pulling the new image.

To check a release by hand, with cosign installed:

```bash
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/aeciopires/seetok/.github/workflows/release.yml@refs/tags/<version>" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com SHA256SUMS
```

Every outbound request goes through `internal/netclient`: host allow-list, `https` and `GET` only, no cookie jar, no `Authorization`, response size cap (2 MiB for the price table), `User-Agent: seetok/<version>`, and only host, status and duration are logged.

## Threat model

| Threat | Mitigation |
|--------|-----------|
| Malicious content in transcripts (script tags, huge lines, invalid UTF-8, deep JSON) | Only typed metadata fields are decoded; lines over 64 MiB are skipped; JSON is HTML-escaped in exports; the UI builds DOM nodes and never uses `innerHTML` with data; fuzz tests on every decoder |
| Hostile project paths (`<script>`, quotes, newlines) | Paths are hashed by default in exports; names are inserted as text nodes; API output is JSON |
| Symlinks in source folders pointing elsewhere | Symlinks are resolved once and must stay under the source root (`sourcefs.Resolve`); non-regular files (FIFOs, devices) are refused after open |
| Other local users and processes (shared machines, SSH port forwarding) | Every data route needs the per-start session token (32 random bytes), printed only in the URL fragment (never in a request line, access log or `Referer`), kept in `sessionStorage`, sent as `X-Seetok-Token` and compared in constant time; `401` without detail. The data dir `~/seetok` is `0700` (a symlink, a foreign owner or a writable-by-others mode is refused) and `instance.json`, which holds the token, is `0600` |
| A web page in your browser attacking the loopback server (DNS rebinding, CSRF) | `Host` must be a loopback name, the listen host or `--allowed-hosts` (else `421`); `POST` needs `Origin` equal to the served origin and `X-Seetok-Request: 1` (else `403`) |
| A tampered published price table or PTAX response | HTTPS only to fixed hosts; the table must parse with the strict schema, have positive prices and never be older than the one in use (no downgrade), 2 MiB cap; a failure keeps the current table; provider pages change only through a reviewed pull request (fetchers reject disappearing models) |
| A poisoned `prices.yaml` or `seetok.yaml` | Strict YAML (unknown keys rejected); credential-like keys rejected; costs never computed with floats |
| Denial of service through the server | Read/write/idle timeouts, `--max-concurrent-requests` (`503`), page size ≤ 500, export size cap |
| Source tampering by seetok itself | Read-only opens, snapshot copies for SQLite, tests hash every source file before and after |
| Exposure beyond loopback | The session token still guards every data route, but it is the only access control and plain HTTP carries it unencrypted; a warning is logged and the docs recommend an SSH tunnel or a TLS proxy that authenticates users |
| A shared export or a copied backup revealing more than intended | Exports hold no content and hash project names by default; `--anonymize` replaces session, project and source ids by ordinals; `--private` writes `0600` (exports are `0644` on purpose, for sharing); backups are created `0600` before the copy starts; `docs/privacy.md` lists what each still reveals |
| Wanting the history gone | `seetok catalog delete` (confirmation or `--yes`) removes the catalog, its WAL files and leftover snapshots under the exclusive maintenance lock |

## Server hardening

- CSP: `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'` (no `unsafe-inline`). The offline export uses hash-based CSP for its single inline script and style.
- `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, `Cross-Origin-Opener-Policy` and `Cross-Origin-Resource-Policy: same-origin`.
- Session token on every route except the page shell, its assets, `/healthz` and `/readyz`; `/metrics` also accepts `Authorization: Bearer`; `--token-file` sets a fixed token (read once, never logged).
- Errors are generic (`internal error (request <id>)`), with details only in the log.
- The export download is served with `Content-Security-Policy: sandbox`.

## Supply chain

- Static binary (`CGO_ENABLED=0`), reproducible flags (`-trimpath`, `SOURCE_DATE_EPOCH`).
- Every image pinned by version and digest (`tools.mk`); Renovate and Dependabot propose updates.
- `govulncheck`, `trivy` (no HIGH/CRITICAL), `go-licenses` allow-list, `hadolint`, `shellcheck` in CI.
- Releases: `SHA256SUMS` signed with keyless cosign (verified by `seetok update` before any update), build provenance attestations, SBOM. The image is pushed locally with SBOM and provenance and can be signed with keyless cosign; CI holds no registry credential.

## Review record (Phase 9)

Every rule of [privacy.md](privacy.md) was checked against the code and has a test (canary suite, never-opened files, SQL allow-list, sources untouched, network allow-list, no internal fields in JSON). `golangci-lint` (with gosec), `govulncheck` and `trivy` are clean. Findings fixed during the review: the restore command checked the restored catalog while still holding its exclusive lock; the per-tool path flags of subcommands were ignored; a test race in the open observer; the KPI list lacked list-item semantics (axe); a catalog deleted while its `-wal` survived could have replayed foreign frames (now removed before a new catalog is created).
