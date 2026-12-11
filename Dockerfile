# SPDX-License-Identifier: GPL-3.0-only
# seetok image: static binary on distroless, non-root, read-only root filesystem
# compatible. ARG defaults must match tools.mk (make check-versions).

ARG GOLANG_IMAGE=golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f
ARG DISTROLESS_IMAGE=gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

FROM ${GOLANG_IMAGE} AS build
ARG VERSION=1.0.1
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
ARG SOURCE_DATE_EPOCH=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false \
      -ldflags "-s -w -X github.com/aeciopires/seetok/internal/version.Version=${VERSION} -X github.com/aeciopires/seetok/internal/version.Commit=${COMMIT} -X github.com/aeciopires/seetok/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/seetok ./cmd/seetok \
 && mkdir -p /out/data /out/licenses \
 && cp LICENSE THIRD_PARTY_NOTICES.md /out/licenses/

FROM ${DISTROLESS_IMAGE}
ARG VERSION=1.0.1
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.title="seetok" \
      org.opencontainers.image.description="See the tokens your AI coding tools use: a 100% local dashboard of token usage and estimated cost." \
      org.opencontainers.image.licenses="GPL-3.0-only" \
      org.opencontainers.image.source="https://github.com/aeciopires/seetok" \
      org.opencontainers.image.url="https://github.com/aeciopires/seetok" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}"
COPY --from=build /out/seetok /seetok
COPY --from=build /out/licenses /licenses
COPY --from=build --chown=65532:65532 /out/data /data
ENV SEETOK_CONTAINER=1 \
    SEETOK_LISTEN=:8080 \
    SEETOK_DATA_DIR=/data \
    SEETOK_CATALOG=/data/catalog.db
USER 65532:65532
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD ["/seetok", "healthcheck"]
ENTRYPOINT ["/seetok"]
CMD ["watch"]
