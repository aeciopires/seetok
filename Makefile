# SPDX-License-Identifier: GPL-3.0-only
# seetok Makefile. Docker-first: every target runs in pinned containers by
# default; NATIVE=1 runs the same tools from .mise.toml through `mise exec`.
# `make help` lists the targets.

include tools.mk

SHELL        := /usr/bin/env bash
.SHELLFLAGS  := -eu -o pipefail -c
.DEFAULT_GOAL := help

VERSION      := $(shell cat VERSION)
COMMIT       := $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
SOURCE_DATE_EPOCH ?= $(shell git log -1 --format=%ct 2>/dev/null || date +%s)
BUILD_DATE   := $(shell date -u -d @$(SOURCE_DATE_EPOCH) +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r $(SOURCE_DATE_EPOCH) +%Y-%m-%dT%H:%M:%SZ)
IMAGE        ?= aeciopires/seetok
PLATFORMS    := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
DIST         := dist
UID          := $(shell id -u)
GID          := $(shell id -g)
CACHE        := $(HOME)/.cache/seetok-docker
NATIVE       ?=
PREFIX       ?= $(HOME)/.local
# Target of `make build`: the host, also when Go runs in the Linux container.
HOST_OS      := $(shell uname -s | tr '[:upper:]' '[:lower:]')
HOST_ARCH    := $(shell uname -m | sed -e 's/^x86_64$$/amd64/' -e 's/^aarch64$$/arm64/')

LDFLAGS := -s -w \
	-X github.com/aeciopires/seetok/internal/version.Version=$(VERSION) \
	-X github.com/aeciopires/seetok/internal/version.Commit=$(COMMIT) \
	-X github.com/aeciopires/seetok/internal/version.BuildDate=$(BUILD_DATE)

# Coverage counts product code only (test helpers and the example brick are excluded).
COVER_PKGS = $$($(GO) list ./internal/... ./web/... | grep -v -E 'testutil|collectortest|collectors/example|integration|benchmarks' | paste -sd, -)

ifeq ($(NATIVE),1)
  GO       := mise exec -- go
  RUN_GO   := mise exec --
  GOLANGCI := mise exec -- golangci-lint
  HADOLINT := mise exec -- hadolint
  SHELLCHK := mise exec -- shellcheck
else
  DOCKER_RUN := docker run --rm -u $(UID):$(GID) -v $(CURDIR):/src -w /src \
	-v $(CACHE)/go:/cache -e HOME=/tmp -e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod -e GOFLAGS=-buildvcs=false
  GO       := $(DOCKER_RUN) -e CGO_ENABLED=0 $(GOLANG_IMAGE) go
  RUN_GO   := $(DOCKER_RUN) $(GOLANG_IMAGE)
  GOLANGCI := $(DOCKER_RUN) -e GOLANGCI_LINT_CACHE=/cache/lint $(GOLANGCI_IMAGE) golangci-lint
  HADOLINT := docker run --rm -i $(HADOLINT_IMAGE) hadolint
  SHELLCHK := docker run --rm -v $(CURDIR):/mnt -w /mnt $(SHELLCHECK_IMAGE)
endif

.PHONY: help
help: ## List every target with a one-line description
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z0-9_.-]+:.*##/ {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

$(CACHE):
	@mkdir -p $(CACHE)/go

##@ Dependencies
.PHONY: check-deps install-deps
IMAGES := $(GOLANG_IMAGE) $(DISTROLESS_IMAGE) $(GOLANGCI_IMAGE) $(HADOLINT_IMAGE) $(TRIVY_IMAGE) $(MARKDOWNLINT_IMAGE) \
	$(MERMAID_IMAGE) $(PLAYWRIGHT_IMAGE) $(SHELLCHECK_IMAGE) $(NODE_IMAGE)

check-deps: ## Check Docker, make, mise and every pinned image (never installs)
	@scripts/check-deps.sh $(IMAGES)

install-deps: ## Pull missing images, install missing mise tools, then check-deps
	@for img in $(IMAGES); do \
		docker image inspect $$img >/dev/null 2>&1 || docker pull $$img; done
	@mise install
	@$(MAKE) --no-print-directory check-deps

