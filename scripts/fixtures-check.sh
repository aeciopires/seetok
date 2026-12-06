#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Fixtures hold no real home path, email address or token-like string.
set -euo pipefail
cd "$(dirname "$0")/.."
status=0
home_re="${HOME:-/nonexistent}"
check() {
  local what=$1 pattern=$2
  if grep -rIlE "$pattern" testdata --exclude-dir=pages --exclude='ptax-*.json'; then
    echo "fixtures-check: $what found in the files above" >&2
    status=1
  fi
}
if [[ -n "$home_re" && "$home_re" != "/" ]]; then
  if grep -rIlF "$home_re/" testdata; then echo "fixtures-check: the maintainer's home path found" >&2; status=1; fi
fi
check "an email address" '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'
check "a token-like string" '(sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{20,}\.)'
[[ $status -eq 0 ]] && echo "fixtures-check: ok"
exit "$status"
