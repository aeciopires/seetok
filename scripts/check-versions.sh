#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# VERSION is the single source of truth; tools.mk is the single source of tool
# versions. Fail on any drift (plan 8.4, 8.1).
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "check-versions: $*" >&2; exit 1; }
v=$(tr -d '[:space:]' < VERSION)
[[ "$v" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "VERSION '$v' is not SemVer without prefix"
grep -q "^## \[$v\]" CHANGELOG.md || fail "CHANGELOG.md has no '## [$v]' section"
grep -q "^ARG VERSION=$v\$" Dockerfile || fail "Dockerfile ARG VERSION default is not $v"
mk() { awk -F':= *' -v k="$1" '$1 ~ "^"k" *$" {print $2}' tools.mk; }
go_v=$(mk GO_VERSION)
grep -q "^go $go_v\$" go.mod || fail "go.mod go directive is not $go_v"
grep -q "^go = \"$go_v\"" .mise.toml || fail ".mise.toml go is not $go_v"
grep -q "golangci-lint = \"$(mk GOLANGCI_LINT_VERSION)\"" .mise.toml || fail ".mise.toml golangci-lint drift"
grep -q "node = \"$(mk NODE_VERSION)\"" .mise.toml || fail ".mise.toml node drift"
grep -q "\"typescript\": \"$(mk TYPESCRIPT_VERSION)\"" web/package.json || fail "web/package.json typescript is not $(mk TYPESCRIPT_VERSION)"
grep -q "go-version: \"$go_v\"" .github/workflows/prices.yml || fail "prices.yml go-version is not $go_v"
grep -q "hadolint = \"$(mk HADOLINT_VERSION)\"" .mise.toml || fail ".mise.toml hadolint drift"
grep -q "shellcheck = \"$(mk SHELLCHECK_VERSION)\"" .mise.toml || fail ".mise.toml shellcheck drift"
golang_img=$(mk GOLANG_IMAGE | sed "s/\$(GO_VERSION)/$go_v/")
distroless_img=$(mk DISTROLESS_IMAGE)
grep -qF "ARG GOLANG_IMAGE=$golang_img" Dockerfile || fail "Dockerfile GOLANG_IMAGE default differs from tools.mk"
grep -qF "ARG DISTROLESS_IMAGE=$distroless_img" Dockerfile || fail "Dockerfile DISTROLESS_IMAGE default differs from tools.mk"
grep -q "go-version: \"$go_v\"" .github/workflows/ci.yml || fail "ci.yml go-version is not $go_v"
grep -E '^[A-Z_]+_IMAGE' tools.mk | grep -v '@sha256:' && fail "an image in tools.mk is not pinned by digest"
from=$(grep -E '^FROM ' test/e2e/Dockerfile)
# shellcheck disable=SC2016 # the literal ${PLAYWRIGHT_IMAGE} is expected
[[ "$from" == *'${PLAYWRIGHT_IMAGE}'* ]] || fail "test/e2e/Dockerfile must use the pinned PLAYWRIGHT_IMAGE"
echo "check-versions: ok (VERSION $v, Go $go_v)"