##@ Build
.PHONY: build install uninstall build-all release-archives release-checksums release-verify-signature sigstore-root prices-snapshot
build: $(CACHE) ## Build the binary for this host (Linux or macOS) into bin/seetok
	@mkdir -p bin
ifeq ($(NATIVE),1)
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/seetok ./cmd/seetok
else
	$(DOCKER_RUN) -e CGO_ENABLED=0 -e GOOS=$(HOST_OS) -e GOARCH=$(HOST_ARCH) $(GOLANG_IMAGE) \
		go build -trimpath -ldflags "$(LDFLAGS)" -o bin/seetok ./cmd/seetok
endif

install: build ## Install bin/seetok into $(PREFIX)/bin (default ~/.local/bin)
	@mkdir -p "$(PREFIX)/bin"
	install -m 0755 bin/seetok "$(PREFIX)/bin/seetok"
	@echo "installed $(PREFIX)/bin/seetok"

uninstall: ## Remove $(PREFIX)/bin/seetok (the catalog in ~/seetok is kept)
	rm -f "$(PREFIX)/bin/seetok"

build-all: $(CACHE) ## Cross-compile linux/darwin x amd64/arm64 (CGO_ENABLED=0, reproducible)
	@mkdir -p $(DIST)
	@for p in $(PLATFORMS); do os=$${p%/*}; arch=$${p#*/}; echo "build $$os/$$arch"; \
		$(DOCKER_RUN) -e CGO_ENABLED=0 -e GOOS=$$os -e GOARCH=$$arch -e SOURCE_DATE_EPOCH=$(SOURCE_DATE_EPOCH) $(GOLANG_IMAGE) \
		go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o $(DIST)/seetok-$(VERSION)-$$os-$$arch/seetok ./cmd/seetok; done

release-archives: build-all ## tar.gz per platform with LICENSE, README, notices and changelog
	@cd $(DIST) && for d in seetok-$(VERSION)-*/; do d=$${d%/}; cp ../LICENSE ../README.md ../THIRD_PARTY_NOTICES.md ../CHANGELOG.md $$d/; \
		tar --sort=name --mtime=@$(SOURCE_DATE_EPOCH) --owner=0 --group=0 --numeric-owner -czf $$d.tar.gz $$d; done

release-checksums: ## SHA256SUMS of the release archives
	@cd $(DIST) && sha256sum seetok-$(VERSION)-*.tar.gz > SHA256SUMS && cat SHA256SUMS

release-verify-signature: $(CACHE) ## Verify dist/SHA256SUMS.sigstore.json with the verifier of `seetok update` (release workflow)
	$(GO) test -count=1 -run '^TestReleaseBundle$$' ./internal/selfupdate -args -release-dir=../../$(DIST) -release-version=$(VERSION) -test.v

sigstore-root: $(CACHE) ## Refresh internal/selfupdate/trusted_root.json (Sigstore public trusted root embedded by `seetok update`)
	$(GO) run -tags tools ./tools/sigstoreroot

##@ Prices (decision D3: only the project reads the official pages)
.PHONY: prices-fetch prices-check
prices-fetch: $(CACHE) ## Run tools/pricefetch against the official pages and rewrite internal/pricing/prices.yaml
	$(GO) run -tags tools ./tools/pricefetch

prices-check: $(CACHE) ## Validate internal/pricing/prices.yaml (strict schema, positive prices, version)
	$(GO) run -tags tools ./tools/pricefetch -check

##@ Web (TypeScript compiled at dev time; web/dist is committed)
.PHONY: web-build web-typecheck web-check
ESBUILD_ARGS := web/src/app.ts --bundle --minify --format=iife --target=es2022 --legal-comments=none
web-build: $(CACHE) ## Bundle web/src/*.ts into web/dist/app.js with esbuild
	$(GO) run github.com/evanw/esbuild/cmd/esbuild@$(ESBUILD_VERSION) $(ESBUILD_ARGS) --outfile=web/dist/app.js

