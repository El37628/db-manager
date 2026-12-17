#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"
scratch="$(mktemp -d)"
project="db-manager-phase6-$$"
image="db-manager:phase6-gate-$$"
previous_image="db-manager:phase8-previous-$$"
upgrade_volume="$project-upgrade"
volume="$project-state"
python_bin="${PHASE6_PYTHON:-$HOME/.pyenv/shims/python}"
if [[ ! -x "$python_bin" ]]; then
  python_bin=python3
fi
export PYTHONDONTWRITEBYTECODE=1
server_pid=""
compose_started=false
image_built=false
dist_snapshotted=false
base_url=""
bootstrap_secret="disposable-phase6-gate-bootstrap-secret"
master_key="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
export DEV_MYSQL_ROOT_PASSWORD="dev-only-root-pass"
export DEV_MARIADB_ROOT_PASSWORD="dev-only-root-pass"

compose() {
  docker compose --project-name "$project" -f compose.yaml -f "$scratch/compose.override.yaml" "${hotel_overlay[@]}" --profile dbs "$@"
}

hotel_overlay=()
if [[ "${DB_PHASE8_HOTEL:-}" == 1 ]]; then
  hotel_overlay=(-f "$scratch/compose.hotel.yaml")
  cat >"$scratch/compose.hotel.yaml" <<'YAML'
services:
  mysql-dev:
    volumes:
      - ./tests/fixtures/phase8-hotel.sql:/docker-entrypoint-initdb.d/03-phase8-hotel.sql:ro
  mariadb-dev:
    volumes:
      - ./tests/fixtures/phase8-hotel.sql:/docker-entrypoint-initdb.d/03-phase8-hotel.sql:ro
YAML
fi

cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  if [[ "$compose_started" == true ]]; then
    compose down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  if [[ "$image_built" == true ]]; then
    docker volume rm "$volume" >/dev/null 2>&1 || true
    docker image rm "$image" >/dev/null 2>&1 || true
  fi
  if [[ "${DB_PHASE8_HOTEL:-}" == 1 ]]; then
    docker volume rm "$upgrade_volume" >/dev/null 2>&1 || true
    docker image rm "$previous_image" >/dev/null 2>&1 || true
  fi
  if [[ "$dist_snapshotted" == true ]]; then
    rm -rf web/dist
    mv "$scratch/dist" web/dist
  fi
  rm -rf "$scratch"
}
trap cleanup EXIT

stop_server() {
  kill -TERM "$server_pid"
  wait "$server_pid"
  server_pid=""
}

start_server() {
  local label="$1"
  local log="$scratch/$label.log"
  APP_LISTEN_ADDR="127.0.0.1:0" \
  APP_DATA_DIR="$scratch/$label-data" \
  APP_BOOTSTRAP_SECRET="$bootstrap_secret" \
  APP_MASTER_KEY="$master_key" \
  APP_SECURE_COOKIES=false \
  APP_ALLOW_LOOPBACK_DB=true \
  APP_ALLOWED_DB_PORTS="$TEST_MYSQL_PORT,$TEST_MARIADB_PORT" \
  "$scratch/db-manager" >"$log" 2>&1 &
  server_pid=$!
  local addr
  for _ in $(seq 1 80); do
    addr="$("$python_bin" -c 'import json, sys
for line in open(sys.argv[1], encoding="utf-8"):
    try:
        event = json.loads(line)
    except ValueError:
        continue
    if event.get("msg") == "db-manager server listening":
        print(event["addr"])
        break
' "$log")"
    if [[ -n "$addr" ]] && curl -fsS "http://$addr/api/v1/ready" >/dev/null 2>&1; then
      base_url="http://$addr"
      return
    fi
    if ! kill -0 "$server_pid" 2>/dev/null; then
      break
    fi
    sleep 0.1
  done
  cat "$log"
  return 1
}

echo "==> [1/7] Frontend lint, typecheck, tests, production build"
cp -a web/dist "$scratch/dist"
dist_snapshotted=true
npm --prefix web run lint
npm --prefix web run typecheck
npm --prefix web run test
npm --prefix web run build

