# Web UI

<!-- TOC -->

- [Web UI](#web-ui)
  - [Collection times](#collection-times)
  - [Views](#views)
  - [Numbers explained](#numbers-explained)
  - [Filters](#filters)
  - [Export a view](#export-a-view)
  - [Keyboard](#keyboard)
  - [Design](#design)
  - [Empty states](#empty-states)

<!-- TOC -->

The same app runs in the live dashboard and in the offline export. It makes no network request outside the seetok server that served it (exports: none at all). In the live dashboard every request carries the session token taken from the address seetok printed ([server mode](server-mode.md#session-token)).

The UI is written in strict TypeScript (`web/src/`), with no framework, and bundled by esbuild at development time into the committed `web/dist/app.js`, which the binary embeds: nothing is built or downloaded at runtime.

![Sources view with the friendly cards](images/sources-dark.png)

## Collection times

In the live dashboard, next to the **Refresh now** button, the top bar shows:

- **Last collection**: when the last collection finished and how long ago ("collecting now…" while one runs).
- **Next collection**: when the next scheduled collection starts and a countdown ("manual only" with `--refresh-interval 0`).

![Top bar of the live dashboard: last and next collection with the countdown, next to Refresh now](images/live-topbar-dark.png)

Times are in your browser's time zone. The countdown and the "ago" text update every second. The page checks the server again right after the scheduled time and, when a collection brings new data, redraws the dashboard by itself: no reload (`F5`) is needed. The schedule does not move when you press **Refresh now**: the next scheduled collection still runs at the time shown. `seetok serve` shows only the last collection; the offline export shows when it was generated.

## Views

| View | What it shows |
|------|---------------|
| Overview | key figures, tokens and cumulative cost over time, top models, projects and tools, activity by hour |
| Timeline | hour/day/week/month, grouped by token type, tool, provider, model or project |
| Tools, Providers, Models, Projects | ranked tables with sparklines; click a row to filter the overview |
| Sessions | every conversation with duration, models, tokens and cost; click for details |
| Sources | one card per tool: status, format, where the data was found, counters, skipped records |
| About | version, license, price table and its layers, currency rate, timezone, privacy statement |

Every chart has a **View as table** button.

## Numbers explained

- **Total tokens** = input + output + cache read + cache write. Reasoning is shown separately and is already part of the output when the tool says so.
- **Estimated cost** at list prices; `≥` means part of it had no price; "price unknown" means the model has no price at all.
- **Active hours**: hours with at least one model call. **Burn rate**: tokens (and cost) per active hour.
- **Cache hit ratio**: cache read divided by the whole prompt (input + cache read + cache write).
- **Activity only**: the tool reports no billed tokens (Cursor).

## Filters

Date presets (today, 7 days, 30 days, this month, last month, all, custom), tool, provider, model and project. The state lives in the address (`#v=overview&p=30d&tool=...`), so Back/Forward and reload keep it.

## Export a view

The download button in the top bar (or `e`) opens **Export this view**. It saves the numbers of the current view, with its filters, as JSON, built in the browser (no request). The dialog reminds you that the file has no prompts or code but does show when you worked, models, costs and project names.

Tick **Anonymize** to replace project names, project ids and session ids by `project-1`, `session-1`, ..., the same rewrite as `seetok export --anonymize` ([privacy](privacy.md#anonymized-exports)). Totals stay the same, the file is named `seetok-<view>-anonymized.json` and carries `"anonymized": true`. The browser remembers the choice for the next export. On a dashboard exported with `--anonymize` the box is already ticked and locked.

## Keyboard

| Key | Action |
|-----|--------|
| `1` to `9` | switch view |
| `t` | switch theme |
| `r` | refresh now (live dashboard) |
| `e` | export the current view as JSON (asks whether to anonymize) |
| `?` | shortcuts |

## Design

Material 3 color roles, typography, shape, elevation, motion and state tokens, generated from the logo's violet and committed as CSS. Dark theme first, light theme one click away (remembered in the browser). System fonts only. Chart colors reach 3:1 contrast on both themes; `prefers-reduced-motion` is respected; focus is always visible; the layout works down to phone width.

## Empty states

| Situation | Card |
|-----------|------|
| Tool not found | "Claude Code was not found on this computer" with where seetok looked and how to add a path |
| Installed, no data | "OpenCode is installed but has no usage data yet" |
| No data in the period | a hint to choose "All" |
| Unknown format | run `seetok doctor` and open an issue |
| Permission denied or error | the sanitized reason and `seetok doctor` |