web-typecheck: ## tsc --noEmit --strict in the pinned Node image
ifeq ($(NATIVE),1)
	cd web && npm ci --no-audit --no-fund && npx tsc --noEmit -p .
else
	docker run --rm -u $(UID):$(GID) -e HOME=/tmp -e npm_config_cache=/tmp/npm -v $(CURDIR)/web:/web -w /web $(NODE_IMAGE) \
		sh -c 'npm ci --no-audit --no-fund >/dev/null && npx tsc --noEmit -p .'
endif

web-check: $(CACHE) ## The committed web/dist/app.js equals a fresh esbuild build
	@mkdir -p $(DIST)
	$(GO) run github.com/evanw/esbuild/cmd/esbuild@$(ESBUILD_VERSION) $(ESBUILD_ARGS) --outfile=$(DIST)/app.js
	@cmp -s $(DIST)/app.js web/dist/app.js || (echo "web/dist/app.js is stale: run make web-build"; exit 1)
	@echo "web-check: ok"

##@ Quality
.PHONY: mod-download fmt lint vet test test-race test-coverage test-privacy test-platform test-bricks fuzz bench bench-large vuln license-check notices fixtures-check opencode-fixture
mod-download: $(CACHE) ## Download every Go module into the cache, retrying transient proxy errors (lint and ci need it)
	@for i in 1 2 3 4 5; do \
		$(GO) mod download && exit 0; \
		[ $$i -lt 5 ] || break; \
		echo "go mod download failed (attempt $$i of 5), retrying in 15s"; sleep 15; \
	done; echo "go mod download failed 5 times"; exit 1

fmt: $(CACHE) ## Format Go code
	$(GO) fmt ./...

