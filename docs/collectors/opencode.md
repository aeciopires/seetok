# OpenCode collector

<!-- TOC -->

- [OpenCode collector](#opencode-collector)
  - [Where seetok looks](#where-seetok-looks)
  - [Stores and formats](#stores-and-formats)
  - [Fields used](#fields-used)
  - [Reasoning tokens](#reasoning-tokens)
  - [How the 2.4.5 layout was verified](#how-the-245-layout-was-verified)
  - [Known gaps](#known-gaps)
  - [Read-only access](#read-only-access)

<!-- TOC -->

## Where seetok looks

| Path | Status |
|------|--------|
| `$OPENCODE_DB` (file) | third-party docs |
| `$OPENCODE_DATA_DIR/` | third-party docs |
| `$XDG_DATA_HOME/opencode/` | third-party docs |
| `~/.local/share/opencode/` | Linux default (observed with 2.4.5); macOS likely |
| `~/Library/Application Support/opencode/` (macOS) | inferred; **probed** by unit tests with a fake home, not natively verified on macOS before 1.0.0 (R4) |

On macOS both directories are probed, so whichever OpenCode uses is found; `seetok doctor` lists what was found. A macOS user who runs `seetok doctor` and reports which path matched moves R4 to community-verified in the [compatibility matrix](compatibility.md#by-operating-system).

Add paths with `--opencode-path`, `SEETOK_OPENCODE_PATHS` or `sources.opencode.paths`. Inside a data directory seetok uses `opencode.db` (or the first `opencode-*.db`) and the legacy tree `storage/message/`.

Official docs: <https://opencode.ai/docs/>.

## Stores and formats

Formats are detected from the schema (`PRAGMA table_info`), never from version numbers:

| Format label | Detection | Rows read |
|--------------|-----------|-----------|
| `opencode-json/legacy` | `storage/message/<session>/msg_*.json` | assistant messages |
| `opencode-sqlite/message` | table `message(id, session_id, data)` | assistant messages in `data` |
| `opencode-sqlite/session_message` | table `session_message(session_id, type, data)` | `type = 'assistant'` |

On OpenCode 2.4.5 the database has `session_message` (with `id`, `seq`, `time_created`, `time_updated`), `session_v2` and `project`, and **no** `message` table. Its `data` JSON carries neither `id`, `role` nor `path`: the message id comes from the `id` column (the `rowid` is used only by layouts without that column, and then `data.id` is required), the role from the `type` column, and the project from `project.worktree` (or `session_v2.directory` when the project row is missing or its worktree is `/`).

All stores present are read; the message id is shared across stores, so nothing is counted twice. Records whose provider is `ollama` are skipped (`unsupported_provider`): seetok has no Ollama support.

## Fields used

`id`, `sessionID` (or the `session_id` column), `role`/`type`, `time.created`/`time.completed`, `modelID`/`providerID` (or `model.id`/`model.providerID`), `tokens.input`, `tokens.output`, `tokens.reasoning`, `tokens.cache.read`, `tokens.cache.write` (priced as a 5-minute write), `cost` (kept as the tool-reported cost, never used as the estimate), `path.root`/`path.cwd` (project), `finish` (only to recognize failed requests).

From the session tables only `session_v2.id`, `session_v2.directory` and `project.worktree` are selected; titles, summaries and metadata are never read.

`tokens.input` is uncached input: OpenCode subtracts cache reads before writing it (verified on 2.4.5 with OpenAI-style providers; Anthropic's `input_tokens` is already uncached). seetok uses it as is.

## Reasoning tokens

Some OpenCode writers include reasoning in `output`, others do not (R3). seetok pins the rule per format from fixtures, never with a runtime guess:

| Format | Output includes reasoning? | Status |
|--------|----------------------------|--------|
| `opencode-json/legacy` | not verified | billed as output + reasoning |
| `opencode-sqlite/message` | not verified | billed as output + reasoning |
| `opencode-sqlite/session_message` | **no** (verified on 2.4.5) | billed as output + reasoning |

Until a format is verified against a real install, its events count `reasoning_semantics_unverified` in `doctor`, and the UI shows reasoning as its own column so no total changes silently. The `session_message` rule is pinned from the 2.4.5 writer; older 2.x writers of the same table are assumed to behave the same until a fixture says otherwise. Verifying another format means running that OpenCode version the same way (below); contributions are welcome.

## How the 2.4.5 layout was verified

On 2026-12-06 the OpenCode 2.4.5 Linux x64 release binary ran `opencode run` in Docker on an internal network (no internet) against a local mock endpoint, with a placeholder key and no real provider. The mock answered with fixed usage: input 1000 (300 of them cached), output 200 (50 of them reasoning), and 40 cache-creation tokens on the Anthropic protocol. OpenCode wrote:

| Provider protocol | `input` | `output` | `reasoning` | `cache.read` | `cache.write` |
|-------------------|---------|----------|-------------|--------------|---------------|
| OpenAI Responses (`openai`) | 700 | 150 | 50 | 300 | 0 |
| Chat Completions (`@ai-sdk/openai-compatible`) | 700 | 150 | 50 | 300 | 0 |
| Anthropic Messages (`anthropic`) | 1000 | 200 | 0 | 300 | 40 |

So `output` excludes reasoning (150 + 50 = the upstream 200) and `input` excludes cache reads. The tool-reported `cost` for `gpt-5.4` (0.004825 USD) equals seetok's estimate from the fixture price table, which cross-checks the rule. The fixture `testdata/opencode/sqlite-2.4.5` keeps the real schema, ids, timestamps and token counts, with paths anonymized and content replaced by privacy canaries.

To repeat it (for example after bumping `OPENCODE_VERSION` and its checksums in `tools.mk`):

```bash
make opencode-fixture
cat bin/opencode-fixture/<version>/report.txt
```

The target downloads the pinned release, checks its sha256, and runs the mock (`tools/opencodefixture`) and OpenCode in the pinned Go image on an internal Docker network. `report.txt` lists the stored counts with the verdicts (`output EXCLUDES reasoning`, `input excludes cache reads`, ...). `opencode-raw.sql` is the raw dump: it holds the mock prompts and session titles, so curate it into a fixture by hand (anonymize paths, replace content with `SEETOK_CANARY_<n>`) before committing anything.

## Known gaps

- **Auxiliary calls are not in the messages.** OpenCode also calls a small model to title each session. That call is added to the session totals in `session_v2` (`tokens_*`, `cost`) but has no `session_message` row, so seetok, which counts per message, reports less than OpenCode's session totals. In the 2.4.5 run the session totals were twice the single message.
- **Failed requests** are written as assistant rows with `finish: "error"` and no `tokens`; they are not usage and are skipped without a counter.

## Read-only access

The database and its `-wal` are copied with read-only opens into `<data dir>/snapshots/`, checked for changes during the copy (up to 3 attempts), queried with a fixed statement list and deleted. Nothing is written in OpenCode's directory.
