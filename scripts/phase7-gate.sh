#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"
export PHASE7_ARTIFACT_DIR="${PHASE7_ARTIFACT_DIR:-$ROOT_DIR/.afk/phase7-artifacts}"
export DB_MANAGER_EXTENDED_BENCHMARKS=phase7
export PHASE6_SCREENSHOT_DIR="${PHASE6_SCREENSHOT_DIR:-$PHASE7_ARTIFACT_DIR/screenshots}"
mkdir -p "$PHASE7_ARTIFACT_DIR"
./scripts/phase6-gate.sh
echo "Phase 7 validation gate passed."
