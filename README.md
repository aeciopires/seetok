# seetok

<!-- TOC -->

- [seetok](#seetok)
  - [What it does](#what-it-does)
  - [Quick start (30 seconds)](#quick-start-30-seconds)
  - [Supported tools](#supported-tools)
  - [Privacy promise](#privacy-promise)
  - [Commands](#commands)
  - [Install](#install)
  - [Documentation](#documentation)
  - [License](#license)

<!-- TOC -->

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo/seetok-dark-centered.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/logo/seetok-light-centered.svg">
  <img alt="seetok logo" src="docs/logo/seetok-dark-centered.svg">
</picture>

**seetok** means **"see tokens"**. It is a free, open source, **100% local** tool that shows how many tokens your AI coding tools use and what that would cost at the providers' list prices, by tool, provider, model, project, session and period.

Think of it as a **utility meter reader**: it reads the meters the AI tools already keep on your computer, writes the readings in its own notebook (the catalog) and never touches the meters.

![Overview of the seetok dashboard (dark theme)](docs/images/overview-dark.png)

## What it does

- **Reads, never writes**: it opens the AI tools' files read-only and copies their SQLite databases before reading them, so nothing in the tools' folders ever changes.
- **Metadata only**: token counts, models, timestamps, session ids and working directories. Never prompts, answers, code or secrets.
- **Dashboard**: an interactive local dashboard that refreshes every 5 minutes, or a single self-contained `seetok.html` that works with the network off.
- **Estimated cost**: from a price table the project builds from the official pricing pages of Anthropic, OpenAI and Google and publishes in this repository (downloaded at most every 30 days), with your own overrides. A model without a known price is shown as "price unknown"; seetok never invents a price.
- **Currencies**: USD by default; BRL from the Banco Central do Brasil PTAX rate; any currency with your own rate.

## Quick start (30 seconds)

```bash
# Download the archive for your system from the Releases page, then:
tar -xzf seetok-1.0.0-linux-amd64.tar.gz
./seetok-1.0.0-linux-amd64/seetok
```

seetok collects your usage data, starts a server on your computer only, prints the address and gives the terminal back (it keeps running in the background):

```text
Dashboard: http://127.0.0.1:8742/#token=3f9c...e41a
seetok runs in the background (PID 41235). Logs: /tmp/seetok.log. Stop it with: seetok stop
```

Open that address in your browser. The `#token=...` part is a session key created at every start (like Jupyter Notebook): it keeps your usage data away from other users and programs on the same computer. Run `seetok stop` to stop it (or `seetok --foreground` to keep it in the terminal and stop it with `Ctrl+C`).

> seetok keeps its catalog in `~/seetok`. Delete that folder at any time: the next run rebuilds it from the tools' files. History older than what the tools still keep (Claude Code deletes transcripts after 30 days) lives only in the catalog.

## Supported tools

| Tool | What seetok reads | Cost |
|------|-------------------|------|
| [Claude Code](docs/collectors/claude-code.md) | `~/.claude/projects/**/*.jsonl` (transcripts, usage fields only) | Estimated from Anthropic list prices |
| [OpenCode](docs/collectors/opencode.md) | `opencode.db` (SQLite) and the legacy `storage/message` JSON files | Estimated from the provider's list prices |
| [Cursor](docs/collectors/cursor.md) | `state.vscdb` (local SQLite, fixed queries) | Activity only: Cursor does not store billed usage locally |

Each tool is a pluggable "brick": adding another one does not change the rest of seetok ([adding a collector](docs/collectors/adding-a-collector.md)).

## Privacy promise

- No telemetry, no automatic update check, no account, no upload. The only outbound requests are plain `GET`s for seetok's published price table on GitHub (at most every 30 days), when you display BRL, to the Banco Central do Brasil (at most every 6 hours), and, only when you run `seetok update`, to GitHub Releases. `--offline` turns them off.
- The dashboard listens on `127.0.0.1` only and every data request needs the session token.
- seetok never reads, asks for or stores credentials.
- Static exports hide project paths by default (`project-3f2a9c1e`); `--anonymize` also replaces session and project ids, and `--private` writes the file `0600`. Exports and backups hold no prompts or code but still show when you worked, models, costs and (backups) project paths: share them on purpose.
- `seetok catalog delete` erases all of seetok's history after confirmation.

Details: [docs/privacy.md](docs/privacy.md) and [docs/security.md](docs/security.md).

## Commands

| Command | Purpose |
|---------|---------|
| `seetok` | Start in the background: collect, serve the dashboard on `127.0.0.1:8742` (prints the URL with its token), refresh every 5 minutes |
| `seetok stop` | Stop the seetok running in the background |
| `seetok update` | Check for a new release and, after you confirm, update seetok (`--check` only checks) |
| `seetok watch` | Same as `seetok`, in the foreground (`Ctrl+C` stops it); used by the Docker image |
| `seetok export` | Write the offline dashboard `seetok.html` (or `--format json`) |
| `seetok collect --summary` | Collect once and print a table per period |
| `seetok serve` | Serve an existing catalog read-only |
| `seetok prices show --unknown` | Models without a price |
| `seetok doctor` | Diagnose paths, formats, prices and currency |
| `seetok catalog backup\|restore\|verify\|rebuild\|reprice` | Catalog maintenance |
| `seetok catalog delete` | Delete all history (asks to type yes) |
| `seetok version` | Version, license and source URL |

Every flag, environment variable and configuration key: [docs/configuration.md](docs/configuration.md).

## Install

Step by step for Ubuntu and macOS (mise, release binary, build with `make`, Docker Hub image with Docker Engine or Colima) and how to update: [docs/install.md](docs/install.md). To update later: `seetok update`.

- **mise**: `mise use -g github:aeciopires/seetok@1.0.0` (Linux and macOS; [details](docs/install.md#option-1-mise)).
- **Binaries**: Linux and macOS, amd64 and arm64, on the [Releases page](https://github.com/aeciopires/seetok/releases). Verify with `sha256sum -c SHA256SUMS` (Linux) or `shasum -a 256 -c SHA256SUMS` (macOS). On macOS, remove the quarantine flag once: `xattr -d com.apple.quarantine ./seetok`.
- **Go**: `go install github.com/aeciopires/seetok/cmd/seetok@1.0.0`.
- **From source**: `git clone https://github.com/aeciopires/seetok.git && cd seetok && make install` (needs git, GNU make and Docker; installs to `~/.local/bin`).
- **Docker**: `aeciopires/seetok:1.0.0` on Docker Hub; on macOS use [Colima](docs/install.md#macos-with-colima). Details: [docs/docker.md](docs/docker.md).

Windows is not supported.

## Documentation

- [Install](docs/install.md), [getting started](docs/getting-started.md) and [troubleshooting](docs/troubleshooting.md)
- [How costs are estimated](docs/pricing.md)
- [Architecture](docs/architecture.md) and [processing pipeline](docs/pipeline.md)
- [Web UI](docs/web-ui.md), [server mode](docs/server-mode.md), [observability](docs/observability.md)
- [Contributing](CONTRIBUTING.md), [requirements](REQUIREMENTS.md), [security policy](SECURITY.md), [changelog](CHANGELOG.md)
- [Inspirations](docs/inspirations.md) and [brand](docs/brand.md)
- [Maintenance: upgrade checklist](docs/maintenance.md) for new versions of dependencies, tools and supported AI tools

## License

seetok is free software under the [GNU General Public License v3.0 only](LICENSE) (`GPL-3.0-only`). Source code: <https://github.com/aeciopires/seetok>. Third-party licenses: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
