#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Extract every ```mermaid block of the Markdown files and render it with the
# pinned mermaid-cli image. Any render error fails.
set -euo pipefail
cd "$(dirname "$0")/.."
image=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
n=0
while IFS= read -r -d '' f; do
  awk -v out="$work" -v base="$(echo "$f" | tr '/.' '__')" '
    /^```mermaid/ {inb=1; i++; file=out "/" base "_" i ".mmd"; next}
    /^```/ && inb {inb=0; next}
    inb {print > file}' "$f"
done < <(find . -name '*.md' -not -path '*/node_modules/*' -not -path './dist/*' -print0)
chmod -R a+rwX "$work"
for m in "$work"/*.mmd; do
  [[ -e "$m" ]] || continue
  n=$((n + 1))
  docker run --rm -u "$(id -u):$(id -g)" -v "$work:/data" "$image" -i "/data/$(basename "$m")" -o "/data/$(basename "$m").svg" >/dev/null
done
echo "mermaid-validate: $n diagrams rendered"
