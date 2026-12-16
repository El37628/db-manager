#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

TMP_DATA_DIR=""
TMP_OUT_DIR=""
SMOKE_PID=""
DOCKER_VOLUME="db-manager-phase1-gate-vol"
DOCKER_C1="db-manager-phase1-c1"
DOCKER_C2="db-manager-phase1-c2"

cleanup() {
  if [[ -n "$SMOKE_PID" ]] && kill -0 "$SMOKE_PID" 2>/dev/null; then
    kill -TERM "$SMOKE_PID" 2>/dev/null || true
    wait "$SMOKE_PID" 2>/dev/null || true
  fi
  if [[ -n "$TMP_DATA_DIR" && -d "$TMP_DATA_DIR" ]]; then
    rm -rf "$TMP_DATA_DIR"
  fi
  if [[ -n "$TMP_OUT_DIR" && -d "$TMP_OUT_DIR" ]]; then
    rm -rf "$TMP_OUT_DIR"
  fi
  docker rm -f "$DOCKER_C1" "$DOCKER_C2" >/dev/null 2>&1 || true
  docker volume rm -f "$DOCKER_VOLUME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "==> [1/6] Frontend lint, typecheck, unit tests, and production build"
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build

echo "==> [2/6] Go vet, race tests, and embedded binary build"
go vet ./cmd/... ./internal/... ./migrations/... ./web
go test -race -count=1 -v ./cmd/... ./internal/... ./migrations/... ./web
mkdir -p bin
go build -o bin/db-manager ./cmd/server

echo "==> [3/6] Static security & UI skill checks"
if grep -rnE "dangerouslySetInnerHTML|innerHTML|outerHTML|document\.write|\balert\(|\bconfirm\(|\bprompt\(" web/src; then
  echo "ERROR: Prohibited unsafe DOM/dialog pattern detected in web/src"
  exit 1
fi
if grep -rnE "transition-all|100vw|100vh" web/src; then
  echo "ERROR: Prohibited CSS anti-pattern detected in web/src"
  exit 1
fi
if grep -rnE "(^|[^0-9])0\.0\.0\.0([^0-9]|$)" internal/ cmd/ web/src --include='*_test.go' --include='*.test.ts' --include='*.test.tsx'; then
  echo "ERROR: Test listener must bind strictly to 127.0.0.1, never 0.0.0.0"
  exit 1
fi

echo "==> [4/6] Embedded binary smoke check (loopback 127.0.0.1:18080)"
TMP_DATA_DIR="$(mktemp -d)"
TMP_OUT_DIR="$(mktemp -d)"
APP_LISTEN_ADDR="127.0.0.1:18080" APP_DATA_DIR="$TMP_DATA_DIR" ./bin/db-manager >"${TMP_OUT_DIR}/smoke.log" 2>&1 &
SMOKE_PID=$!

for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18080/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.15
done

curl -fsS -D "${TMP_OUT_DIR}/health-headers.txt" http://127.0.0.1:18080/api/v1/health | grep -q '"status":"ok"'
curl -fsS http://127.0.0.1:18080/api/v1/ready | grep -q '"storage":"ok"'

grep -qi "Content-Security-Policy: .*script-src 'self'" "${TMP_OUT_DIR}/health-headers.txt"
grep -qi "X-Content-Type-Options: nosniff" "${TMP_OUT_DIR}/health-headers.txt"
grep -qi "X-Frame-Options: DENY" "${TMP_OUT_DIR}/health-headers.txt"
grep -qi "Permissions-Policy: camera=(), microphone=(), geolocation=()" "${TMP_OUT_DIR}/health-headers.txt"
grep -qi "Cache-Control: no-store" "${TMP_OUT_DIR}/health-headers.txt"

API_404_STATUS=$(curl -s -o "${TMP_OUT_DIR}/404.json" -w "%{http_code}" http://127.0.0.1:18080/api/v1/does-not-exist)
test "$API_404_STATUS" -eq 404
grep -q '"code":"not_found"' "${TMP_OUT_DIR}/404.json"

TRACE_STATUS=$(curl -s -o /dev/null -w "%{http_code}" -X TRACE http://127.0.0.1:18080/api/v1/health)
test "$TRACE_STATUS" -eq 405

SPA_STATUS=$(curl -s -o "${TMP_OUT_DIR}/spa.html" -w "%{http_code}" http://127.0.0.1:18080/connections)
test "$SPA_STATUS" -eq 200
grep -q "<title>DB Manager</title>" "${TMP_OUT_DIR}/spa.html"

kill -TERM "$SMOKE_PID"
wait "$SMOKE_PID"
SMOKE_PID=""

echo "==> [5/6] Docker image build & runtime hardening checks"
docker build -t db-manager:phase1-test .
IMAGE_BYTES=$(docker image inspect db-manager:phase1-test --format '{{.Size}}')
echo "Docker uncompressed image bytes: ${IMAGE_BYTES}"
if docker run --rm --entrypoint sh db-manager:phase1-test -c "command -v node" >/dev/null 2>&1; then
  echo "ERROR: node runtime found in final Docker image"
  exit 1
fi
RUNTIME_UID=$(docker run --rm --entrypoint id db-manager:phase1-test -u)
test "$RUNTIME_UID" = "10001"

echo "==> [6/6] Docker volume persistence across restarts (127.0.0.1:18081)"
docker volume create "$DOCKER_VOLUME" >/dev/null
docker run -d --name "$DOCKER_C1" --read-only --tmpfs /tmp:size=64m --cap-drop ALL --security-opt no-new-privileges:true -p 127.0.0.1:18081:8080 -v "${DOCKER_VOLUME}:/data" db-manager:phase1-test >/dev/null
for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18081/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.15
done
curl -fsS http://127.0.0.1:18081/api/v1/ready | grep -q '"storage":"ok"'
curl -fsS http://127.0.0.1:18081/ | grep -q "<title>DB Manager</title>"
docker rm -f "$DOCKER_C1" >/dev/null

docker run -d --name "$DOCKER_C2" --read-only --tmpfs /tmp:size=64m --cap-drop ALL --security-opt no-new-privileges:true -p 127.0.0.1:18081:8080 -v "${DOCKER_VOLUME}:/data" db-manager:phase1-test >/dev/null
for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18081/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.15
done
curl -fsS http://127.0.0.1:18081/api/v1/ready | grep -q '"storage":"ok"'
docker rm -f "$DOCKER_C2" >/dev/null
docker volume rm "$DOCKER_VOLUME" >/dev/null

echo "Phase 1 validation gate PASSED."
