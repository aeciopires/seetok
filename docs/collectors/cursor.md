# Cursor collector

<!-- TOC -->

- [Cursor collector](#cursor-collector)
  - [Activity, not billed usage](#activity-not-billed-usage)
  - [Where seetok looks](#where-seetok-looks)
  - [Queries](#queries)
  - [What it never reads](#what-it-never-reads)

<!-- TOC -->

## Activity, not billed usage

Cursor does not store billed token usage locally: the token counts in its database are zero on current versions. seetok reads **only local data** (decision D5), so for Cursor the dashboard shows **activity**: conversations, assistant turns, models and the context-window peak. These events are marked `not_billable` and never priced. seetok sends no request to `cursor.com` and uses no Cursor credential.

When a bubble does carry both token counts above zero (older versions), seetok shows them as tokens, still without a price.

## Where seetok looks

| Path | OS |
|------|----|
| `~/.config/Cursor/User/globalStorage/state.vscdb` | Linux (observed on 3.32.25) |
| `$XDG_CONFIG_HOME/Cursor/User/globalStorage/state.vscdb` | Linux |
| `~/Library/Application Support/Cursor/User/globalStorage/state.vscdb` | macOS (community docs; **probed** by unit tests with a fake home, not natively verified on macOS before 1.0.0, R7) |

The macOS path is resolved by the same code as on Linux and checked by a unit test with a fake home directory, but nobody has run seetok against a real Cursor install on a Mac yet. If it does not find your data, pass the path with `--cursor-path` and open an issue with the `seetok doctor` output (it contains no conversation data). See the [compatibility matrix](compatibility.md#by-operating-system).

Projects come from `User/workspaceStorage/<id>/workspace.json` (only the `folder` field). Add paths with `--cursor-path`, `SEETOK_CURSOR_PATHS` or `sources.cursor.paths`; a path may be `state.vscdb`, `globalStorage`, `User` or Cursor's configuration root.

Official docs: <https://docs.cursor.com/>.

## Queries

Exactly these statements, on a private snapshot copy (a test records every statement):

```sql
SELECT composerId, workspaceId, createdAt, lastUpdatedAt, isSubagent FROM composerHeaders
SELECT key, value FROM cursorDiskKV WHERE key LIKE 'composerData:%'
SELECT key, value FROM cursorDiskKV WHERE key LIKE 'bubbleId:%'
```

From `composerData` only `_v`, `composerId`, `createdAt`, `lastUpdatedAt`, `modelConfig.modelName`, `modelConfig.selectedModels[].modelId`, `contextTokensUsed`, `contextTokenLimit` and `unifiedMode` are decoded; from bubbles only `bubbleId`, `type`, `createdAt`, `tokenCount` and `requestId`.

## What it never reads

`ItemTable` (it holds `secret://` entries and `cursorAuth/*` tokens) is never queried. Text, rich text, names, subtitles and conversation state are never decoded.
