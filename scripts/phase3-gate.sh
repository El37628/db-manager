#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

TMP_DATA_1=""
TMP_DATA_2=""
TMP_OUT_DIR=""
SRV_PID=""
DBS_UP="false"

cleanup() {
  if [[ -n "$SRV_PID" ]] && kill -0 "$SRV_PID" 2>/dev/null; then
    kill -TERM "$SRV_PID" 2>/dev/null || true
    wait "$SRV_PID" 2>/dev/null || true
  fi
  if [[ "$DBS_UP" == "true" ]]; then
    docker compose --profile dbs down -v >/dev/null 2>&1 || true
  fi
  if [[ -n "$TMP_DATA_1" && -d "$TMP_DATA_1" ]]; then
    rm -rf "$TMP_DATA_1"
  fi
  if [[ -n "$TMP_DATA_2" && -d "$TMP_DATA_2" ]]; then
    rm -rf "$TMP_DATA_2"
  fi
  if [[ -n "$TMP_OUT_DIR" && -d "$TMP_OUT_DIR" ]]; then
    rm -rf "$TMP_OUT_DIR"
  fi
}
trap cleanup EXIT

echo "==> [1/8] Frontend lint, typecheck, unit tests, and production build"
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build

echo "==> [2/8] Go vet, unit race tests, and binaries build"
go vet ./cmd/... ./internal/... ./migrations/... ./tests/... ./web
go test -race -count=1 -v ./cmd/... ./internal/... ./migrations/... ./web
mkdir -p bin
go build -o bin/db-manager ./cmd/server
go build -o bin/benchseed ./cmd/benchseed
go build -o bin/benchrun ./cmd/benchrun

echo "==> [3/8] Static security & UI skill checks"
if grep -rnE "dangerouslySetInnerHTML|innerHTML|outerHTML|document\.write|\balert\(|\bconfirm\(|\bprompt\(" web/src; then
  echo "ERROR: Prohibited unsafe DOM/dialog pattern detected in web/src"
  exit 1
fi
if grep -rnE "transition-all|100vw|100vh" web/src; then
  echo "ERROR: Prohibited CSS anti-pattern detected in web/src"
  exit 1
fi
if grep -rnF "style={{" web/src; then
  echo "ERROR: Inline style attribute prohibited by strict CSP"
  exit 1
fi
if grep -rnE "(^|[^0-9])0\.0\.0\.0([^0-9]|$)" internal/ cmd/ tests/ web/src --include='*_test.go' --include='*.test.ts' --include='*.test.tsx'; then
  echo "ERROR: Test listener must bind strictly to 127.0.0.1, never 0.0.0.0"
  exit 1
fi

echo "==> [4/8] Boot disposable MySQL 8.4 and MariaDB 11.4 fixtures"
DBS_UP="true"
docker compose --profile dbs down -v >/dev/null 2>&1 || true
docker compose --profile dbs up -d --wait

echo "==> [5/8] Run live MySQL 8.4 & MariaDB 11.4 Phase 2 + Phase 3 Go integration tests"
DB_INTEGRATION=1 go test -race -count=1 -v ./tests/integration/...

echo "==> [6/8] Seed 100k, 1M, wide-col, large-cell, and keyless datasets & capture benchmarks"
TMP_OUT_DIR="$(mktemp -d)"
BENCH_JSON="${PHASE3_BENCH_JSON:-${TMP_OUT_DIR}/bench-mysql.json}"
BENCH_MD="${PHASE3_BENCH_MD:-${TMP_OUT_DIR}/bench-mysql.md}"

./bin/benchseed \
  --host 127.0.0.1 \
  --port 13306 \
  --user root \
  --password dev-only-root-pass \
  --database dbmanager_sandbox \
  --tiers 100k,1m

./bin/benchrun \
  --host 127.0.0.1 \
  --port 13306 \
  --dialect mysql \
  --user dbm_viewer \
  --password dev-only-viewer-pass \
  --database dbmanager_sandbox \
  --iterations 30 \
  --out-json "$BENCH_JSON" \
  --out-md "$BENCH_MD"

echo "==> [7/8] Run Playwright headless Chromium Phase 3 E2E"
TMP_DATA_1="$(mktemp -d)"
MASTER_KEY_HEX="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
BOOTSTRAP_SECRET="phase3-bootstrap-secret-val"

APP_LISTEN_ADDR="127.0.0.1:18080" \
APP_DATA_DIR="$TMP_DATA_1" \
APP_BOOTSTRAP_SECRET="$BOOTSTRAP_SECRET" \
APP_MASTER_KEY="$MASTER_KEY_HEX" \
APP_SECURE_COOKIES="false" \
APP_ALLOW_LOOPBACK_DB="true" \
APP_ALLOWED_DB_PORTS="3306,13306,13307" \
./bin/db-manager >"${TMP_OUT_DIR}/server-p3.log" 2>&1 &
SRV_PID=$!

for _ in $(seq 1 50); do
  if curl -fsS http://127.0.0.1:18080/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done

/home/findteam/.pyenv/shims/python tests/e2e/phase3_verify.py \
  --base-url "http://127.0.0.1:18080" \
  --bootstrap-secret "$BOOTSTRAP_SECRET" \
  --mysql-port 13306 \
  --mariadb-port 13307 \
  --screenshot-dir "${PHASE3_SCREENSHOT_DIR:-}"

kill -TERM "$SRV_PID"
wait "$SRV_PID"
SRV_PID=""

echo "==> [8/8] Run Phase 2 Playwright regression suite"
TMP_DATA_2="$(mktemp -d)"
APP_LISTEN_ADDR="127.0.0.1:18080" \
APP_DATA_DIR="$TMP_DATA_2" \
APP_BOOTSTRAP_SECRET="$BOOTSTRAP_SECRET" \
APP_MASTER_KEY="$MASTER_KEY_HEX" \
APP_SECURE_COOKIES="false" \
APP_ALLOW_LOOPBACK_DB="true" \
APP_ALLOWED_DB_PORTS="3306,13306,13307" \
./bin/db-manager >"${TMP_OUT_DIR}/server-p2-reg.log" 2>&1 &
SRV_PID=$!

for _ in $(seq 1 50); do
  if curl -fsS http://127.0.0.1:18080/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done

/home/findteam/.pyenv/shims/python tests/e2e/phase2_verify.py \
  --base-url "http://127.0.0.1:18080" \
  --bootstrap-secret "$BOOTSTRAP_SECRET" \
  --mysql-port 13306 \
  --mariadb-port 13307

kill -TERM "$SRV_PID"
wait "$SRV_PID"
SRV_PID=""

docker compose --profile dbs down -v >/dev/null
DBS_UP="false"

echo "Phase 3 validation gate PASSED."
