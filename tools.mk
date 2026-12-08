# SPDX-License-Identifier: GPL-3.0-only
# Single source of tool versions and image pins (version + digest).
# Dockerfile ARG defaults, .mise.toml and CI must match: `make check-versions`.
# Resolved with `docker buildx imagetools inspect` on 2026-12-06.

GO_VERSION            := 1.27.4
GOLANGCI_LINT_VERSION := 2.15.0
GOVULNCHECK_VERSION   := v1.10.0
GO_LICENSES_VERSION   := v2.0.1
HADOLINT_VERSION      := 2.15.1
SHELLCHECK_VERSION    := 0.12.0
NODE_VERSION          := 26.14.0
PLAYWRIGHT_VERSION    := 1.65.2
ESBUILD_VERSION       := v0.28.2
TYPESCRIPT_VERSION    := 7.0.2

# OpenCode release run by `make opencode-fixture` (dev only, never shipped):
# sha256 of opencode-linux-{x64,arm64}.tar.gz from github.com/anomalyco/opencode.
OPENCODE_VERSION      := 2.4.5
OPENCODE_SHA256_AMD64 := 51a439e5522d4dd05c2ac8e97cf3cfddeffdc3d4116f644acb901741d940fdff
OPENCODE_SHA256_ARM64 := d9728b00903624972871c9c19d5c66a1851f8499d532c93666acf5a465454a5e

GOLANG_IMAGE      := golang:$(GO_VERSION)-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34
DISTROLESS_IMAGE  := gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
GOLANGCI_IMAGE    := golangci/golangci-lint:v$(GOLANGCI_LINT_VERSION)@sha256:fbfcfd12a6f8d7f1b97b3362ca80fc2a244d46863148c73cb88e7793af96c481
HADOLINT_IMAGE    := hadolint/hadolint:v$(HADOLINT_VERSION)@sha256:32dac94127fd60b7b7e3fbfc65e1383b9b5e25c9bfd7b8536de7a539fe68a12d
TRIVY_IMAGE       := aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36
MARKDOWNLINT_IMAGE := davidanson/markdownlint-cli2:v0.24.2@sha256:c768e94d8bb161c449bde28f60656929ca1f02c3010a405f65c9cac71563a889
MERMAID_IMAGE     := minlag/mermaid-cli:12.0.1@sha256:18938e53497376d524e04b1fc0bf7b6d61a491ce9ff7032bb2855d57155acb10
PLAYWRIGHT_IMAGE  := mcr.microsoft.com/playwright:v$(PLAYWRIGHT_VERSION)-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5
SHELLCHECK_IMAGE  := koalaman/shellcheck:v$(SHELLCHECK_VERSION)@sha256:58f379f5dc85dd049c9795f66706745f7cf9c8638f5149f4a5b87c0d42de4149
SYFT_IMAGE        := anchore/syft:v1.57.2@sha256:e97e20b6e6d1699c60296b66ab337941724f9bd06ac279d893eda89601fc4b2a
NODE_IMAGE        := node:$(NODE_VERSION)-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c
# cosign for the optional `make docker-sign` (maintainer, local; NATIVE=1 runs
# the same version through mise).
COSIGN_VERSION    := 3.1.6
COSIGN_IMAGE      := ghcr.io/sigstore/cosign/cosign:v$(COSIGN_VERSION)@sha256:7d08ec40d6f6fd9ced81a498c367ee6d4dd90d73218f58a791f78661bdbef769
BINFMT_IMAGE      := tonistiigi/binfmt:latest@sha256:400a4873b838d1b89194d982c45e5fb3cda4593fbfd7e08a02e76b03b21166f0
