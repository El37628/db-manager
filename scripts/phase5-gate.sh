#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

TMP_DATA_1=""
TMP_DATA_2=""
TMP_DATA_3=""
TMP_DATA_4=""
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
  for d in "$TMP_DATA_1" "$TMP_DATA_2" "$TMP_DATA_3" "$TMP_DATA_4" "$TMP_OUT_DIR"; do
    if [[ -n "$d" && -d "$d" ]]; then
      rm -rf "$d"
    fi
  done
}
trap cleanup EXIT

start_test_server() {
  local data_dir="$1"
  local log_file="$2"
  APP_LISTEN_ADDR="127.0.0.1:18080" \
  APP_DATA_DIR="$data_dir" \
  APP_BOOTSTRAP_SECRET="$BOOTSTRAP_SECRET" \
  APP_MASTER_KEY="$MASTER_KEY_HEX" \
  APP_SECURE_COOKIES="false" \
  APP_ALLOW_LOOPBACK_DB="true" \
  APP_ALLOWED_DB_PORTS="3306,13306,13307" \
  ./bin/db-manager >"$log_file" 2>&1 &
  SRV_PID=$!

  for _ in $(seq 1 50); do
    if curl -fsS http://127.0.0.1:18080/api/v1/ready >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.1
  done
  echo "Server failed to become ready; log:"
  cat "$log_file"
  return 1
}

stop_test_server() {
  if [[ -n "$SRV_PID" ]] && kill -0 "$SRV_PID" 2>/dev/null; then
    kill -TERM "$SRV_PID"
    wait "$SRV_PID"
    SRV_PID=""
  fi
}

echo "==> [1/9] Frontend lint, typecheck, unit tests, and production build"
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build

echo "==> [2/9] Go format check, vet, unit race tests, and binary build"
if [[ -n "$(gofmt -l internal/app internal/config internal/connections internal/httpapi/handlers_phase2.go internal/httpapi/handlers_phase5.go internal/httpapi/router.go internal/mutate internal/query/classifier.go internal/storage tests/integration/phase5_mutate_test.go)" ]]; then
  echo "ERROR: Unformatted Phase 5 Go files detected:"
  gofmt -l internal/app internal/config internal/connections internal/httpapi/handlers_phase2.go internal/httpapi/handlers_phase5.go internal/httpapi/router.go internal/mutate internal/query/classifier.go internal/storage tests/integration/phase5_mutate_test.go
  exit 1
fi
go vet ./cmd/... ./internal/... ./migrations/... ./tests/... ./web
go test -race -count=1 -v ./cmd/... ./internal/... ./migrations/... ./web
mkdir -p bin
go build -o bin/db-manager ./cmd/server

echo "==> [3/9] OpenAPI schema & Phase 5 endpoint validation"
/home/findteam/.pyenv/shims/python -c '
import yaml
with open("api/openapi.yaml", "r", encoding="utf-8") as f:
    spec = yaml.safe_load(f)
paths = spec.get("paths", {})
required = [
    "/users",
    "/audit",
    "/connections/{id}/grants",
    "/connections/{id}/mutations/preview",
    "/connections/{id}/rows/insert",
    "/connections/{id}/rows/update",
    "/connections/{id}/rows/delete",
    "/connections/{id}/schema/preview",
    "/connections/{id}/schema/apply",
    "/connections/{id}/sql/write/preview",
    "/connections/{id}/sql/write/execute",
    "/connections/{id}/transactions",
    "/connections/{id}/transactions/{txId}/commit",
    "/connections/{id}/transactions/{txId}/rollback",
]
missing = [p for p in required if p not in paths]
assert not missing, f"Missing Phase 5 OpenAPI paths: {missing}"
print(f"OpenAPI spec valid: {len(paths)} total paths including all {len(required)} Phase 5 checks.")
'

echo "==> [4/9] Static security & UI token compliance checks"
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
if grep -rnE "#[0-9a-fA-F]{3,8}\b|rgba?\(|oklch\(" web/src/features web/src/components; then
  echo "ERROR: Literal color value detected outside semantic tokens in features/components"
  exit 1
fi
if grep -rnE "(^|[^0-9])0\.0\.0\.0([^0-9]|$)" internal/ cmd/ tests/ web/src --include='*_test.go' --include='*.test.ts' --include='*.test.tsx'; then
  echo "ERROR: Test listener must bind strictly to 127.0.0.1, never 0.0.0.0"
  exit 1
fi

echo "==> [5/9] Boot disposable MySQL 8.4 and MariaDB 11.4 fixtures"
DBS_UP="true"
docker compose --profile dbs down -v >/dev/null 2>&1 || true
docker compose --profile dbs up -d --wait

echo "==> [6/9] Run live MySQL 8.4 & MariaDB 11.4 Phases 2-5 Go integration tests"
DB_INTEGRATION=1 go test -race -count=1 -v ./tests/integration/...

TMP_OUT_DIR="$(mktemp -d)"
MASTER_KEY_HEX="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
BOOTSTRAP_SECRET="phase5-bootstrap-secret-val"

echo "==> [7/9] Run Playwright headless Chromium Phase 5 E2E"
TMP_DATA_1="$(mktemp -d)"
start_test_server "$TMP_DATA_1" "${TMP_OUT_DIR}/server-p5.log"
/home/findteam/.pyenv/shims/python tests/e2e/phase5_verify.py \
  --base-url "http://127.0.0.1:18080" \
  --bootstrap-secret "$BOOTSTRAP_SECRET" \
  --mysql-port 13306 \
  --mariadb-port 13307 \
  --screenshot-dir "${PHASE5_SCREENSHOT_DIR:-}"
stop_test_server

echo "==> [8/9] Run Phases 4, 3, and 2 Playwright regression suites"
TMP_DATA_2="$(mktemp -d)"
start_test_server "$TMP_DATA_2" "${TMP_OUT_DIR}/server-p4-reg.log"
/home/findteam/.pyenv/shims/python tests/e2e/phase4_verify.py \
  --base-url "http://127.0.0.1:18080" \
  --bootstrap-secret "$BOOTSTRAP_SECRET" \
  --mysql-port 13306 \
  --mariadb-port 13307
stop_test_server

TMP_DATA_3="$(mktemp -d)"
start_test_server "$TMP_DATA_3" "${TMP_OUT_DIR}/server-p3-reg.log"
/home/findteam/.pyenv/shims/python tests/e2e/phase3_verify.py \
  --base-url "http://127.0.0.1:18080" \
  --bootstrap-secret "$BOOTSTRAP_SECRET" \
  --mysql-port 13306 \
  --mariadb-port 13307
stop_test_server

TMP_DATA_4="$(mktemp -d)"
start_test_server "$TMP_DATA_4" "${TMP_OUT_DIR}/server-p2-reg.log"
/home/findteam/.pyenv/shims/python tests/e2e/phase2_verify.py \
  --base-url "http://127.0.0.1:18080" \
  --bootstrap-secret "$BOOTSTRAP_SECRET" \
  --mysql-port 13306 \
  --mariadb-port 13307
stop_test_server

echo "==> [9/9] Tear down disposable DB fixtures"
docker compose --profile dbs down -v >/dev/null
DBS_UP="false"

echo "Phase 5 validation gate PASSED."
