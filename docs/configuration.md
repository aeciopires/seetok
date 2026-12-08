# Configuration

<!-- TOC -->

- [Configuration](#configuration)
  - [Precedence](#precedence)
  - [Locations](#locations)
  - [Global flags](#global-flags)
  - [Sources](#sources)
  - [Server flags (seetok, watch, serve)](#server-flags-seetok-watch-serve)
  - [Command flags](#command-flags)
  - [Configuration file](#configuration-file)

<!-- TOC -->

## Precedence

**flags > environment (`SEETOK_*`) > `seetok.yaml` > defaults.** A list given at a higher level replaces the lower-level list. Unknown keys in `seetok.yaml` are an error, and so are keys that look like credentials (`token`, `password`, `api_key`...): seetok never uses credentials.

## Locations

| Item | Linux | macOS |
|------|-------|-------|
| Config | `$XDG_CONFIG_HOME/seetok/seetok.yaml` (default `~/.config/seetok/seetok.yaml`) | `~/Library/Application Support/seetok/seetok.yaml` |
| User prices | `prices.yaml` next to the config | same |
| Data dir (catalog, caches, snapshots, runtime file) | `~/seetok/` | `~/seetok/` |

## Global flags

| Flag | Env | Config | Default |
|------|-----|--------|---------|
| `--config` | `SEETOK_CONFIG` | | see above |
| `--data-dir` | `SEETOK_DATA_DIR` | `data_dir` | `~/seetok` (self-healing: deleted parts are rebuilt) |
| `--catalog` | `SEETOK_CATALOG` | | `<data dir>/catalog.db` |
| `--log-level` | `SEETOK_LOG_LEVEL` | `log_level` | `error` (`debug`, `info`, `warn`); the dashboard URL is printed whatever the level |
| `--log-format` | `SEETOK_LOG_FORMAT` | `log_format` | `json` (`text`) |
| `--log-file` | `SEETOK_LOG_FILE` | `log_file` | `/tmp/seetok.log` (a regular file of yours, `0600`; stdout in a container unless set) |
| `--quiet` | | | off (only errors) |
| `--timezone` | `SEETOK_TIMEZONE` | `timezone` | system zone |
| `--currency` | `SEETOK_CURRENCY` | `currency.display` | `USD` |
| `--offline` | `SEETOK_OFFLINE=1` | `network: off` | off |
| `-v`, `--version` | | | |

## Sources

| Flag | Env | Config |
|------|-----|--------|
| `--tools claude-code,opencode,cursor` | `SEETOK_TOOLS` | `sources.<id>.enabled` |
| `--no-default-paths` | `SEETOK_NO_DEFAULT_PATHS=1` | `sources.<id>.default_paths: false` |
| `--claude-path` (repeatable) | `SEETOK_CLAUDE_PATHS` (colon-separated) | `sources.claude-code.paths` |
| `--opencode-path` | `SEETOK_OPENCODE_PATHS` | `sources.opencode.paths` |
| `--cursor-path` | `SEETOK_CURSOR_PATHS` | `sources.cursor.paths` |
| `--parse-workers` | | default `min(8, CPUs)` |

Custom paths are **added** to the default paths unless default paths are turned off. When a flag is given, the env and config paths of that tool are ignored (and env wins over config).

## Server flags (seetok, watch, serve)

| Flag | Env | Default |
|------|-----|---------|
| `--listen` | `SEETOK_LISTEN` | `127.0.0.1:8742` (next 20 ports tried when busy and not set explicitly) |
| `--refresh-interval` (seetok, watch) | `SEETOK_REFRESH_INTERVAL` | `5m` (minimum `10s`, `0` = manual only) |
| `--foreground` (seetok) | `SEETOK_FOREGROUND=1` | off: `seetok` starts in the background and gives the terminal back; `seetok watch` is always in the foreground |
| `--metrics-listen` | | empty (`/metrics` on the main listener) |
| `--max-concurrent-requests` | | `32` |
| `--project-names` | | `basename` |
| `--token-file` | `SEETOK_TOKEN_FILE` | a new random token at every start (a fixed token read once from a file, at least 32 characters) |
| `--allowed-hosts` | | none (extra `Host` names beyond loopback) |

`SEETOK_CONTAINER=1` (set in the Docker image) tells seetok it runs in a container: the default run stays in the foreground and logs go to stdout, where `docker logs` reads them. seetok also detects `/.dockerenv` and `/run/.containerenv`; `SEETOK_CONTAINER=0` turns the detection off.

## Command flags

| Command | Flags |
|---------|-------|
| `export` | `--format html\|json`, `--out`, `--from`, `--to` (days, inclusive, in `--timezone`), `--tools`, `--project-names` (`hash` default), `--anonymize` (ordinal session, project and source ids), `--private` (mode `0600` instead of `0644`), `--title`, `--collect` |
| `collect` | `--summary`, `--json`, `--period day\|week\|month` |
| `prices show` | `--unknown`, `--json` |
| `prices update` | `--fx` |
| `catalog backup` | `--out` (written `0600`; the whole catalog, see [privacy](privacy.md#what-exports-and-backups-still-reveal)) |
| `catalog restore` | `--from` |
| `catalog verify` | `--json` |
| `catalog rebuild` | `--yes` |
| `catalog delete` | `--yes` (delete all history: catalog and leftover snapshots; see [privacy](privacy.md#deleting-your-history)) |
| `doctor` | `--json` |
| `update` | `--check` (only check for a new release), `--yes` (update without asking); refused with `--offline` |
| `stop` | none (stops the seetok running in the background) |
| `healthcheck` | `--url`, `--timeout` (default `2s`) |
| `version` | `--json` |

## Configuration file

A complete example, validated by a test: [examples/seetok.yaml](examples/seetok.yaml).

```yaml
data_dir: /home/me/.local/share/seetok
timezone: America/Sao_Paulo
week_start: monday
currency:
  display: BRL
sources:
  claude-code:
    paths: ["/mnt/backup/old-laptop/.claude"]
projects:
  aliases:
    /home/me/git/secret-client: "client-a"
catalog:
  retention: 730d
```
