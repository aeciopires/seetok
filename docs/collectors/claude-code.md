# Claude Code collector

<!-- TOC -->

- [Claude Code collector](#claude-code-collector)
  - [Where seetok looks](#where-seetok-looks)
  - [What it reads](#what-it-reads)
  - [Fields used](#fields-used)
  - [What it never reads](#what-it-never-reads)
  - [Retention](#retention)
  - [Status cards](#status-cards)

<!-- TOC -->

## Where seetok looks

| Path | Status |
|------|--------|
| `$CLAUDE_CONFIG_DIR/projects/` | documented override |
| `~/.claude/projects/` | documented default |
| `~/.config/claude/projects/` (Linux) | used by some community tools; probed |

Add paths with `--claude-path`, `SEETOK_CLAUDE_PATHS` (colon-separated) or `sources.claude-code.paths` in `seetok.yaml`. A path may be the tool root (a copied `~/.claude`), the `projects` folder, one project folder or a single `.jsonl` file.

Official docs: <https://code.claude.com/docs/en/claude-directory>.

## What it reads

Only `projects/<project>/<session>.jsonl` and `projects/<project>/<session>/subagents/agent-*.jsonl`. Only lines with `"type": "assistant"` and a `message.usage` become events; streaming copies of the same response (same `message.id` and `requestId`) count once.

## Fields used

| Field | Use |
|-------|-----|
| `timestamp`, `sessionId`, `cwd`, `version`, `isSidechain` | time, session, project, format, subagent |
| `requestId`, `uuid`, `message.id` | idempotency key |
| `message.model` | model (`<synthetic>` placeholders are skipped) |
| `message.usage.input_tokens`, `output_tokens` | input, output (output already includes thinking) |
| `cache_read_input_tokens` | cache reads |
| `cache_creation.ephemeral_5m_input_tokens` / `ephemeral_1h_input_tokens` | cache writes by TTL (older lines: `cache_creation_input_tokens`, priced as 5-minute writes) |
| `output_tokens_details.thinking_tokens` | reasoning (informative; never added to output) |
| `server_tool_use.web_search_requests` | web searches ($10 per 1,000 on the Claude API) |
| `service_tier`, `speed`, `inference_geo` | price modifiers (fast mode, US-only inference) |

## What it never reads

Message content, tool inputs and results, attachments, titles, `history.jsonl`, `paste-cache/`, `file-history/`, `shell-snapshots/`, `session-env/`, `settings.json`, `.credentials.json`, `stats-cache.json`. A test creates all of them and checks they are never opened.

## Retention

Claude Code deletes transcripts after `cleanupPeriodDays` (default 30). seetok keeps the events in its catalog (`~/seetok` by default), so the history stays after the transcripts are gone. If the catalog is deleted, seetok rebuilds it from the transcripts that still exist.

## Status cards

| Status | Meaning |
|--------|---------|
| collecting | data found and read |
| installed, no data | `claude` or `~/.claude` exists, but there are no transcripts yet |
| not installed | nothing found; add a path if your data is elsewhere |
| unsupported format | every line had an unknown structure: run `seetok doctor` and open an issue |
