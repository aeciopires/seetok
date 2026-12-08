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
  - [8. Republish a version (exceptional)](#8-republish-a-version-exceptional)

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
- Nothing else for `make docker-sign` (optional): cosign runs from the image pinned in `tools.mk` (`COSIGN_IMAGE`); with `NATIVE=1` it runs the same version through mise.
- A Docker Hub personal access token in your password manager. No `docker login` beforehand: `make docker-push` asks for the credentials.

## 2. Credential hygiene

- Create a Docker Hub **personal access token** with only "Read & Write" on `aeciopires/seetok`. Never use the account password.
- Type it (or paste it from the password manager) when `make docker-push` asks. Never put it in `.env`, the Makefile, a shell variable or the repository.
- The script logs in inside a temporary Docker config directory that it deletes on exit, failure or `Ctrl+C`, so nothing stays logged in. Your `~/.docker/config.json` is never read for credentials or modified.
- Revoke and recreate the token if it was ever exposed.

## 3. Release

Before releasing, run `make sigstore-root`: it refreshes the Sigstore trusted root that `seetok update` embeds to verify signatures (commit it through a pull request if `git diff` shows a change; see `docs/maintenance.md`).

```bash
make release                     # clean tree, release-verify, date CHANGELOG, commit, tag (never pushes)
git push origin main 1.0.0
```

Wait for the `release` workflow, then check the GitHub Release: archives, `SHA256SUMS`, `SHA256SUMS.sigstore.json`, SBOM. Right after signing, the workflow runs `make release-verify-signature`, which checks the new bundle with the same verifier `seetok update` uses, so a signature that installed binaries could not verify is never published.

Keep the archive names `seetok-<VERSION>-<os>-<arch>.tar.gz` (with the binary at `seetok-<VERSION>-<os>-<arch>/seetok`) and `SHA256SUMS` stable: `seetok update` and mise's `github:` backend find the release by them, and `seetok update` reads the latest version from `releases/latest/download/SHA256SUMS`. A release must be marked "latest" on GitHub (the default of `gh release create`).

If the `release` workflow fails before the GitHub Release exists, fix the cause in a pull request, merge it, then move the tag to the fixed `main` and push it again (nothing was published yet):

```bash
git push origin :refs/tags/1.0.0 # delete the remote tag (skip if already deleted)
git tag -d 1.0.0                 # delete the local tag
git checkout main && git pull
make release                     # the CHANGELOG is already dated: no new commit, only the tag
git push origin 1.0.0
```

Do not move a tag after its GitHub Release or Docker image is published: release a new patch version instead. The only exception is described in [8. Republish a version](#8-republish-a-version-exceptional).

## 4. Image

```bash
git checkout 1.0.0
make docker-scan                 # trivy gate; records dist/docker-scan-<commit>.ok
make docker-push                 # answer the username and password/token prompts
make docker-sign                 # optional, keyless cosign (link and code to open in the browser)
git checkout main
```

`make docker-push` refuses to run outside an interactive terminal, with a dirty tree, when `HEAD` is not the tag `VERSION`, when the GitHub Release does not exist or when `docker-scan` did not pass for that commit. It builds `linux/amd64` and `linux/arm64` with SBOM and provenance, pushes `:<VERSION>` and `:latest`, prints the digest and checks that the pushed image reports the right version.

`make docker-sign` asks for the Docker Hub credentials the same way (the signature is stored next to the image), then runs `cosign sign` on the digest of `:<VERSION>` in the pinned cosign container. cosign shows the Sigstore terms: type `y`. It then prints `Enter the verification code XXXX-XXXX in your browser at: https://oauth2.sigstore.dev/auth/device?...`: open the link, check the code, sign in (GitHub, Google or Microsoft) within 5 minutes. The e-mail address of that account goes into the certificate and the public Rekor transparency log, where it cannot be removed. Check the result with `docker run --rm "$COSIGN_IMAGE" tree aeciopires/seetok:<VERSION>` (the image is in `tools.mk`).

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

## 8. Republish a version (exceptional)

Use this only right after a release, when almost nobody has downloaded it yet and a blocking bug must be fixed under the same version (done once, for 1.0.0 on 2026-12-07). Everything is replaced: the archives get new checksums and the image gets a new digest, so anyone who already downloaded the old artifacts must download them again. Otherwise release a patch version (`make bump-patch`).

1. Merge the fixes into `main` through a pull request (CI green). If the CHANGELOG section is already dated, `make release` keeps it and only tags.
2. Delete the GitHub Release and the tag, remote and local:

   ```bash
   gh release delete 1.0.0 --cleanup-tag --yes
   git tag -d 1.0.0
   git fetch --prune --prune-tags origin
   ```

3. Tag the fixed `main` and push the tag (sections [3](#3-release) and [4](#4-image)):

   ```bash
   git checkout main && git pull
   make release                     # release-verify, then tag (no commit when the CHANGELOG is dated)
   git push origin 1.0.0
   gh run watch "$(gh run list --workflow release.yml -L 1 --json databaseId -q '.[0].databaseId')"
   ```

4. Replace the image (overwrites `:1.0.0` and `:latest`):

   ```bash
   git checkout 1.0.0
   make docker-scan
   make docker-push
   make docker-sign                 # optional
   git checkout main
   ```

5. Verify as in [5. Verify](#5-verify): `docker run --rm aeciopires/seetok:1.0.0 version` shows the new commit, and the digest of `:1.0.0` changed. The old provenance attestations and signatures stay on GitHub and Docker Hub, bound to the old digests; they do not apply to the new artifacts.
6. Update the Docker Hub README ([6. Finish](#6-finish)).
