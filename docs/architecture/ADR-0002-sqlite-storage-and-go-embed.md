# ADR-0002: Internal SQLite Storage & `go:embed` SPA Delivery

- **Status:** Accepted (Phase 1)
- **Date:** 2026-12-16
- **Context:** Application metadata (users, sessions, encrypted connection profiles, job records, audit metadata, UI/system settings) must persist across container restarts inside a single mounted volume without an external database server, and the frontend SPA must ship inside the Go binary.

## Decision

1. **Internal SQLite (`modernc.org/sqlite`):**
   - Use pure-Go `modernc.org/sqlite` (`CGO_ENABLED=0` compatible) stored at `<APP_DATA_DIR>/app.db` (`0600`) inside a private directory created with `0700` permissions.
   - Configure `PRAGMA foreign_keys = ON`, `PRAGMA journal_mode = WAL`, `PRAGMA busy_timeout = 5000`, `PRAGMA synchronous = NORMAL`, and `SetMaxOpenConns(1)` to avoid `SQLITE_BUSY` write contention in single-process deployments.
   - Run versioned transactional SQL migrations (`migrations/*.sql`) embedded directly via `go:embed`.
   - Enforce traversal-safe path resolution (`ResolveUnderDir`) using canonical paths and trailing-separator prefix validation before accessing state or spool paths.
2. **Embedded SPA (`web/embed.go`):**
   - Embed `web/dist` via `//go:embed all:dist` and serve it from Gin's `NoRoute` adapter.
   - Explicitly reject `/api` and `/api/*` unmatched routes with structured JSON `404 not_found` — never fall back to `index.html` on API paths.
   - Return `404` for missing asset extensions (e.g., `.js`, `.css`) while falling back to `index.html` for extensionless client SPA routes (`/connections`, `/sql`, `/jobs`, `/settings`).

## Consequences

- Cross-compilation (`CGO_ENABLED=0`) for `linux/amd64` and `linux/arm64` remains straightforward and produces minimal Alpine runtime images.
- A clean git checkout compiles `go build` without failing `go:embed` thanks to `web/dist/.gitkeep`, while production builds compile `web/dist` first.
- All database access uses parameterized `?` queries and never stores target production rows inside SQLite.
