# Release (maintainer)

<!-- TOC -->

- [Release (maintainer)](#release-maintainer)
  - [Overview](#overview)
  - [1. Prerequisites (once per machine)](#1-prerequisites-once-per-machine)
  - [2. Credential hygiene](#2-credential-hygiene)
  - [3. Release](#3-release)
  - [4. Image](#4-image)
  - [5. Verify](#5-verify)
  - [6. Finish](#6-finish)
  - [7. If something fails](#7-if-something-fails)

<!-- TOC -->

Written for the maintainer. CI never logs in to a registry, never pushes images and holds no registry credential (decision D11).

## Overview

```mermaid
sequenceDiagram
  participant M as Maintainer (local)
  participant G as GitHub
  participant A as GitHub Actions
  participant D as Docker Hub
  M->>M: make release (verify, date CHANGELOG, tag)
  M->>G: git push origin main VERSION
  G->>A: tag push triggers release.yml
  A->>G: archives, SHA256SUMS, SBOM, provenance, signature, GitHub Release
  M->>M: git checkout VERSION, make docker-scan
  M->>D: make docker-push (asks for credentials)
  M->>D: make docker-sign (optional)
```

## 1. Prerequisites (once per machine)

- Docker with the `buildx` plugin and QEMU for arm64: `docker run --privileged --rm tonistiigi/binfmt@sha256:400a4873b838d1b89194d982c45e5fb3cda4593fbfd7e08a02e76b03b21166f0 --install arm64`.
- `gh` authenticated (`gh auth login`).
- `cosign` (optional, for `make docker-sign`).
- A Docker Hub personal access token in your password manager. No `docker login` beforehand: `make docker-push` asks for the credentials.

## 2. Credential hygiene

- Create a Docker Hub **personal access token** with only "Read & Write" on `aeciopires/seetok`. Never use the account password.
- Type it (or paste it from the password manager) when `make docker-push` asks. Never put it in `.env`, the Makefile, a shell variable or the repository.
- The script logs in inside a temporary Docker config directory that it deletes on exit, failure or `Ctrl+C`, so nothing stays logged in. Your `~/.docker/config.json` is never read for credentials or modified.
- Revoke and recreate the token if it was ever exposed.

## 3. Release

```bash
make release                     # clean tree, release-verify, date CHANGELOG, commit, tag (never pushes)
git push origin main 1.0.0
```

Wait for the `release` workflow, then check the GitHub Release: archives, `SHA256SUMS`, `SHA256SUMS.sigstore.json`, SBOM.

If the `release` workflow fails before the GitHub Release exists, fix the cause in a pull request, merge it, then move the tag to the fixed `main` and push it again (nothing was published yet):

```bash
git push origin :refs/tags/1.0.0 # delete the remote tag (skip if already deleted)
git tag -d 1.0.0                 # delete the local tag
git checkout main && git pull
make release                     # the CHANGELOG is already dated: no new commit, only the tag
git push origin 1.0.0
```

Never move a tag after its GitHub Release or Docker image is published: release a new patch version instead.

## 4. Image

```bash
git checkout 1.0.0
make docker-scan                 # trivy gate; records dist/docker-scan-<commit>.ok
make docker-push                 # answer the username and password/token prompts
make docker-sign                 # optional, keyless cosign (browser login)
git checkout main
```

`make docker-push` refuses to run outside an interactive terminal, with a dirty tree, when `HEAD` is not the tag `VERSION`, when the GitHub Release does not exist or when `docker-scan` did not pass for that commit. It builds `linux/amd64` and `linux/arm64` with SBOM and provenance, pushes `:<VERSION>` and `:latest`, prints the digest and checks that the pushed image reports the right version.

## 5. Verify

```bash
docker pull aeciopires/seetok:1.0.0
docker run --rm aeciopires/seetok:1.0.0 version
docker buildx imagetools inspect aeciopires/seetok:1.0.0 --format '{{json .SBOM}}' | head
docker buildx imagetools inspect aeciopires/seetok:latest   # same digest as :1.0.0
```

## 6. Finish

- Update the Docker Hub short description and README (paste [dockerhub-readme.md](dockerhub-readme.md)) as described in [docker.md](docker.md#docker-hub-description).
- When work on the next version starts: `make bump-patch` (or `bump-minor`, `bump-major`).

## 7. If something fails

- Re-running `make docker-push` for the same tag is safe: the same tags are overwritten with an image built from the same commit.
- Never push a tag that has no GitHub Release; never move `latest` to an older version.
