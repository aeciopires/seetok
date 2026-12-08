# Privacy

<!-- TOC -->

- [Privacy](#privacy)
  - [In one sentence](#in-one-sentence)
  - [The rules (not configurable)](#the-rules-not-configurable)
  - [Project names](#project-names)
  - [What exports and backups still reveal](#what-exports-and-backups-still-reveal)
  - [Anonymized exports](#anonymized-exports)
  - [Files seetok writes](#files-seetok-writes)
  - [Deleting your history](#deleting-your-history)
  - [How it is tested](#how-it-is-tested)

<!-- TOC -->

## In one sentence

seetok reads counts, not words: it extracts token counts, models, timestamps, session ids and working directories, and nothing of what you or the AI wrote.

## The rules (not configurable)

No flag, configuration key or environment variable turns these off.

1. **Metadata only.** Decoders declare only metadata fields; content fields do not exist in the code.
2. **Never stored, exported, logged, served or sent**: message text, thinking, tool inputs and outputs, file contents, diffs, attachments, conversation titles or summaries, git branches, URLs, environment snapshots, account ids, emails, hostnames.
3. **Logs** contain ids, offsets and skip reasons, never a record or an error message that could quote input. Paths are logged only at debug level, with your home shown as `~`.
4. **No credentials** are ever read, asked for, stored or sent. Cursor's `ItemTable` (secrets and auth tokens) is never queried.
5. **Never-read files**: Claude Code's `history.jsonl`, `paste-cache/`, `file-history/`, `.credentials.json` and the like are never opened.
6. **Read-only sources**: nothing in the tools' folders is ever written, renamed, locked or touched.
7. **Network**: no telemetry and no automatic update check. Only seetok's published price table on GitHub and, for BRL, the Banco Central do Brasil are contacted, with plain `GET`s that carry nothing about you; GitHub Releases is contacted only when you run `seetok update`. Your machine never contacts the providers' pricing pages. `--offline` turns them off.
8. **Session token**: the dashboard's data routes need the per-start token, so other users and programs that can reach the port cannot read your usage.

## Project names

| Mode | Example | Default for |
|------|---------|-------------|
| `hash` | `project-3f2a9c1e` | `seetok export` |
| `basename` | `my-app` | the dashboard on `127.0.0.1` |
| `full` | `/home/me/git/my-app` | opt-in only |

An alias always wins (`projects.aliases` in `seetok.yaml`), except in an [anonymized export](#anonymized-exports).

## What exports and backups still reveal

Exports and backups never contain a prompt, an answer, code or a secret. They are still **personal data**, so share them on purpose:

| What | Export (`seetok export`) | Backup (`seetok catalog backup`) |
|------|--------------------------|----------------------------------|
| When you worked (timestamps by hour, session start and end) | yes | yes, per model call |
| Which tools, providers and models you used, token counts and estimated cost | yes | yes |
| Project names | per `--project-names` (`hash` by default; `basename` and `full` show names and paths) | absolute project paths, always |
| The tools' own session ids | yes (inside the session ids), unless `--anonymize` | yes |
| The tools' message and request ids | no | yes |
| Tool versions, source formats, skip counters | yes | yes |

A hashed project name (`project-3f2a9c1e`) is the same in every export, so two exports can be linked to each other, and someone who knows a path can check whether it is in the file. Timestamps and costs can say a lot about your work habits or your employer's projects. A backup is the whole catalog: treat it like the data directory.

## Anonymized exports

`seetok export --anonymize` (or `anonymize=1` on `/api/v1/export`, or the **Anonymize** box of the dashboard's "Export this view" dialog, see [web UI](web-ui.md#export-a-view)) replaces, inside the file:

- session ids (which carry the tools' native session ids) by `session-<n>`, numbered by start time;
- project ids and names, aliases included, by `project-<n>`;
- source ids by `source-<n>`.

Every total, chart and table stays the same, and `meta.anonymized` is `true`. Message and request ids are never in an export, anonymized or not. Timestamps, tools, providers, models, counts and costs are kept: they are the data you are sharing.

## Files seetok writes

| File | Mode | Content |
|------|------|---------|
| `<data dir>/` (default `~/seetok`) | `0700`, owned by you, never a symlink | everything below |
| `catalog.db` (+ `-wal`, `-shm`, locks) | `0600` | usage metadata, project paths |
| `prices.cache.yaml` (+ `.meta.json`), `fx.cache.json` | `0600` | the published price table and exchange rates |
| `snapshots/` | `0700` | temporary copies of SQLite sources, deleted after reading |
| `instance.json` | `0600` | pid, URL and session token of the running instance |
| exports (`seetok.html`, `.json`) | `0644`, or `0600` with `--private` | aggregated metadata, hashed project names by default |
| backups (`catalog backup --out`) | `0600` (created `0600` before the copy starts) | the whole catalog |

Exports are written `0644` **on purpose**: they are meant to be shared (attached, published, opened by another user). When an export is only for you, or it shows project names (`--project-names basename|full`), use `seetok export --private` to write it `0600`. An export that overwrites an existing file keeps that file's mode unless `--private` is given. Backups are always `0600`.

## Deleting your history

```bash
seetok catalog delete        # asks you to type yes
seetok catalog delete --yes  # no question (scripts)
```

It deletes the catalog (with its `-wal` and `-shm` files) and any leftover snapshot copies, and is refused while another seetok has the catalog open. It does not touch the AI tools' files, your backups, your exports or the price and exchange-rate caches. The next seetok run collects again whatever the tools still keep; to stop collecting a tool, set `sources.<id>.enabled: false` or pass `--tools`. To remove everything seetok wrote, delete the data directory (`~/seetok` by default) and your backups and exports.

## How it is tested

- **Canary suite**: every text field of every fixture holds a `SEETOK_CANARY_<n>` marker. After collecting, exporting in every mode, calling every API endpoint, `/metrics`, `doctor` and logging at debug level, a test scans the catalog bytes (including the WAL) and every output: no marker may appear.
- **Never-opened files** and **SQL allow-list** tests record every open and every statement.
- **Sources untouched**: every fixture file is hashed (content, mode, mtime) before and after normal, incremental and canceled runs.
- **Network**: a test transport fails on any host outside the allow-list, on cookies or `Authorization`, and on any request with `--offline`.

Run them with `make test-privacy`.
