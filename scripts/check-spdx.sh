#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Every Go source file starts with the SPDX identifier.
set -euo pipefail
cd "$(dirname "$0")/.."
missing=0
while IFS= read -r -d '' f; do
  if [[ "$(head -1 "$f")" != "// SPDX-License-Identifier: GPL-3.0-only" ]]; then
    echo "missing SPDX header: $f"
    missing=1
  fi
done < <(find . -name '*.go' -not -path './testdata/*' -not -path '*/node_modules/*' -print0)
exit "$missing"
