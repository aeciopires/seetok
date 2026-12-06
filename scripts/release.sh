#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Maintainer release (decision D11): verify everything, date the CHANGELOG,
# commit and create the annotated tag <VERSION>. It never pushes.
set -euo pipefail
cd "$(dirname "$0")/.."
v=$(tr -d '[:space:]' < VERSION)
[[ -z "$(git status --porcelain)" ]] || { echo "release: working tree not clean" >&2; exit 1; }
git rev-parse -q --verify "refs/tags/$v" >/dev/null && { echo "release: tag $v exists" >&2; exit 1; }
make release-verify
today=$(date -u +%Y-%m-%d)
sed -i.bak -E "s/^## \[$v\] - Unreleased/## [$v] - $today/" CHANGELOG.md && rm -f CHANGELOG.md.bak
git add CHANGELOG.md
git commit -m "Release $v"
git tag -a "$v" -m "seetok $v"
echo "release: tagged $v. Next: git push origin main $v (see docs/release.md)"
