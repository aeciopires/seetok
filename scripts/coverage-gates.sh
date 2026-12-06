#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Coverage gates (plan 8.1, maintainer 2026-12-06): every domain package
# (internal/collectors/..., internal/aggregate, internal/pricing) >= 85%, the
# whole module >= 75%. A block counts as covered if any test binary hit it.
set -euo pipefail
profile=$1
awk '
  NR == 1 { next }
  {
    split($0, a, " "); key = a[1]; n = a[2]; c = a[3]
    if (!(key in stmts)) { stmts[key] = n; hit[key] = 0 }
    if (c > 0) hit[key] = 1
  }
  END {
    for (k in stmts) {
      file = k; sub(/:.*/, "", file); pkg = file; sub(/\/[^\/]*$/, "", pkg)
      tot[pkg] += stmts[k]; total += stmts[k]
      if (hit[k]) { cov[pkg] += stmts[k]; covered += stmts[k] }
    }
    fail = 0
    for (p in tot) {
      if (p ~ /internal\/collectors\// || p ~ /internal\/aggregate$/ || p ~ /internal\/pricing$/) {
        pct = 100 * cov[p] / tot[p]
        status = (pct >= 85) ? "ok" : "FAIL"
        if (pct < 85) fail = 1
        printf "%-6s %5.1f%%  %s (domain, minimum 85%%)\n", status, pct, p
      }
    }
    pct = 100 * covered / total
    printf "%-6s %5.1f%%  whole module (minimum 75%%)\n", (pct >= 75 ? "ok" : "FAIL"), pct
    if (pct < 75) fail = 1
    exit fail
  }' "$profile" | sed 's#github.com/aeciopires/seetok/##'