echo "==> [2/7] Go formatting, vet, race tests, embedded build"
mapfile -t changed_go < <(
  git diff --name-only HEAD -- '*.go'
  git ls-files --others --exclude-standard -- '*.go'
)
if (( ${#changed_go[@]} )); then
  unformatted="$(gofmt -l "${changed_go[@]}")"
  if [[ -n "$unformatted" ]]; then
    printf 'Unformatted Go files:\n%s\n' "$unformatted"
    exit 1
  fi
fi
go vet ./cmd/... ./internal/... ./migrations/... ./tests/... ./web
go test -race -count=1 ./cmd/... ./internal/... ./migrations/... ./web
go build -o "$scratch/db-manager" ./cmd/server
go build -o "$scratch/benchseed" ./cmd/benchseed
go build -o "$scratch/benchrun" ./cmd/benchrun

echo "==> [3/7] Static security, OpenAPI, and UI conventions"
"$python_bin" -c 'import yaml
with open("api/openapi.yaml", encoding="utf-8") as source:
    spec = yaml.safe_load(source)
required = {"/jobs": "get", "/jobs/{id}": "get", "/jobs/{id}/download": "get",
            "/jobs/{id}/events": "get", "/jobs/{id}/cancel": "post",
            "/exports": "post", "/imports": "post", "/imports/preview": "post"}
paths = spec.get("paths", {})
for path, method in required.items():
    assert method in paths.get(path, {}), f"Missing OpenAPI operation {method.upper()} {path}"
print(f"{len(required)} required job operations documented")
'
if rg -n 'dangerouslySetInnerHTML|innerHTML|outerHTML|document\.write|\b(alert|confirm|prompt|eval)\(|transition-all|100vw|100vh|style=\{\{' web/src; then
  exit 1
fi
if rg -n '#[0-9a-fA-F]{3,8}\b|rgba?\(|oklch\(' web/src/features web/src/components; then
  exit 1
fi
if rg -n '(?:^|\D)0\.0\.0\.0(?:\D|$)' internal cmd tests web/src -g '*_test.go' -g '*.test.ts' -g '*.test.tsx' -g 'phase6*.py'; then
  exit 1
fi

echo "==> [4/7] Boot isolated disposable MySQL and MariaDB fixture ports"
cat >"$scratch/compose.override.yaml" <<'YAML'
services:
  mysql-dev:
    volumes:
      - ./tests/fixtures/phase6-jobs.sql:/docker-entrypoint-initdb.d/02-phase6-jobs.sql:ro
    ports: !override
      - "127.0.0.1::3306"
  mariadb-dev:
    volumes:
      - ./tests/fixtures/phase6-jobs.sql:/docker-entrypoint-initdb.d/02-phase6-jobs.sql:ro
    ports: !override
      - "127.0.0.1::3306"
YAML
start_fixtures() {
  local mysql_addr mariadb_addr
  compose_started=true
  compose up -d --wait mysql-dev mariadb-dev
  mysql_addr="$(compose port mysql-dev 3306)"
  mariadb_addr="$(compose port mariadb-dev 3306)"
  test "${mysql_addr%:*}" = 127.0.0.1
  test "${mariadb_addr%:*}" = 127.0.0.1
  export TEST_MYSQL_PORT="${mysql_addr##*:}"
  export TEST_MARIADB_PORT="${mariadb_addr##*:}"
  for server in mysql-dev mariadb-dev; do
    docker inspect --format '{{.Config.Image}} {{.Id}}' "$(compose ps -q "$server")"
  done
  compose exec -T mysql-dev sh -c 'MYSQL_PWD=$MYSQL_ROOT_PASSWORD mysql -uroot -Nse "SELECT VERSION()"'
  compose exec -T mariadb-dev sh -c 'MYSQL_PWD=$MARIADB_ROOT_PASSWORD mariadb -uroot -Nse "SELECT VERSION()"'
}
start_fixtures

echo "==> [5/7] Phases 2–6 live integration and Phase 3 benchmark regressions"
DB_INTEGRATION=1 go test -race -count=1 -v ./tests/integration/...
if [[ "${DB_MANAGER_EXTENDED_BENCHMARKS:-}" == phase7 ]]; then
  "$ROOT_DIR/scripts/phase7-workloads.sh" "$scratch" "$python_bin" "$(compose ps -q mysql-dev)"
else
  DB_ROOT_PASSWORD=dev-only-transfer-fixture-pass "$scratch/benchseed" \
    --port "$TEST_MYSQL_PORT" --user dbm_transfer_fixture --tiers 100k,1m
  "$scratch/benchrun" --port "$TEST_MYSQL_PORT" --iterations 30 \
    --out-json "${PHASE6_BENCH_JSON:-$scratch/bench.json}"
fi

echo "==> [6/7] Loopback HTTP and Chromium Phases 2–6"
for phase in 6 5 4 3 2; do
  start_server "phase$phase"
  if [[ "$phase" == 6 ]]; then
    curl -fsS -D "$scratch/headers" "$base_url/api/v1/health" >/dev/null
    grep -qi "Content-Security-Policy: .*script-src 'self'" "$scratch/headers"
    grep -qi "X-Content-Type-Options: nosniff" "$scratch/headers"
    grep -qi "X-Frame-Options: DENY" "$scratch/headers"
    grep -qi "Permissions-Policy: camera=(), microphone=(), geolocation=()" "$scratch/headers"
    grep -qi "Cache-Control: no-store" "$scratch/headers"
    test "$(curl -s -o /dev/null -w '%{http_code}' -X TRACE "$base_url/api/v1/health")" = 405
    test "$(curl -s -o /dev/null -w '%{http_code}' "$base_url/api/v1/missing")" = 404
  fi
  args=(--base-url "$base_url" --bootstrap-secret "$bootstrap_secret" --mysql-port "$TEST_MYSQL_PORT" --mariadb-port "$TEST_MARIADB_PORT")
  if [[ "$phase" == 6 && -n "${PHASE6_SCREENSHOT_DIR:-}" ]]; then
    args+=(--screenshot-dir "$PHASE6_SCREENSHOT_DIR")
  fi
  "$python_bin" "tests/e2e/phase${phase}_verify.py" "${args[@]}"
  stop_server
done

echo "==> [7/7] Container build and Phase 1 runtime regression"
docker build -t "$image" .
image_built=true
test "$(docker run --rm --entrypoint id "$image" -u)" = 10001
if docker run --rm --entrypoint sh "$image" -c 'command -v node' >/dev/null 2>&1; then
  echo "Node runtime found in final image"
  exit 1
fi
# The named volume also exercises restart with the same private SQLite and spool state.
docker volume create "$volume" >/dev/null
for run in first restart; do
  docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges:true \
    --network none --tmpfs /tmp:size=64m -v "$volume:/data" \
    -e APP_LISTEN_ADDR=127.0.0.1:8080 -e APP_DATA_DIR=/data --entrypoint sh "$image" -e -c '
      if [ "$1" = restart ]; then
        test -s /data/app.db
        test -d /data/spool
      fi
      /usr/local/bin/db-manager >/tmp/server.log 2>&1 &
      pid=$!
      trap "kill \"$pid\" 2>/dev/null || true" EXIT
      for attempt in $(seq 1 40); do
        if wget -qO- http://127.0.0.1:8080/api/v1/ready | grep -q storage; then
          kill -TERM "$pid"
          wait "$pid"
          exit 0
        fi
        sleep 0.15
      done
      cat /tmp/server.log
      exit 1
    ' sh "$run"
done
if [[ "${DB_MANAGER_EXTENDED_BENCHMARKS:-}" == phase7 ]]; then
  "$ROOT_DIR/scripts/phase7-container-sample.sh" "$image"
fi
if [[ "${DB_PHASE8_HOTEL:-}" == 1 ]]; then
  echo "==> Prior image to candidate upgrade on a private disposable volume"
  prior_revision="${PHASE8_PREVIOUS_REVISION:-112dbfab7f47279839c87adcacbc9818fcd67089}"
  git archive "$prior_revision" | docker build -t "$previous_image" -
  docker volume create "$upgrade_volume" >/dev/null
  for phase in 7 8; do
    upgrade_image="$image"
    if [[ "$phase" == 7 ]]; then upgrade_image="$previous_image"; fi
    docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges:true \
      --tmpfs /tmp:size=32m -v "$upgrade_volume:/data" \
      -e APP_LISTEN_ADDR=127.0.0.1:8080 --entrypoint sh "$upgrade_image" -eu -c '
        if [ "$1" = 8 ]; then
          test -s /data/app.db
          test -d /data/spool
        fi
        /usr/local/bin/db-manager >/tmp/server.log 2>&1 &
        pid=$!
        trap "kill \"$pid\" 2>/dev/null || true" EXIT
        for attempt in $(seq 1 60); do
          if wget -qO- http://127.0.0.1:8080/api/v1/health | grep -F "\"phase\":$1" &&
             wget -qO- http://127.0.0.1:8080/api/v1/ready | grep -q storage; then
            kill -TERM "$pid"
            wait "$pid"
            exit 0
          fi
          sleep .2
        done
        cat /tmp/server.log
        exit 1
      ' sh "$phase"
  done

  echo "==> Compatibility regression on disposable MySQL 8.0 and MariaDB 10.11"
  compose down -v --remove-orphans
  export DEV_MYSQL_IMAGE=mysql:8.0 DEV_MARIADB_IMAGE=mariadb:10.11
  start_fixtures
  DB_INTEGRATION=1 go test -race -count=1 -v ./tests/integration/...
fi
echo "Phase 6 validation gate PASSED."