lint: mod-download ## golangci-lint (incl. forbidigo rules) + SPDX headers + shellcheck
	$(GOLANGCI) run ./...
	$(GOLANGCI) run --build-tags no_cursor ./...
	@scripts/check-spdx.sh
	$(SHELLCHK) scripts/*.sh

vet: $(CACHE) ## go vet
	$(GO) vet ./...

test: $(CACHE) ## Unit and integration tests, the dev tools, and the brick add/remove builds
	$(GO) test -count=1 ./...
	$(GO) test -count=1 -tags tools ./tools/...
	@$(MAKE) --no-print-directory test-bricks

test-bricks: $(CACHE) ## TestAddBrickWithoutCoreChanges (-tags example) and TestRemoveBrick (-tags no_cursor)
	$(GO) test -count=1 -tags example ./internal/integration/
	$(GO) test -count=1 -tags no_cursor ./internal/integration/

test-race: $(CACHE) ## Tests with the race detector (needs cgo: runs in the golang image)
ifeq ($(NATIVE),1)
	CGO_ENABLED=1 $(GO) test -race -count=1 ./...
else
	$(DOCKER_RUN) -e CGO_ENABLED=1 $(GOLANG_IMAGE) go test -race -count=1 ./...
endif

test-coverage: $(CACHE) ## Coverage gates: domain packages >= 85% each, whole module >= 75%
	@mkdir -p $(DIST)
	$(GO) test -count=1 -coverprofile=$(DIST)/coverage.out -coverpkg=$(COVER_PKGS) ./...
	@GO="$(GO)" scripts/coverage-gates.sh $(DIST)/coverage.out

test-privacy: $(CACHE) ## Canary suite, never-opened files and tables, path checks
	$(GO) test -count=1 -run 'Canary|NeverOpened|StatementsAllowList|NoPaths|SourcesUntouched|NoInternalFields|NetworkAllowList' ./...

test-platform: $(CACHE) ## OS-specific tests (paths, stat); run natively on macOS with NATIVE=1
	$(GO) test -count=1 -run 'Platform|Discover|EnsureDataDir|Open|Resolve' ./internal/...

FUZZTIME ?= 15s
FUZZ_TARGETS := internal/collectors/claude:FuzzDecodeLine internal/collectors/opencode:FuzzDecode \
	internal/currency:FuzzParsePTAX internal/pricing:FuzzParseFile \
	internal/config:FuzzParseFile internal/sourcefs:FuzzJSONL internal/privacy:FuzzProjectName \
	internal/generator:FuzzEncodeJSON internal/collectors/cursor:FuzzBubble
fuzz: $(CACHE) ## Run every fuzz target for FUZZTIME (corpus committed under testdata/fuzz)
	@for t in $(FUZZ_TARGETS); do pkg=$${t%%:*}; fn=$${t##*:}; echo "fuzz $$pkg $$fn"; \
		$(GO) test -run '^$$' -fuzz "^$$fn$$" -fuzztime $(FUZZTIME) ./$$pkg || exit 1; done

bench: $(CACHE) ## Benchmarks (baseline in docs/benchmarks.md)
	$(GO) test -run '^$$' -bench . -benchmem ./...

bench-large: $(CACHE) ## Large scenarios (1M lines, 10M events); nightly/manual
	SEETOK_BENCH_LARGE=1 $(GO) test -run '^$$' -bench Large -benchmem -timeout 2h ./internal/benchmarks/

vuln: $(CACHE) ## govulncheck
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

license-check: $(CACHE) ## Every Go module has an allowed license
	$(GO) run github.com/google/go-licenses/v2@$(GO_LICENSES_VERSION) check ./... \
		--allowed_licenses=MIT,BSD-2-Clause,BSD-3-Clause,ISC,Apache-2.0,MPL-2.0,Zlib,CC0-1.0,Unlicense,LGPL-3.0,GPL-3.0

notices: $(CACHE) ## Regenerate THIRD_PARTY_NOTICES.md; CI fails when it is stale
	@scripts/notices.sh > THIRD_PARTY_NOTICES.md.new && mv THIRD_PARTY_NOTICES.md.new THIRD_PARTY_NOTICES.md
	@git diff --exit-code THIRD_PARTY_NOTICES.md >/dev/null 2>&1 || (echo "THIRD_PARTY_NOTICES.md changed: commit it"; [ -z "$${CI:-}" ])

fixtures-check: ## Fixtures hold no home path, email or token-like string
	@scripts/fixtures-check.sh

opencode-fixture: $(CACHE) ## Run the pinned OpenCode (tools.mk) in Docker against a local mock; report + raw dump in bin/opencode-fixture/
	@OPENCODE_VERSION=$(OPENCODE_VERSION) OPENCODE_SHA256_AMD64=$(OPENCODE_SHA256_AMD64) OPENCODE_SHA256_ARM64=$(OPENCODE_SHA256_ARM64) \
		GO_CACHE=$(CACHE)/go scripts/opencode-fixture.sh "$(GOLANG_IMAGE)"

##@ App
.PHONY: run collect export serve doctor
run: build ## Default run (collect, serve, print the URL); NATIVE=1 recommended
	./bin/seetok

collect: build ## seetok collect --summary
	./bin/seetok collect --summary

export: build ## seetok export (offline HTML)
	./bin/seetok export

serve: build ## seetok serve (read-only)
	./bin/seetok serve

doctor: build ## seetok doctor
	./bin/seetok doctor

##@ Docker
.PHONY: docker-build docker-scan hadolint docker-run docker-push docker-sign check-ci-secrets
docker-build: ## Build the local image seetok:<VERSION>
	docker build --build-arg GOLANG_IMAGE=$(GOLANG_IMAGE) --build-arg DISTROLESS_IMAGE=$(DISTROLESS_IMAGE) \
		--build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) \
		--build-arg SOURCE_DATE_EPOCH=$(SOURCE_DATE_EPOCH) -t seetok:$(VERSION) .

docker-scan: ## trivy: vulnerabilities, secrets, misconfigurations (fail on HIGH/CRITICAL)
	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock -v $(CACHE)/trivy:/root/.cache $(TRIVY_IMAGE) \
		image --exit-code 1 --severity HIGH,CRITICAL --scanners vuln,secret,misconfig seetok:$(VERSION)
	@mkdir -p $(DIST) && touch $(DIST)/docker-scan-$(COMMIT).ok

hadolint: ## Lint the Dockerfile
	$(HADOLINT) - < Dockerfile

docker-run: docker-build ## Run the image with ~/.claude mounted read-only
	docker run --rm -p 127.0.0.1:8742:8080 -v $(HOME)/.claude:/sources/claude:ro -e SEETOK_CLAUDE_PATHS=/sources/claude \
		-e SEETOK_NO_DEFAULT_PATHS=1 -v seetok-data:/data seetok:$(VERSION)

docker-push: ## Maintainer only, local: multi-arch push to Docker Hub (asks for credentials; see docs/release.md)
	@IMAGE=$(IMAGE) VERSION=$(VERSION) GOLANG_IMAGE=$(GOLANG_IMAGE) DISTROLESS_IMAGE=$(DISTROLESS_IMAGE) \
		COMMIT=$(COMMIT) BUILD_DATE=$(BUILD_DATE) SOURCE_DATE_EPOCH=$(SOURCE_DATE_EPOCH) scripts/docker-push.sh

docker-sign: ## Optional, local: keyless cosign signature of the pushed digest (cosign from a pinned image; NATIVE=1 uses mise)
	@IMAGE=$(IMAGE) VERSION=$(VERSION) COSIGN_IMAGE=$(COSIGN_IMAGE) COSIGN_VERSION=$(COSIGN_VERSION) NATIVE=$(NATIVE) \
		scripts/docker-push.sh --sign-only

check-ci-secrets: ## Fail if a workflow logs in to a registry, pushes images or uses a registry secret
	@scripts/check-ci-secrets.sh

##@ Docs
.PHONY: docs-lint mermaid-validate screenshots
docs-lint: ## markdownlint + TOC markers + relative links
	docker run --rm -v $(CURDIR):/workdir $(MARKDOWNLINT_IMAGE) "**/*.md"
	@scripts/docs-check.sh

