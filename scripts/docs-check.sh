#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Every Markdown file has the TOC markers; relative links point to files.
set -euo pipefail
cd "$(dirname "$0")/.."
status=0
while IFS= read -r -d '' f; do
  if [[ $(grep -c '^<!-- TOC -->$' "$f") -lt 2 ]]; then echo "missing TOC markers: $f"; status=1; fi
  dir=$(dirname "$f")
  while IFS= read -r link; do
    target=${link%%#*}
    [[ -z "$target" ]] && continue
    [[ -e "$dir/$target" ]] || { echo "broken link in $f: $link"; status=1; }
  done < <(grep -oE '\]\([^)]+\)' "$f" | sed -E 's/^\]\(//; s/\)$//' | grep -vE '^(https?:|mailto:|#)' || true)
done < <(find . -name '*.md' -not -path '*/node_modules/*' -not -path './testdata/*' -not -path './dist/*' -print0)
[[ $status -eq 0 ]] && echo "docs-check: ok"
exit "$status"
