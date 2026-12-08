# Docker

<!-- TOC -->

- [Docker](#docker)
  - [Run](#run)
  - [macOS with Colima](#macos-with-colima)
  - [Image details](#image-details)
  - [Docker Hub description](#docker-hub-description)

<!-- TOC -->

Image: [`aeciopires/seetok`](https://hub.docker.com/r/aeciopires/seetok). Source: <https://github.com/aeciopires/seetok> (GPL-3.0-only; the corresponding source of every tag is the git tag of the same name).

## Run

Mount each tool's folder **read-only** and publish the port on loopback only:

```bash
docker run --rm -p 127.0.0.1:8742:8080 \
  -v ~/.claude:/sources/claude:ro \
  -v ~/.local/share/opencode:/sources/opencode:ro \
  -v ~/.config/Cursor:/sources/cursor:ro \
  -e SEETOK_CLAUDE_PATHS=/sources/claude \
  -e SEETOK_OPENCODE_PATHS=/sources/opencode \
  -e SEETOK_CURSOR_PATHS=/sources/cursor \
  -e SEETOK_NO_DEFAULT_PATHS=1 \
  -v seetok-data:/data \
  aeciopires/seetok:1.0.0
```

The container stays in the foreground and writes its logs to stdout (only errors by default; `-e SEETOK_LOG_LEVEL=info` for more). It prints the dashboard address with its session token on stdout; read it with `docker logs <container>` and replace the port with the one you published (`8742` above). For a fixed token, mount a file and pass `--token-file`:

```bash
openssl rand -hex 32 > ~/.seetok-token && chmod 600 ~/.seetok-token
docker run --rm -p 127.0.0.1:8742:8080 -v ~/.seetok-token:/run/secrets/seetok-token:ro \
  -v seetok-data:/data aeciopires/seetok:1.0.0 watch --token-file /run/secrets/seetok-token
```

Then open `http://127.0.0.1:8742/#token=<the token>`. The `seetok-data` volume keeps the catalog between runs.

Serve a catalog copied from another machine without collecting:

```bash
docker run --rm -p 127.0.0.1:8742:8080 -v "$PWD/catalog:/data" aeciopires/seetok:1.0.0 serve
```

The container works with `--read-only` (add `--tmpfs /tmp`).

## macOS with Colima

The image runs on macOS through [Colima](https://github.com/abiosoft/colima) (no Docker Desktop needed):

```bash
brew install colima docker
colima start --cpu 2 --memory 4 --vm-type vz --mount-type virtiofs
```

Then run the same command as above, with Cursor's macOS folder (quoted because of the space): `-v "$HOME/Library/Application Support/Cursor":/sources/cursor:ro`. Colima shares only `$HOME` and `/tmp/colima` with containers by default, and the `seetok-data` volume lives inside the Colima VM (`colima delete` erases it). Full walkthrough: [install.md](install.md#macos-with-colima).

## Image details

| Item | Value |
|------|-------|
| Base | `gcr.io/distroless/static-debian13:nonroot` (pinned by digest) |
| User | `65532:65532` (non-root) |
| Entrypoint, command | `/seetok`, `watch` |
| Environment | `SEETOK_LISTEN=:8080`, `SEETOK_DATA_DIR=/data`, `SEETOK_CATALOG=/data/catalog.db` |
| Healthcheck | `/seetok healthcheck` (GET `/healthz`) |
| Licenses | `/licenses/LICENSE`, `/licenses/THIRD_PARTY_NOTICES.md` |
| Platforms | `linux/amd64`, `linux/arm64` |
| Attestations | SBOM and provenance (buildx) |

## Docker Hub description

Update both fields by hand on Docker Hub at each release (see [release.md](release.md)):

- **Short description** (at most 100 characters): `See the tokens your AI coding tools use: local dashboard of usage and estimated cost.`
- **Full description (README)**: paste [dockerhub-readme.md](dockerhub-readme.md). It uses absolute links because Docker Hub does not resolve paths relative to the repository; update the version in its tags and examples.
