# syntax=docker/dockerfile:1.7
# Waywatch container image: one static binary on a distroless base, running
# as a non-root user with a single persistent volume at /data.

ARG GO_VERSION=1.27.5
ARG NODE_VERSION=24

# ---- frontend (built once, on the build platform)
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS frontend
WORKDIR /src/frontend
RUN corepack enable
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY frontend/ ./
RUN mkdir -p /src/internal/web/dist && pnpm build

# ---- backend (cross-compiled for the target platform; no cgo)
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=frontend /src/internal/web/dist ./internal/web/dist
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/waywatch ./cmd/waywatch
RUN mkdir -p /out/data

# ---- runtime
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="Waywatch" \
      org.opencontainers.image.description="Monitoring, analytics and diagnostics for Emby, Jellyfin, Plex and Silo media servers" \
      org.opencontainers.image.vendor="Waywatch" \
      org.opencontainers.image.licenses="PolyForm-Noncommercial-1.0.0"
COPY --from=backend /out/waywatch /usr/local/bin/waywatch
COPY LICENSE.md THIRD_PARTY_NOTICES.md /usr/share/doc/waywatch/
COPY --from=backend --chown=65532:65532 /out/data /data
ENV WAYWATCH_DATA_DIR=/data WAYWATCH_LISTEN=:8181
VOLUME ["/data"]
EXPOSE 8181
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/waywatch", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/waywatch"]
