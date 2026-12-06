#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Runs a real OpenCode release against a local mock LLM endpoint and reads back
# what it wrote (plan 7.4, R2, R3; docs/collectors/opencode.md). Everything runs
# in the pinned Go image: the mock (tools/opencodefixture) and OpenCode share an
# internal Docker network with no internet access, and the key is a placeholder,
# so no real provider is ever called.
#
# Usage: scripts/opencode-fixture.sh <golang image>
# Env:   OPENCODE_VERSION, OPENCODE_SHA256_AMD64, OPENCODE_SHA256_ARM64 (tools.mk),
#        OUT (default bin/opencode-fixture/<version>; must be inside the repo), GO_CACHE.
# Output in $OUT: opencode.db (copy), report.txt (counts and verdicts),
#        opencode-raw.sql (dump to curate by hand into testdata/opencode/).
set -euo pipefail
cd "$(dirname "$0")/.."
image=${1:?usage: $0 <golang image>}
ver=${OPENCODE_VERSION:?set OPENCODE_VERSION (tools.mk)}
out=${OUT:-bin/opencode-fixture/$ver}
gocache=${GO_CACHE:-$HOME/.cache/seetok-docker/go}
uidgid="$(id -u):$(id -g)"

case "$(docker version -f '{{.Server.Arch}}')" in
  amd64) asset=opencode-linux-x64.tar.gz; sum=${OPENCODE_SHA256_AMD64:?} ;;
  arm64) asset=opencode-linux-arm64.tar.gz; sum=${OPENCODE_SHA256_ARM64:?} ;;
  *) echo "opencode-fixture: unsupported Docker architecture" >&2; exit 1 ;;
esac

rm -rf "${out:?}/run"
mkdir -p "$out/dl" "$out/run/home" "$out/run/project" "$gocache"
abs=$(cd "$out" && pwd)
go_run=(docker run --rm -u "$uidgid" -e HOME=/tmp -v "$PWD:/src" -w /src -v "$gocache:/cache"
  -e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=0 "$image")

# 1. The release binary, verified against the pinned checksum.
if [[ ! -x "$out/dl/opencode" ]]; then
  echo "opencode-fixture: downloading OpenCode $ver ($asset)"
  # shellcheck disable=SC2016 # $1..$4 are expanded by the inner bash
  "${go_run[@]}" bash -euo pipefail -c '
    curl -fsSL -o "$1/$2" "https://github.com/anomalyco/opencode/releases/download/v$3/$2"
    echo "$4  $1/$2" | sha256sum -c --quiet -
    tar -xzf "$1/$2" -C "$1" opencode
    rm "$1/$2"' _ "$out/dl" "$asset" "$ver" "$sum"
fi

# 2. The mock and report tool.
"${go_run[@]}" go build -tags tools -o "$out/opencodefixture" ./tools/opencodefixture

# 3. Internal network (no internet) with the mock as host "mock".
net="seetok-ocfx-$$"
cleanup() {
  docker rm -f "$net-mock" >/dev/null 2>&1 || true
  docker network rm "$net" >/dev/null 2>&1 || true
}
trap cleanup EXIT
docker network create --internal "$net" >/dev/null
docker run -d --name "$net-mock" --network "$net" --network-alias mock -u "$uidgid" \
  -v "$abs/opencodefixture:/opencodefixture:ro" "$image" /opencodefixture mock -addr :8080 >/dev/null
for _ in $(seq 1 50); do
  docker exec "$net-mock" curl -fsS -o /dev/null http://localhost:8080/v1/models 2>/dev/null && break
  sleep 0.2
done

# 4. One provider per protocol, all pointed at the mock with a placeholder key.
cat > "$out/run/project/opencode.json" <<'JSON'
{
  "$schema": "https://opencode.ai/config.json",
  "autoupdate": false,
  "share": "disabled",
  "provider": {
    "openai": {
      "options": {"baseURL": "http://mock:8080/v1", "apiKey": "placeholder-not-a-key"},
      "models": {"gpt-5.4": {"name": "gpt-5.4", "reasoning": true, "tool_call": false, "limit": {"context": 200000, "output": 32000}}}
    },
    "anthropic": {
      "options": {"baseURL": "http://mock:8080/v1", "apiKey": "placeholder-not-a-key"},
      "models": {"claude-sonnet-4-5": {"name": "claude-sonnet-4-5", "tool_call": false, "limit": {"context": 200000, "output": 32000}}}
    },
    "mockcompat": {
      "npm": "@ai-sdk/openai-compatible",
      "options": {"baseURL": "http://mock:8080/v1", "apiKey": "placeholder-not-a-key"},
      "models": {"compat-r1": {"name": "compat-r1", "reasoning": true, "tool_call": false, "limit": {"context": 200000, "output": 32000}}}
    }
  }
}
JSON

for model in openai/gpt-5.4 anthropic/claude-sonnet-4-5 mockcompat/compat-r1; do
  echo "opencode-fixture: opencode run -m $model"
  docker run --rm --network "$net" -u "$uidgid" -e HOME=/home/u \
    -e OPENCODE_DISABLE_MODELS_FETCH=1 -e OPENCODE_DISABLE_AUTOUPDATE=1 \
    -v "$abs/dl/opencode:/usr/local/bin/opencode:ro" -v "$abs/run/home:/home/u" \
    -v "$abs/run/project:/work/project" -w /work/project \
    "$image" timeout 120 opencode run -m "$model" "reply ok" >/dev/null
done

# 5. Copy the database and read it back (the copy only).
db_dir="$out/run/home/.local/share/opencode"
cp "$db_dir"/opencode.db* "$out/"
"${go_run[@]}" "$out/opencodefixture" report -db "$out/opencode.db" | tee "$out/report.txt"
"${go_run[@]}" "$out/opencodefixture" dump -db "$out/opencode.db" > "$out/opencode-raw.sql"
cat <<EOF

opencode-fixture: done ($out)
  report.txt        counts per assistant row and the reasoning/input verdicts
  opencode-raw.sql  raw dump; to turn it into testdata/opencode/<name>/opencode.sql:
                    anonymize paths, replace prompts, titles and errors with SEETOK_CANARY_<n>,
                    then update expected.json (by hand), ReasoningRules if the verdict changed,
                    and docs/collectors/compatibility.md; run make fixtures-check test.
EOF
