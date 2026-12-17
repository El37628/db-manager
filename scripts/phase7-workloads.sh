#!/usr/bin/env bash
set -euo pipefail

scratch="$1"
python_bin="$2"
mysql_container="$3"
artifacts="${PHASE7_ARTIFACT_DIR:?Specify an evidence directory outside versioned files}"
tiers="${PHASE7_TIERS:-100k,1m,10m}"
iterations="${PHASE7_ITERATIONS:-30}"

mkdir -p "$artifacts"
{
  lscpu
  uname -a
  free -m
  docker version
  go version
  node --version
} >"$artifacts/host.txt"

DB_ROOT_PASSWORD=dev-only-transfer-fixture-pass "$scratch/benchseed" --port "$TEST_MYSQL_PORT"   --user dbm_transfer_fixture --tiers "$tiers" --transfer-fixtures
"$scratch/benchrun" --port "$TEST_MYSQL_PORT" --tiers "$tiers" --iterations "$iterations"   --out-json "$artifacts/engine.json" --out-md "$artifacts/engine.md"

status=0
"$python_bin" benchmarks/db-manager/workload.py --server-bin "$scratch/db-manager"   --mysql-port "$TEST_MYSQL_PORT" --tiers "$tiers" --iterations "$iterations"   --soak-seconds "${PHASE7_SOAK_SECONDS:-60}" --artifacts "$artifacts" || status=1
"$python_bin" benchmarks/comparators/run.py --app-binary "$scratch/db-manager"   --mysql-container "$mysql_container" --iterations "$iterations"   --output "$artifacts/comparators.json" || status=1
printf '%s\n' "$status" > "$artifacts/workload-result"
