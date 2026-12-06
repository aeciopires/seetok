# Security policy

<!-- TOC -->

- [Security policy](#security-policy)
  - [Supported versions](#supported-versions)
  - [Reporting a vulnerability](#reporting-a-vulnerability)
  - [Scope](#scope)

<!-- TOC -->

## Supported versions

| Version | Supported |
|---------|-----------|
| 1.0.x | Yes |

## Reporting a vulnerability

Please report privately through **GitHub Security Advisories**: <https://github.com/aeciopires/seetok/security/advisories/new>. Do not open a public issue.

Include the seetok version (`seetok version`), the OS, and the steps to reproduce. Never attach real transcripts or databases: they contain your prompts and code. A fixture built with the anonymizer is welcome.

You will get an answer within 7 days. Fixes are released as patch versions and credited in the changelog unless you prefer otherwise.

## Scope

In scope:

- **Privacy leaks**: any prompt, answer, code, secret, credential, absolute path (in a default export), hostname or username that reaches the catalog, an export, the API, `/metrics`, `doctor` output or logs.
- **Source tampering**: any change to a file of an AI tool (content, mode, mtime, `-wal`/`-shm`).
- **Network**: any request outside the documented allow-list, any request with cookies or credentials, any request with `--offline`.
- **Server**: DNS rebinding, CSRF, CSP bypass, XSS through data, path traversal, denial of service through crafted inputs.
- **Supply chain**: unsigned or unverifiable release artifacts, unpinned images.

Out of scope: an attacker who already controls your user account, and exposing the dashboard beyond loopback without an authenticating proxy (documented as unsafe).

The threat model is in [docs/security.md](docs/security.md).
