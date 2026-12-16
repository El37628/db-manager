# Stage 1: Build frontend static assets
FROM node:22-alpine AS frontend
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary with embedded SPA
FROM golang:1.26.12-alpine AS backend
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/
COPY web/embed.go ./web/embed.go
COPY --from=frontend /src/web/dist ./web/dist

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/db-manager ./cmd/server

# Stage 3: Minimal non-root runtime image (no Node.js runtime)
FROM alpine:3.21

RUN apk add --no-cache ca-certificates \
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
