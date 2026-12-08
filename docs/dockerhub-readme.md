# seetok

<!-- TOC -->

- [seetok](#seetok)
  - [Quick reference](#quick-reference)
  - [What is seetok?](#what-is-seetok)
  - [Supported tags](#supported-tags)
  - [How to use this image](#how-to-use-this-image)
    - [Collect and serve the dashboard](#collect-and-serve-the-dashboard)
    - [macOS with Colima](#macos-with-colima)
    - [Use a fixed session token](#use-a-fixed-session-token)
    - [Serve an existing catalog](#serve-an-existing-catalog)
    - [Docker Compose](#docker-compose)
  - [Image details](#image-details)
  - [Privacy and security](#privacy-and-security)
  - [Verify the image](#verify-the-image)
  - [License](#license)

<!-- TOC -->

![seetok logo](https://raw.githubusercontent.com/aeciopires/seetok/main/docs/logo/seetok-dark-centered.svg)

**seetok** means **"see tokens"**: a 100% local dashboard of the tokens your AI coding tools use and what that would cost at the providers' list prices.

## Quick reference

- **Source code, issues and docs**: <https://github.com/aeciopires/seetok>
- **Maintained by**: [Aécio Pires](https://github.com/aeciopires)
- **Supported architectures**: `linux/amd64`, `linux/arm64`
- **License**: GPL-3.0-only

## What is seetok?

seetok reads, **read-only**, the usage data that AI coding tools already keep on your computer, stores the metadata in a local SQLite catalog and shows an interactive dashboard of tokens and estimated cost by tool, provider, model, project, session and period.

| Tool | What seetok reads | Cost |
|------|-------------------|------|
| Claude Code | `~/.claude/projects/**/*.jsonl` (usage fields only) | Estimated from Anthropic list prices |
| OpenCode | `opencode.db` (SQLite) and legacy `storage/message` JSON | Estimated from the provider's list prices |
| Cursor | `state.vscdb` (local SQLite, fixed queries) | Activity only (Cursor keeps no billed usage locally) |

- **Reads, never writes**: source folders are mounted `:ro`; SQLite databases are copied before they are read.
- **Metadata only**: token counts, models, timestamps, session ids and working directories. Never prompts, answers, code or secrets.
- **Never invents a price**: a model without a published price is shown as "price unknown".
- **Currencies**: USD by default, BRL from the Banco Central do Brasil PTAX rate, or any currency with your own rate.

![seetok dashboard overview](https://raw.githubusercontent.com/aeciopires/seetok/main/docs/images/overview-dark.png)

## Supported tags

- `1.0.0`, `latest`

Tags have no `v` prefix. Each tag is built from the git tag of the same name: <https://github.com/aeciopires/seetok/tags>. Pin a version (or a digest) in production; `latest` moves with every release.

## How to use this image

### Collect and serve the dashboard

Mount each tool's folder **read-only**, keep the catalog in a volume and publish the port on **loopback only**:

```bash
docker run -d --name seetok -p 127.0.0.1:8742:8080 \
  -v ~/.claude:/sources/claude:ro \
  -v ~/.local/share/opencode:/sources/opencode:ro \
  -v ~/.config/Cursor:/sources/cursor:ro \
  -e SEETOK_CLAUDE_PATHS=/sources/claude \
  -e SEETOK_OPENCODE_PATHS=/sources/opencode \
  -e SEETOK_CURSOR_PATHS=/sources/cursor \
  -e SEETOK_NO_DEFAULT_PATHS=1 \
  -v seetok-data:/data \
  aeciopires/seetok:1.0.0
```

Mount only the tools you use. The container prints the dashboard address with a session token created at every start:

```bash
docker logs seetok
# Dashboard: http://127.0.0.1:8080/#token=3f9c...e41a
```

Open it in your browser with the port you published (`8742` above): `http://127.0.0.1:8742/#token=...`. The dashboard refreshes every 5 minutes. The container stays in the foreground and logs to stdout (`docker logs seetok`; only errors by default, `-e SEETOK_LOG_LEVEL=info` for more).

### macOS with Colima

[Colima](https://github.com/abiosoft/colima) runs the image on macOS without Docker Desktop. Apple silicon pulls `linux/arm64`, Intel pulls `linux/amd64`:

```bash
brew install colima docker
colima start --cpu 2 --memory 4 --vm-type vz --mount-type virtiofs

docker run -d --name seetok -p 127.0.0.1:8742:8080 \
  -v ~/.claude:/sources/claude:ro \
  -v ~/.local/share/opencode:/sources/opencode:ro \
  -v "$HOME/Library/Application Support/Cursor":/sources/cursor:ro \
  -e SEETOK_CLAUDE_PATHS=/sources/claude \
  -e SEETOK_OPENCODE_PATHS=/sources/opencode \
  -e SEETOK_CURSOR_PATHS=/sources/cursor \
  -e SEETOK_NO_DEFAULT_PATHS=1 \
  -v seetok-data:/data \
  aeciopires/seetok:1.0.0
docker logs seetok
```

- Cursor keeps its data in `~/Library/Application Support/Cursor` on macOS (quote the path: it has a space). If OpenCode uses `~/Library/Application Support/opencode`, mount that folder instead.
- Colima shares only `$HOME` and `/tmp/colima` with containers by default.
- The `seetok-data` volume lives inside the Colima VM: `colima delete` erases it.
- After a reboot: `colima start`, then `docker start seetok`, then `docker logs seetok` for the new token.

Step by step (also building from source with `make` on Ubuntu and macOS): <https://github.com/aeciopires/seetok/blob/main/docs/install.md>.

### Use a fixed session token

```bash
openssl rand -hex 32 > ~/.seetok-token && chmod 600 ~/.seetok-token
docker run -d --name seetok -p 127.0.0.1:8742:8080 \
  -v ~/.seetok-token:/run/secrets/seetok-token:ro \
  -v ~/.claude:/sources/claude:ro \
  -e SEETOK_CLAUDE_PATHS=/sources/claude \
  -e SEETOK_NO_DEFAULT_PATHS=1 \
  -v seetok-data:/data \
  aeciopires/seetok:1.0.0 watch --token-file /run/secrets/seetok-token
```

Then open `http://127.0.0.1:8742/#token=<the token>`.

### Serve an existing catalog

Serve a catalog copied from another machine, read-only, without collecting:

```bash
docker run --rm -p 127.0.0.1:8742:8080 -v "$PWD/catalog:/data" aeciopires/seetok:1.0.0 serve
```

### Docker Compose

```yaml
services:
  seetok:
    image: aeciopires/seetok:1.0.0
    ports:
      - "127.0.0.1:8742:8080"
    environment:
      SEETOK_CLAUDE_PATHS: /sources/claude
      SEETOK_OPENCODE_PATHS: /sources/opencode
      SEETOK_NO_DEFAULT_PATHS: "1"
    volumes:
      - ~/.claude:/sources/claude:ro
      - ~/.local/share/opencode:/sources/opencode:ro
      - seetok-data:/data
    read_only: true
    tmpfs:
      - /tmp
    restart: unless-stopped

volumes:
  seetok-data:
```

Every flag, environment variable and configuration key: <https://github.com/aeciopires/seetok/blob/main/docs/configuration.md>.

## Image details

| Item | Value |
|------|-------|
| Base | `gcr.io/distroless/static-debian13:nonroot` (pinned by digest; no shell, no package manager) |
| User | `65532:65532` (non-root) |
| Entrypoint, command | `/seetok`, `watch` |
| Port | `8080` |
| Volume | `/data` (catalog and backups) |
| Environment | `SEETOK_LISTEN=:8080`, `SEETOK_DATA_DIR=/data`, `SEETOK_CATALOG=/data/catalog.db` |
| Healthcheck | `/seetok healthcheck` (GET `/healthz`) |
| Licenses | `/licenses/LICENSE`, `/licenses/THIRD_PARTY_NOTICES.md` |
| Attestations | SBOM and provenance |

The container works with `--read-only` (add `--tmpfs /tmp`).

## Privacy and security

- No telemetry, no automatic update check, no account, no upload. The only outbound requests are plain `GET`s for seetok's published price table on GitHub (at most every 30 days) and, when you display BRL, for the Banco Central do Brasil PTAX rate (at most every 6 hours). Pass `--offline` to turn them off.
- Every data request needs the session token (`X-Seetok-Token`); foreign `Host` headers and cross-origin `POST`s are rejected.
- seetok never reads, asks for or stores credentials, API keys or cookies.
- Publish the port on `127.0.0.1` as shown above. If you expose it on a network, read the server mode guide first: <https://github.com/aeciopires/seetok/blob/main/docs/server-mode.md>.

Report vulnerabilities privately as described in <https://github.com/aeciopires/seetok/blob/main/SECURITY.md>.

## Verify the image

```bash
docker run --rm aeciopires/seetok:1.0.0 version
docker buildx imagetools inspect aeciopires/seetok:1.0.0 --format '{{ json .SBOM }}'
docker buildx imagetools inspect aeciopires/seetok:1.0.0 --format '{{ json .Provenance }}'
```

## License

seetok is free software under the [GNU General Public License v3.0 only](https://github.com/aeciopires/seetok/blob/main/LICENSE). The corresponding source of every image tag is the git tag of the same name at <https://github.com/aeciopires/seetok>. Third-party licenses are in the image at `/licenses/THIRD_PARTY_NOTICES.md`.

As with all Docker images, the image also contains software from the base image (distroless), which may be under other licenses.
