# Performance Engineering & Budgets Reference

This repository implements the bounded-resource principles specified in Section 5 and Section 10 of `database-manager-implementation-plan.md`.

## Phase 1 Baseline Foundations

- **Request Body Limit:** `APP_MAX_BODY_BYTES` defaults to `1048576` (1 MiB, configurable up to 10 MiB).
- **HTTP Timeouts:** `ReadHeaderTimeout=10s`, `ReadTimeout=30s`, `WriteTimeout=60s`, `IdleTimeout=120s`, `ShutdownTimeout=15s`.
- **Internal SQLite Pool:** `SetMaxOpenConns(1)` with `WAL` mode and `5000ms` busy timeout for predictable memory and zero lock contention.
- **Static SPA Footprint:** Self-hosted fonts and code-split React bundle compressed/embedded via `go:embed`; immutable `Cache-Control` headers for hashed `/assets/*` bundles.
- **Target Budgets (verified in Phase 1 & Phase 7 gates):**
  - Idle container RSS target: `< 50 MiB`
  - Uncompressed runtime Docker image size target: `< 100 MiB`
  - Cold startup to local readiness target: `< 2s`
