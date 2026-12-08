# Getting started

<!-- TOC -->

- [Getting started](#getting-started)
  - [The idea in one picture](#the-idea-in-one-picture)
  - [First run](#first-run)
  - [Keep your history](#keep-your-history)
  - [Share a report](#share-a-report)
  - [Show costs in another currency](#show-costs-in-another-currency)
  - [Point seetok at other folders](#point-seetok-at-other-folders)
  - [Next steps](#next-steps)

<!-- TOC -->

## The idea in one picture

seetok is like a **utility meter reader**. Your AI tools are the meters: they already write down every model call on your computer. seetok walks by, reads the numbers, writes them in its own notebook (the **catalog**) and multiplies them by the **tariff sheet** (the price table). It never opens the meters' covers: it does not change or delete anything.

```mermaid
flowchart LR
  A[AI tools write their usage files] -->|read-only| B[seetok collects]
  B --> C[(catalog: seetok's notebook)]
  D[price table: the tariff sheet] --> B
  C --> E[dashboard in your browser]
  C --> F[seetok.html you can share]
```

## First run

Install seetok first ([install](install.md)), then:

```bash
seetok
```

Output:

```text
Dashboard: http://127.0.0.1:8742/#token=3f9c...e41a
seetok runs in the background (PID 41235). Logs: /tmp/seetok.log. Stop it with: seetok stop
```

seetok gives the terminal back and keeps running in the background. Open the whole address in your browser. The `#token=...` part is a session key created at every start, like Jupyter Notebook's: it stays in your browser (it is never sent in a request line or logged) and keeps your usage data away from other users and programs on this computer. The page removes it from the address bar at once. The first collection runs in the background; the page shows a progress bar and fills in when it ends. After that seetok checks for new data every 5 minutes (`--refresh-interval`); the top bar shows when the last collection ran and counts down to the next one, and the page updates by itself ([web UI](web-ui.md#collection-times)). The **Refresh now** button collects immediately.

If port 8742 is busy, seetok uses the next free one and prints it. If seetok is already running, a second `seetok` prints the running address (with its token) and exits. Lost the address? Run `seetok` again.

To stop it: `seetok stop`. To keep it attached to the terminal instead (stop with `Ctrl+C`): `seetok --foreground`. Only errors are logged, in `/tmp/seetok.log`; `--log-level info` logs more, and `--log-file` (or `SEETOK_LOG_FILE`, or `log_file` in `seetok.yaml`) moves the file ([observability](observability.md#logs)).

## Keep your history

seetok keeps its notebook in `~/seetok` (created with mode `0700`). It keeps history after the tools delete their own files (Claude Code deletes transcripts after 30 days).

The folder heals itself: delete it, or any file in it, and the next run rebuilds everything from the tools' files that still exist. Only history that existed solely in the deleted catalog is lost. To erase the history on purpose, run `seetok catalog delete` (it asks you to type `yes`). To use another folder: `seetok --data-dir /path` or `data_dir:` in the configuration file ([configuration](configuration.md)).

## Share a report

```bash
seetok export --out report.html
```

`report.html` is a single file with everything inside: it works offline, makes no network request, and shows projects as `project-3f2a9c1e` instead of their paths. Use `--project-names basename` to show folder names.

It has no prompt or code, but it does show when you worked, which models you used and what it cost. Add `--anonymize` to replace session and project ids too, and `--private` to keep the file readable only by you (`0600`; exports are `0644` by default because they are meant to be shared). See [what exports still reveal](privacy.md#what-exports-and-backups-still-reveal).

## Show costs in another currency

```bash
seetok --currency BRL
```

The BRL rate comes from the Banco Central do Brasil (PTAX), refreshed at most every 6 hours. For other currencies, set your own rate ([pricing](pricing.md#currency)).

## Point seetok at other folders

seetok looks in each tool's default folders. To add a copy (for example from an old laptop):

```bash
seetok --claude-path /mnt/backup/old-laptop/.claude
```

Use `--no-default-paths` to read only the folders you give.

## Next steps

- What each number means: [web UI](web-ui.md)
- Why a cost is "price unknown": [pricing](pricing.md)
- Something looks wrong: [troubleshooting](troubleshooting.md)
