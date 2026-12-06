#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Runs inside the e2e image (network none). Builds the offline export from the
# fixture catalog, then runs the Playwright specs in Chromium and Firefox.
set -euo pipefail
cd /src/test/e2e
# ESM resolution ignores NODE_PATH: expose the image's node_modules here.
ln -sfn /e2e/node_modules node_modules
W=.work
B=$W/seetok
src=(--no-default-paths --claude-path "$W/home/claude" --opencode-path "$W/home/opencode/sqlite-message"
  --opencode-path "$W/home/opencode/sqlite-session-message" --opencode-path "$W/home/opencode/legacy" --cursor-path "$W/home/cursor")
"$B" collect --offline --data-dir "$W/data" --timezone UTC --quiet "${src[@]}"
"$B" export --offline --data-dir "$W/data" --timezone UTC --quiet --out "$W/seetok.html"
"$B" export --offline --data-dir "$W/data" --timezone UTC --quiet --format json --out "$W/seetok.json"
export SEETOK_E2E_SRC="${src[*]}"
playwright test --config playwright.config.mjs "$@"
