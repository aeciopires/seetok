#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# CI never logs in to a registry, never pushes images and holds no registry
# credential (decision D11). Docker Hub pushes happen only locally.
set -euo pipefail
cd "$(dirname "$0")/.."
if grep -rniE 'docker[[:space:]]+login|--push|DOCKERHUB|DOCKER_PASSWORD|DOCKER_TOKEN|REGISTRY_PASSWORD|docker/login-action|push:[[:space:]]*true' .github/workflows/ ; then
  echo "check-ci-secrets: a workflow references registry credentials or an image push" >&2
  exit 1
fi
echo "check-ci-secrets: ok"
