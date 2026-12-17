#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"
export PHASE8_ARTIFACT_DIR="${PHASE8_ARTIFACT_DIR:-$ROOT_DIR/.afk/phase8-artifacts}"
export PHASE7_ARTIFACT_DIR="${PHASE7_ARTIFACT_DIR:-$PHASE8_ARTIFACT_DIR/performance}"
export DB_PHASE8_HOTEL=1
export PYTHONDONTWRITEBYTECODE=1
mkdir -p "$PHASE8_ARTIFACT_DIR"

echo "==> Release configuration, dependency and SQL parser checks"
bash -n scripts/phase8-package.sh
docker compose -f deployment/compose.production.yaml --env-file deployment/app.env.example config --no-env-resolution --no-interpolate -q
npm --prefix web audit --audit-level=high --json >"$PHASE8_ARTIFACT_DIR/npm-audit.json"
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 -show verbose ./cmd/server | tee "$PHASE8_ARTIFACT_DIR/govulncheck.txt"
go test ./internal/query -run '^$' -fuzz '^FuzzClassifyReadOnlySQL$' -fuzztime=8s -parallel=4

echo "==> Application, browser and benchmark regressions"
./scripts/phase7-gate.sh

echo "==> Application state backup and restore"
python3 tests/release/state_backup.py

echo "==> Multi-architecture local release package"
./scripts/phase8-package.sh
echo "Phase 8 automated validation gate passed."
