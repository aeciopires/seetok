# Troubleshooting

<!-- TOC -->

- [Troubleshooting](#troubleshooting)
  - [Start with doctor](#start-with-doctor)
  - [Common situations](#common-situations)

<!-- TOC -->

## Start with doctor

```bash
seetok doctor          # human-readable
seetok doctor --json   # for an issue (contains no prompts or code)
```

It shows every path probed and where it came from, whether each tool seems installed, the detected format, event counts, skipped records by reason, the catalog health, the price table and its refresh state, the currency rate and the network mode.

## Common situations

| Symptom | Cause | What to do |
|---------|-------|-----------|
| "not installed" but you use the tool | data in a non-default folder | `--claude-path`, `--opencode-path` or `--cursor-path` (or the `SEETOK_*_PATHS` variables) |
| History disappeared | the data directory (`~/seetok`) was deleted | seetok rebuilt it from the tools' files; days the tools no longer keep are gone |
| Old Claude Code days are missing | Claude Code deletes transcripts after 30 days | keep `~/seetok` (do not point `--data-dir` to a temporary folder) |
| "Session token required" | the page was opened without the `#token=...` part, or seetok restarted | open the address seetok printed; run `seetok` again to print it |
| "The price table could not be updated" | GitHub unreachable or a rejected file | nothing to do: the current table stays in use and seetok retries after 24 hours; `seetok prices update` forces a check |
| "price unknown" | a model without an official price (local or gateway models) | `seetok prices show --unknown`, then add it to `prices.yaml` |
| Cost shown as `≥` | a part of the call had no price | see [pricing](pricing.md#price-status) |
| Cursor shows no tokens | Cursor keeps no billed usage locally | expected: Cursor shows activity |
| "unsupported format" | a tool version changed its files | run `seetok doctor --json` and open an issue (template "Unsupported tool format") |
| "another seetok process is writing this catalog" | a `seetok collect` or `watch` is running | wait, or use `seetok serve` |
| Port 8742 busy | another program uses it | seetok picks the next free port and prints it; or `--listen 127.0.0.1:9000` |
| "unsafe data directory" | the folder is a symlink, owned by another user or writable by others | `chmod 700` it or choose another `--data-dir` |
| BRL amounts shown in USD | no PTAX rate yet (offline, or the BCB was unreachable) | `seetok prices update --fx`, or set a rate in `seetok.yaml` |
| A catalog from a newer seetok | schema newer than the binary | upgrade seetok, or `seetok catalog rebuild` |
| The catalog looks wrong | interrupted run or disk issue | `seetok catalog verify`, then `seetok catalog rebuild` |
