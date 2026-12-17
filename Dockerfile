# Stage 1: Build frontend static assets
FROM --platform=$BUILDPLATFORM node:22-alpine@sha256:83d923b3c7447fd998cbada9d918d67f64efc7375a104f4ce681f0e8cd496400 AS frontend
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary with embedded SPA
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine@sha256:d34389256c71ba781b9caf896befc399bc5327885fe91de8d3edf449a6c04b2c AS backend
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/
COPY web/embed.go ./web/embed.go
COPY --from=frontend /src/web/dist ./web/dist

ARG TARGETOS
ARG TARGETARCH
ARG APP_BUILD_VERSION=1.0.0-rc.1
RUN --mount=type=cache,target=/root/.cache/go-build \
  CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
  go build -trimpath -ldflags="-s -w -X main.buildVersion=${APP_BUILD_VERSION}" -o /out/db-manager ./cmd/server

# Stage 3: Minimal non-root runtime image (no Node.js runtime)
FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

ARG APP_BUILD_VERSION=1.0.0-rc.1
ARG APP_BUILD_REVISION=unknown
LABEL org.opencontainers.image.title="DB Manager" \
      org.opencontainers.image.version="$APP_BUILD_VERSION" \
      org.opencontainers.image.revision="$APP_BUILD_REVISION" \
      org.opencontainers.image.licenses="Apache-2.0"

# The pinned Alpine root filesystem already ships ca-certificates-bundle.
RUN test -s /etc/ssl/certs/ca-certificates.crt \
  && addgroup -g 10001 -S appgroup \
  && adduser -u 10001 -S -G appgroup -H -s /sbin/nologin appuser \
  && mkdir -p /data \
  && chown 10001:10001 /data \
  && chmod 0700 /data

COPY --from=backend /out/db-manager /usr/local/bin/db-manager

USER 10001:10001

ENV APP_LISTEN_ADDR=0.0.0.0:8080 \
    APP_DATA_DIR=/data \
    APP_LOG_LEVEL=info \
    APP_LOG_FORMAT=json

EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/api/v1/health || exit 1

ENTRYPOINT ["/usr/local/bin/db-manager"]
