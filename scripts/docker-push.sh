#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-only
# Maintainer-only, local multi-arch push of the seetok image to Docker Hub
# (decision D11; step by step in docs/release.md). It never runs in CI:
# it refuses to run without an interactive terminal. The Docker Hub
# credentials are asked for, kept only in a temporary Docker config directory
# and removed on exit, failure or interruption. With --sign-only it signs the
# pushed digest with keyless cosign, run from the pinned COSIGN_IMAGE (or
# through mise with NATIVE=1); cosign is never required on the host.
set -euo pipefail

die() { echo "docker-push: $*" >&2; exit 1; }

: "${IMAGE:=aeciopires/seetok}"
: "${VERSION:=$(tr -d '[:space:]' < VERSION)}"
sign_only=0
[[ "${1:-}" == "--sign-only" ]] && sign_only=1

[[ -t 0 ]] || die "stdin is not an interactive terminal; this script never runs in CI"
[[ -z "$(git status --porcelain)" ]] || die "the working tree is not clean"
tag=$(git describe --exact-match --tags HEAD 2>/dev/null || true)
[[ "$tag" == "$VERSION" ]] || die "HEAD is not the tag $VERSION (git checkout $VERSION)"
gh release view "$VERSION" >/dev/null 2>&1 || die "the GitHub Release $VERSION does not exist yet"
commit=$(git rev-parse HEAD)
if [[ $sign_only -eq 1 ]]; then
  if [[ "${NATIVE:-}" == "1" ]]; then
    command -v mise >/dev/null || die "NATIVE=1 needs mise"
  else
    : "${COSIGN_IMAGE:?run through make docker-sign}"
    docker image inspect "$COSIGN_IMAGE" >/dev/null 2>&1 || docker pull -q "$COSIGN_IMAGE" >/dev/null \
      || die "cannot pull $COSIGN_IMAGE"
  fi
fi
[[ $sign_only -eq 1 || -f "dist/docker-scan-$commit.ok" ]] || die "run 'make docker-scan' for this commit first"

cfg=$(mktemp -d)
chmod 700 "$cfg"
builder="seetok-push-$$"
cleanup() {
  DOCKER_CONFIG="$cfg" docker logout docker.io >/dev/null 2>&1 || true
  DOCKER_CONFIG="$cfg" docker buildx rm "$builder" >/dev/null 2>&1 || true
  rm -rf "$cfg"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [[ -d "$HOME/.docker/cli-plugins" ]]; then
  ln -s "$HOME/.docker/cli-plugins" "$cfg/cli-plugins"
fi

logged_in=0
for attempt in 1 2 3; do
  read -r -p "Docker Hub username [aeciopires]: " user
  user=${user:-aeciopires}
  read -r -s -p "Docker Hub password or access token: " secret
  echo
  if printf '%s' "$secret" | DOCKER_CONFIG="$cfg" docker login --username "$user" --password-stdin docker.io >/dev/null; then
    logged_in=1
    if [[ $sign_only -eq 1 ]]; then
      # cosign reads registry credentials from its own config.json in the
      # temporary directory (never from a credential helper or ~/.docker).
      mkdir -m 700 "$cfg/cosign"
      (umask 077; printf '{"auths":{"https://index.docker.io/v1/":{"auth":"%s"}}}\n' \
        "$(printf '%s:%s' "$user" "$secret" | base64 | tr -d '\n')" > "$cfg/cosign/config.json")
    fi
    unset secret
    break
  fi
  unset secret
  echo "docker-push: login failed (attempt $attempt of 3)" >&2
done
[[ $logged_in -eq 1 ]] || die "login failed three times"

if [[ $sign_only -eq 1 ]]; then
  digest=$(DOCKER_CONFIG="$cfg" docker buildx imagetools inspect "$IMAGE:$VERSION" --format '{{json .Manifest.Digest}}' | tr -d '"')
  [[ "$digest" == sha256:* ]] || die "cannot read the digest of $IMAGE:$VERSION"
  if [[ "${NATIVE:-}" == "1" ]]; then
    DOCKER_CONFIG="$cfg/cosign" mise exec "cosign@${COSIGN_VERSION:?}" -- cosign sign --yes "$IMAGE@$digest"
  else
    # The device flow prints a link and a code to open in your browser
    # (a container cannot open it nor receive the localhost callback).
    docker run --rm -it -u "$(id -u):$(id -g)" -e HOME=/tmp -e DOCKER_CONFIG=/cosign \
      -v "$cfg/cosign:/cosign:ro" "$COSIGN_IMAGE" sign --yes --fulcio-auth-flow=device "$IMAGE@$digest"
  fi
  echo "docker-sign: signed $IMAGE@$digest"
  exit 0
fi

DOCKER_CONFIG="$cfg" docker buildx create --name "$builder" --driver docker-container --use >/dev/null
DOCKER_CONFIG="$cfg" docker buildx build --platform linux/amd64,linux/arm64 \
  --build-arg "GOLANG_IMAGE=${GOLANG_IMAGE:?}" --build-arg "DISTROLESS_IMAGE=${DISTROLESS_IMAGE:?}" \
  --build-arg "VERSION=$VERSION" --build-arg "COMMIT=${COMMIT:-$commit}" --build-arg "BUILD_DATE=${BUILD_DATE:-unknown}" \
  --build-arg "SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-0}" \
  --sbom=true --provenance=mode=max --push -t "$IMAGE:$VERSION" -t "$IMAGE:latest" .
digest=$(DOCKER_CONFIG="$cfg" docker buildx imagetools inspect "$IMAGE:$VERSION" --format '{{json .Manifest.Digest}}' | tr -d '"')
echo "docker-push: pushed $IMAGE:$VERSION and :latest ($digest)"
got=$(DOCKER_CONFIG="$cfg" docker run --rm "$IMAGE:$VERSION" version --json)
[[ "$got" == *"\"version\": \"$VERSION\""* || "$got" == *"\"version\":\"$VERSION\""* ]] || die "the pushed image reports a different version: $got"
echo "docker-push: verified version $VERSION"