mermaid-validate: ## Render every Mermaid block with mermaid-cli; fail on any error
	@scripts/mermaid-validate.sh "$(MERMAID_IMAGE)"

screenshots: build ## Screenshots of every view and logo PNGs (fixture data only) into docs/
	@GO_RUN="$(GO)" scripts/screenshots.sh "$(PLAYWRIGHT_IMAGE)"

##@ E2E
.PHONY: test-e2e-offline
test-e2e-offline: $(CACHE) ## Playwright, network blocked: offline export + served UI (Chromium, Firefox)
	$(GO) run -tags tools ./tools/e2efixtures
	$(DOCKER_RUN) -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=$$(docker version -f '{{.Server.Arch}}') $(GOLANG_IMAGE) \
		go build -trimpath -ldflags "$(LDFLAGS)" -o test/e2e/.work/seetok ./cmd/seetok
	docker build --build-arg PLAYWRIGHT_IMAGE=$(PLAYWRIGHT_IMAGE) -t seetok-e2e test/e2e
	docker run --rm --network none --ipc=host -u $(UID):$(GID) -e HOME=/tmp -v $(CURDIR):/src -w /src/test/e2e seetok-e2e

##@ Version
.PHONY: version sync-version check-versions bump-patch bump-minor bump-major release release-verify ci
version: ## Print VERSION
	@echo $(VERSION)

sync-version: ## Propagate VERSION to CHANGELOG and Dockerfile defaults
	@scripts/sync-version.sh

check-versions: ## VERSION, CHANGELOG, Dockerfile, GO_VERSION consumers and image pins agree
	@scripts/check-versions.sh

bump-patch bump-minor bump-major: ## Bump VERSION (after 1.0.0) and open a new CHANGELOG section
	@scripts/bump.sh $(@:bump-%=%)

release: ## Maintainer: clean tree, release-verify, date CHANGELOG, commit, annotated tag (never pushes)
	@scripts/release.sh

release-verify: ci build-all docker-build docker-scan ## Everything CI runs plus builds and the image scan

ci: check-deps check-versions check-ci-secrets mod-download prices-check web-typecheck web-check lint vet test-race test-coverage test-privacy fixtures-check fuzz vuln license-check notices build-all docker-build docker-scan hadolint docs-lint mermaid-validate test-e2e-offline ## Everything CI runs
