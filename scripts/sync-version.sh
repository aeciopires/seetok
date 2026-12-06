#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Propagate VERSION to the Dockerfile defaults and the CHANGELOG section.
set -euo pipefail
cd "$(dirname "$0")/.."
v=$(tr -d '[:space:]' < VERSION)
sed -i.bak -E "s/^ARG VERSION=.*/ARG VERSION=$v/" Dockerfile && rm -f Dockerfile.bak
if ! grep -q "^## \[$v\]" CHANGELOG.md; then
  awk -v v="$v" 'BEGIN{done=0} /^## \[/ && !done {print "## [" v "] - Unreleased\n"; done=1} {print}' CHANGELOG.md > CHANGELOG.md.tmp
  mv CHANGELOG.md.tmp CHANGELOG.md
fi
echo "sync-version: $v"
