#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

TMP_DATA_DIR=""
TMP_OUT_DIR=""
SRV_PID=""
DBS_UP="false"
DOCKER_VOL="db-manager-phase2-persist-vol"
DOCKER_C1="db-manager-phase2-c1"
DOCKER_C2="db-manager-phase2-c2"

cleanup() {
  if [[ -n "$SRV_PID" ]] && kill -0 "$SRV_PID" 2>/dev/null; then
    kill -TERM "$SRV_PID" 2>/dev/null || true
    wait "$SRV_PID" 2>/dev/null || true
  fi
  if [[ "$DBS_UP" == "true" ]]; then
    docker compose --profile dbs down -v >/dev/null 2>&1 || true
  fi
  docker rm -f "$DOCKER_C1" "$DOCKER_C2" >/dev/null 2>&1 || true
  docker volume rm -f "$DOCKER_VOL" >/dev/null 2>&1 || true
  if [[ -n "$TMP_DATA_DIR" && -d "$TMP_DATA_DIR" ]]; then
    rm -rf "$TMP_DATA_DIR"
  fi
  if [[ -n "$TMP_OUT_DIR" && -d "$TMP_OUT_DIR" ]]; then
    rm -rf "$TMP_OUT_DIR"
  fi
}
trap cleanup EXIT

echo "==> [1/7] Frontend lint, typecheck, unit tests, and production build"
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build

echo "==> [2/7] Go vet, unit race tests, and embedded binary build"
go vet ./cmd/... ./internal/... ./migrations/... ./tests/... ./web
go test -race -count=1 -v ./cmd/... ./internal/... ./migrations/... ./web
mkdir -p bin
go build -o bin/db-manager ./cmd/server

echo "==> [3/7] Static security & UI skill checks"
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

echo "==> [4/7] Boot disposable MySQL 8.4 and MariaDB 11.4 fixtures"
DBS_UP="true"
docker compose --profile dbs down -v >/dev/null 2>&1 || true
docker compose --profile dbs up -d --wait

echo "==> [5/7] Run live MySQL 8.4 & MariaDB 11.4 Go integration tests"
DB_INTEGRATION=1 go test -race -count=1 -v ./tests/integration/...

echo "==> [6/7] Run Playwright headless Chromium Phase 2 E2E against live MySQL & MariaDB"
TMP_DATA_DIR="$(mktemp -d)"
TMP_OUT_DIR="$(mktemp -d)"
MASTER_KEY_HEX="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
BOOTSTRAP_SECRET="phase2-bootstrap-secret-val"

APP_LISTEN_ADDR="127.0.0.1:18080" \
APP_DATA_DIR="$TMP_DATA_DIR" \
APP_BOOTSTRAP_SECRET="$BOOTSTRAP_SECRET" \
APP_MASTER_KEY="$MASTER_KEY_HEX" \
APP_SECURE_COOKIES="false" \
APP_ALLOW_LOOPBACK_DB="true" \
APP_ALLOWED_DB_PORTS="3306,13306,13307" \
./bin/db-manager >"${TMP_OUT_DIR}/server.log" 2>&1 &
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
  --mariadb-port 13307 \
  --screenshot-dir "${PHASE2_SCREENSHOT_DIR:-}"

kill -TERM "$SRV_PID"
wait "$SRV_PID"
SRV_PID=""

echo "==> [7/7] Docker encrypted credential persistence check across container restarts"
docker build -t db-manager:phase2-test .
docker volume create "$DOCKER_VOL" >/dev/null

docker run -d --name "$DOCKER_C1" \
  --read-only --tmpfs /tmp:size=64m --cap-drop ALL --security-opt no-new-privileges:true \
  -p 127.0.0.1:18081:8080 \
  -v "${DOCKER_VOL}:/data" \
  -e APP_BOOTSTRAP_SECRET="$BOOTSTRAP_SECRET" \
  -e APP_MASTER_KEY="$MASTER_KEY_HEX" \
  -e APP_SECURE_COOKIES="false" \
  -e APP_ALLOWED_DB_CIDRS="192.0.2.0/24" \
  db-manager:phase2-test >/dev/null

for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18081/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.15
done

# Bootstrap & create an encrypted profile inside container 1
curl -fsS -c "${TMP_OUT_DIR}/cookies.txt" http://127.0.0.1:18081/api/v1/auth/csrf > "${TMP_OUT_DIR}/csrf.json"
CSRF_TOK=$(python3 -c "import json; print(json.load(open('${TMP_OUT_DIR}/csrf.json'))['csrf_token'])")
curl -fsS -b "${TMP_OUT_DIR}/cookies.txt" -c "${TMP_OUT_DIR}/cookies.txt" \
  -H "Content-Type: application/json" -H "X-CSRF-Token: ${CSRF_TOK}" \
  -d "{\"bootstrap_secret\":\"${BOOTSTRAP_SECRET}\",\"username\":\"admin\",\"display_name\":\"Admin\",\"password\":\"very-strong-pass-123\"}" \
  http://127.0.0.1:18081/api/v1/setup > "${TMP_OUT_DIR}/setup.json"
CSRF_TOK=$(python3 -c "import json; print(json.load(open('${TMP_OUT_DIR}/setup.json'))['csrf_token'])")
curl -fsS -b "${TMP_OUT_DIR}/cookies.txt" \
  -H "Content-Type: application/json" -H "X-CSRF-Token: ${CSRF_TOK}" \
  -d '{"name":"persisted-profile","dialect":"mysql","host":"192.0.2.10","port":3306,"default_database":"app","tls_mode":"verify_full","username":"dbm_viewer","password":"secret-db-password","read_only":true}' \
  http://127.0.0.1:18081/api/v1/connections >/dev/null

docker rm -f "$DOCKER_C1" >/dev/null

docker run -d --name "$DOCKER_C2" \
  --read-only --tmpfs /tmp:size=64m --cap-drop ALL --security-opt no-new-privileges:true \
  -p 127.0.0.1:18081:8080 \
  -v "${DOCKER_VOL}:/data" \
  -e APP_MASTER_KEY="$MASTER_KEY_HEX" \
  -e APP_SECURE_COOKIES="false" \
  -e APP_ALLOWED_DB_CIDRS="192.0.2.0/24" \
  db-manager:phase2-test >/dev/null

for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18081/api/v1/ready >/dev/null 2>&1; then
    break
  fi
  sleep 0.15
done

curl -fsS -b "${TMP_OUT_DIR}/cookies.txt" http://127.0.0.1:18081/api/v1/connections | grep -q '"persisted-profile"'
if curl -fsS -b "${TMP_OUT_DIR}/cookies.txt" http://127.0.0.1:18081/api/v1/connections | grep -q 'secret-db-password'; then
  echo "ERROR: decrypted DB password leaked in connections JSON"
  exit 1
fi

docker rm -f "$DOCKER_C2" >/dev/null
docker volume rm "$DOCKER_VOL" >/dev/null
docker compose --profile dbs down -v >/dev/null
DBS_UP="false"

echo "Phase 2 validation gate PASSED."
