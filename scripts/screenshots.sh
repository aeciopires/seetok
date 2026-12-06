#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Screenshots of every view in both themes from fixture data only, plus PNG
# exports of the logo. Runs in the pinned Playwright image, network none.
set -euo pipefail
cd "$(dirname "$0")/.."
image=$1
go_run=${GO_RUN:-go}
$go_run run -tags tools ./tools/e2efixtures >/dev/null
cp bin/seetok test/e2e/.work/seetok
docker build -q --build-arg PLAYWRIGHT_IMAGE="$image" -t seetok-e2e test/e2e >/dev/null
docker run --rm --network none --ipc=host -u "$(id -u):$(id -g)" -e HOME=/tmp -e SEETOK_SCREENSHOTS=1 -v "$PWD:/src" -w /src/test/e2e seetok-e2e \
  bash -c 'ln -sfn /e2e/node_modules node_modules && bash run.sh --project chromium --grep @screenshots'
echo "screenshots: docs/images and docs/logo updated"
