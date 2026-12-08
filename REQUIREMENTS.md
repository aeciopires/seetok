# Requirements

<!-- TOC -->

- [Requirements](#requirements)
  - [To use seetok](#to-use-seetok)
  - [To develop seetok](#to-develop-seetok)
  - [Feature matrix by OS](#feature-matrix-by-os)
  - [OS-specific steps](#os-specific-steps)

<!-- TOC -->

## To use seetok

- Linux (Ubuntu 22.04, 24.04, 26.04) or macOS, amd64 or arm64. Windows is not supported.
- A current Chromium-based browser or Firefox to open the dashboard (Safari: best effort).
- Optional: Docker, to run the image (on macOS, [Colima](docs/install.md#macos-with-colima) works).

Installation step by step: [docs/install.md](docs/install.md).

## To develop seetok

| Tool | Why | Version |
|------|-----|---------|
| Docker (with `buildx`) | every build, test and check runs in pinned containers | current |
| GNU make | the Makefile | 4.x |
| [mise](https://mise.jdx.dev/) | tool versions for `NATIVE=1` and `make check-deps` | 2026.x |
| git | version metadata | 2.x |

All other versions (Go, golangci-lint, hadolint, Playwright, trivy...) are pinned in `tools.mk` and `.mise.toml`. `make check-deps` checks them; `make install-deps` pulls what is missing.

## Feature matrix by OS

| Feature | Ubuntu | macOS |
|---------|--------|-------|
| Default run prints the dashboard URL | Yes | Yes |
| Claude Code collector | Yes | Yes |
| OpenCode collector | Yes | Yes (data directory probed, not natively verified before 1.0.0, R4) |
| Cursor collector (local data only) | Yes | Yes (path probed, not natively verified before 1.0.0, R7) |
| Static export, server, watch | Yes | Yes |
| Docker image | Yes | Yes, via [Colima](docs/install.md#macos-with-colima), Docker Desktop or compatible (sources bind-mounted) |

## OS-specific steps

- [REQUIREMENTS-ubuntu.md](REQUIREMENTS-ubuntu.md)
- [REQUIREMENTS-macos.md](REQUIREMENTS-macos.md)
