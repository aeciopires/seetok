#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Check (never install) Docker, make, mise and every pinned image given as
# arguments by `make check-deps`.
set -euo pipefail
cd "$(dirname "$0")/.."
ok=1
for bin in docker make mise git; do
  if command -v "$bin" >/dev/null; then echo "found   $bin"; else echo "MISSING $bin"; ok=0; fi
done
for img in "$@"; do
  if docker image inspect "$img" >/dev/null 2>&1; then echo "found   ${img%@*}"; else echo "MISSING ${img%@*} (make install-deps)"; ok=0; fi
done
missing=$(mise ls --current --missing 2>/dev/null || true)
if [[ -n "$missing" ]]; then echo "MISSING mise tools (mise install)"; ok=0; else echo "found   mise tools"; fi
[[ $ok -eq 1 ]]
