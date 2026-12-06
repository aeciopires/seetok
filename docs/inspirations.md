# Inspirations

<!-- TOC -->

- [Inspirations](#inspirations)
  - [Projects](#projects)
  - [Clean-room statement](#clean-room-statement)

<!-- TOC -->

seetok re-implements, from scratch in Go, ideas found in the projects below. **No code, templates, CSS, JavaScript, icons, wording, documentation or test fixtures were copied.** Licenses were read from each repository on 2026-12-05 and 2026-12-06.

## Projects

| Project | License | Ideas that inspired seetok |
|---------|---------|----------------------------|
| [claude-cortex](https://github.com/Matheus904-12/claude-cortex) | MIT | a single Go binary with an embedded UI on loopback; polling-based incremental reading of growing transcripts; collapsing streaming copies of one response; cost per response |
| [ccusage](https://github.com/ccusage/ccusage) | MIT | daily, monthly and session reports; per-model breakdown; separate cache read and write; `--json`; `--timezone`; user price overrides; offline mode with cached prices; grouping by project |
| [tokscale](https://github.com/junhoyeo/tokscale) | unclear (`LICENSE` says MIT, README badge says MIT + AGPL-3.0); treated as AGPL-3.0 | from its README only (source never opened): one normalized event model for every tool; price resolution order (override, exact id, alias, provider prefix, unknown) |
| [Claude-Code-Usage-Monitor](https://github.com/Maciek-roboblog/Claude-Code-Usage-Monitor) | MIT | burn rate per active hour; keeping history after the tool deletes its transcripts |
| [CodexBar](https://github.com/steipete/CodexBar) | MIT | documentation only: where Cursor keeps its local database on macOS (R7) |
| [aiusage-core](https://github.com/RandomCodeSpace/aiusage-core) | MIT | documentation only: OpenCode data directory variables (R2, R4) |

## Clean-room statement

Features were implemented from the seetok plan, the tools' public documentation and data formats observed on the maintainer's own machine (field names and counts only). The test fixtures were written by hand for this project.
