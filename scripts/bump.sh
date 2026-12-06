#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Bump VERSION (patch|minor|major) and open a new CHANGELOG section.
set -euo pipefail
cd "$(dirname "$0")/.."
IFS=. read -r ma mi pa < VERSION
case "${1:-}" in
  patch) pa=$((pa + 1)) ;;
  minor) mi=$((mi + 1)); pa=0 ;;
  major) ma=$((ma + 1)); mi=0; pa=0 ;;
  *) echo "usage: bump.sh patch|minor|major" >&2; exit 2 ;;
esac
echo "$ma.$mi.$pa" > VERSION
scripts/sync-version.sh
