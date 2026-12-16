# Production-first Database Manager — Implementation Plan

**Status:** Proposed implementation specification  
**Working name:** DB Manager (replace before public release)  
**Initial scope:** Self-hosted, web-based MySQL and MariaDB administration  
**Primary delivery:** One production Docker image, one persistent application-data volume

## 1. Product objective

Build a modern, lightweight replacement for phpMyAdmin that remains responsive when inspecting large production databases. The differentiator is predictable resource usage and safe, efficient data access, not merely a modern theme or a different backend language.

The product should support everyday database administration: multiple connections, schema discovery, table browsing, filtering, sorting, SQL execution, row editing, structure management and import/export. A slow database operation must not freeze the rest of the application.

### 1.1 Non-negotiable requirements

- Go + Gin backend; React + TypeScript + Vite frontend; Tailwind CSS v4 + shadcn/ui.
- MySQL and MariaDB first; no ORM for managed databases.
- Single Docker image; no mandatory Redis, external application database, Node.js runtime or reverse proxy.
- Server-side pagination, bounded result sizes, row/column virtualization, cancellation and concurrency limits.
- No automatic full-table counts or unrestricted result downloads during routine browsing.
- Native Go database engine independent of Gin, so a future framework or CLI can reuse it.
- Production-safe defaults: authentication, TLS verification, least privilege, explicit write authorization and auditability.
- No production write access or public deployment until final release gates pass.
- No promise of constant latency for arbitrary SQL, unindexed sorts, huge individual cells or overloaded databases.

### 1.2 Scope boundaries

V1 is a practical MySQL/MariaDB manager, not a complete phpMyAdmin clone. PostgreSQL, SQLite as a managed database, Redis, MongoDB, SSH tunneling, visual query builder, replication administration, full server user/grant management, plugins, AI SQL generation and high-availability application clustering are deferred. SQLite is used internally only. MySQL 8.0/8.4 and MariaDB 10.11/11.4 are the proposed first compatibility matrix; document tested patch releases and upstream support status at release. Other versions are best-effort until explicitly verified.

## 2. Mandatory implementation workflow (for Codex / Antigravity)

**The user requires that testing and fixing take place only at the end of each phase. This rule overrides any default iterative test-and-fix workflow.**

For every phase, execute exactly this sequence:

1. Read the phase specification, existing architecture and completed phase reports.
2. Implement all features in that phase in the listed order. Write test cases and fixtures as part of implementation if useful, but do not execute tests yet.
3. Once implementation of the entire phase is complete, enter the **end-of-phase validation window**.
4. Run the relevant build, formatting, typecheck, lint, unit, integration, end-to-end, security or performance checks specified for the phase. Run regression checks for already completed phases where relevant.
5. Fix all failures and defects discovered during this validation window. Re-run affected checks and then the phase gate until all required checks pass. Keep fixes within the phase and avoid unrelated refactors.
6. Update `docs/PHASE_STATUS.md` with implemented scope, commands, measured results, defects fixed, unresolved issues and completion state. Only then mark the phase complete and proceed.

### 2.1 Agent restrictions

- Do not run tests, smoke checks, builds for validation, lint, typecheck, benchmarks, browser verification or automated security scans between individual implementation tasks. Do not use a test-driven implementation loop.
- Do not interrupt implementation to perform discretionary debugging or fix existing unrelated defects. Record suspected defects in the phase log and resolve them during the end-of-phase window.
- Normal source editing, reading documentation, static reasoning and writing correct code are part of implementation, not separate test/fix cycles. Dependency installation, file generation and required setup are allowed; avoid validation commands disguised as setup. If a necessary setup action fails and genuinely blocks all further work, record the blocker and stop rather than silently breaking the phase rule.
- Do not declare checks passed if they were not executed. If required infrastructure or permissions are unavailable, record the gate as blocked; do not advance or invent results.
- Do not defer known critical issues to a later phase to mark a phase complete. Document deliberately deferred features separately from defects.
- Use disposable synthetic databases only for integration tests, migrations, destructive operations and load tests. Never run validation on live hotel data.
- Each phase must be independently buildable and reviewable after its gate. Unfinished features remain disabled or inaccessible, not exposed as partially secured endpoints.
- Commit/checkpoint after each passing gate if the repository workflow permits it. Avoid automatically pushing or publishing unless authorized.

Suggested ownership: Codex for architecture, database engine, API, data-grid behavior, security, performance and packaging; Antigravity for UI design and frontend implementation. This is optional; one agent can implement everything. Both must follow the same gate rule. Establish an `AGENTS.md` containing this section before implementation.

## 3. Technology stack

| Layer | Selection | Notes |
|---|---|---|
| Backend | Go + Gin | Pin supported Go and dependency versions at project initialization; keep framework at HTTP boundary |
| Database access | `database/sql` + `github.com/go-sql-driver/mysql` | Dedicated pools per connection/security identity; direct SQL and introspection |
| Internal storage | `modernc.org/sqlite` | Pure-Go SQLite; application users, connections, sessions, audit metadata, jobs; no production data mirroring |
| Internal migrations | Versioned SQL + small migration runner (or goose) | Transactional where supported; no ORM |
| Frontend | React + TypeScript + Vite | SPA built into static assets and embedded with `go:embed` |
| UI | Tailwind CSS v4 + shadcn/ui + Lucide | Accessible dark/light UI; no heavy duplicate UI libraries |
| Data grid | TanStack Table + TanStack Virtual | Manual server sorting/filtering/pagination; row and column virtualization |
| Data fetching | TanStack Query | Bounded page caches, cancellation, explicit invalidation |
| UI state | Zustand | Tabs, layout, local UI state; do not duplicate server data |
| Routing | React Router | Deep-linkable non-secret connection/table IDs |
| SQL editor | Monaco Editor | Lazy-load editor and workers; MySQL dialect completion; no external CDN |
| API contract | REST + OpenAPI | Typed frontend client; versioned JSON/error schemas |
| Streaming | HTTP NDJSON; SSE for job status | Native fetch streaming, explicit backpressure; no WebSocket in V1 |
| Security | Go crypto + Argon2id, server-side sessions | AES-GCM for saved DB secrets with external master key; cryptographic random tokens |
| Logging | `log/slog` | Structured redacted logs, correlation IDs |
| Tests | Go testing, Testcontainers for Go, Vitest, Playwright | Run only at phase gates |
| Packaging | Multi-stage Docker build, Go embed | Build frontend with Node only in builder; minimal non-root runtime with CA certificates |
| CI | GitHub Actions, GHCR / Docker Hub | Phase-gate validation and signed/reproducible release workflow where practical |

No Laravel Go, Next.js, ORM for target DBs, microservices or mandatory cache/message broker in V1. Gin is selected for maturity and simplicity, not a claim that it is faster than Laravel Go. All SQL execution logic must be plain Go and accept `context.Context`.

## 4. Architecture

```mermaid
flowchart TD
    B[Browser: React SPA] --> H[Gin HTTP adapters]
    H --> A[Authentication and authorization]
    H --> S[Application services]
    A --> I[(Internal SQLite)]
    S --> I
    S --> E[Framework-independent query engine]
    E --> P[Connection pool registry]
    E --> J[Bounded execution and job scheduler]
    P --> M[(MySQL)]
    P --> D[(MariaDB)]
    J --> P
    J --> F[Optional temporary export spool]
```

Browser accesses same-origin HTTP API. The Go process serves static assets and APIs. Application state lives in a mounted private directory; production rows remain in their original database except explicitly requested bounded results or exports. Keep HTTP, application orchestration, database dialect, storage and policy as separate packages. Do not make a universal abstraction that hides vendor-specific semantics; expose capability flags for features that differ.

### 4.1 Repository layout

```text
.
├── AGENTS.md
├── README.md
├── LICENSE
├── cmd/server/main.go
├── internal/
│   ├── app/              # lifecycle, service wiring, shutdown
│   ├── config/
│   ├── httpapi/          # Gin routes, DTOs, middleware
│   ├── auth/             # users, sessions, CSRF, role checks
│   ├── connections/      # encrypted profiles, pool registry
│   ├── database/         # interfaces, value model, capabilities
│   │   └── mysql/        # shared MySQL/MariaDB adapter and dialect differences
│   ├── schema/
│   ├── browse/           # filter compiler, cursors, page planning
│   ├── query/            # execution, streaming, cancellation
│   ├── mutation/         # row writes and schema operations
│   ├── policy/           # quotas, write authorization, risk warnings
│   ├── jobs/             # export/import execution and state
│   ├── audit/
│   ├── storage/          # internal SQLite repositories and migrations
│   └── observability/
├── web/
│   ├── embed.go          # go:embed dist; assets built before Go build
│   ├── src/
│   │   ├── app/
│   │   ├── components/ui/
│   │   ├── features/{auth,connections,explorer,grid,editor,jobs,settings}/
│   │   ├── lib/{api,types,formatters}/
│   │   └── stores/
│   └── dist/             # generated, not manually edited
├── api/openapi.yaml
├── migrations/
├── tests/{integration,e2e,fixtures}/
├── benchmarks/
├── docs/{architecture,security,performance,PHASE_STATUS.md}
├── Dockerfile
├── compose.yaml
├── .dockerignore
└── .github/workflows/
```

### 4.2 Core contracts

Define small interfaces for dialect capabilities, schema introspection, row browsing, query execution, mutations and cancellation. Pass connection identity and authenticated actor explicitly. Use typed errors (`permission_denied`, `query_timeout`, `result_limit`, `stale_row`, `unsupported_feature`, `connection_unavailable`) without leaking secrets. Do not retain Gin context beyond request lifetime; background jobs have their own bounded contexts.

Represent SQL NULL distinctly from empty text; preserve integers/DECIMAL as lossless strings when needed, distinguish binary from text, preserve database type metadata, and avoid silently converting time zones. Treat JSON as potentially large data, not automatically expanded nested UI. Test zero dates, unsigned BIGINT, BIT, ENUM/SET, binary values, duplicate SQL result column names and invalid UTF-8. Use ordered cell arrays keyed by column ordinal for arbitrary result sets.

## 5. Performance design

### 5.1 Table browsing and pagination

- Default page size 100, configurable up to 1,000 rows, also bounded by bytes. Query `LIMIT n+1` to determine whether another page exists without counting rows.
- Choose keyset pagination only where the sort order is deterministic and supported by a suitable index. Prefer primary key or non-null unique key; append a unique tiebreaker for non-unique sorts if supported. Respect direction, collation, composite key order and NULL semantics; generate lexicographic predicates where appropriate. For unsupported nullable/composite cases, fall back explicitly rather than return incorrect pages.
- Encode cursor values losslessly in opaque authenticated tokens bound to connection, table, projection, filter, sort, direction and authorization context. Expire them and reject mismatches. Support previous/next traversal, not imaginary constant-time random page jumps.
- Offset fallback is available for small/shallow pages; bound depth by policy and warn for costly ordering. Tables without unique row identity are browse-only by default. Do not promise stable results when concurrent writes modify ordering.
- Never auto-run exact `COUNT(*)` when opening a table. Offer estimated rows (clearly labeled, where supported), unknown count or explicit cancellable exact count. Avoid a mandatory page count in UI.
- Parameterize filter values, validate identifiers against schema and quote with dialect rules. Use server-side filtering and sorting. Large text/binary fields are previewed or omitted by default with explicit lazy retrieval. For generated browse queries, use safe SQL-side bounded projections for large columns rather than fetch full cells and truncate only in Go.
- Limit offset, query duration, bytes, columns, cell preview length and concurrent work. Manual SQL may return a huge individual cell before application limits apply; use driver/server packet limits where applicable, and document that application bounds do not guarantee a hard per-cell allocation ceiling.

### 5.2 Query execution and cancellation

- Use `QueryContext`/`ExecContext`; always close rows and check `rows.Err()`. Bound pools, queue length, timeouts and per-user/per-server active work. Acquire global and connection-level budget before starting.
- Stream NDJSON as metadata, row batches and terminal events; use a bounded buffer, flush controlled batches and stop on slow/disconnected clients. No full-result `[]map[string]any` accumulation. Small query and browse responses use bounded JSON.
- Apply server-side timeout features where supported; MySQL `MAX_EXECUTION_TIME` is limited to eligible SELECT statements, not a general DML/DDL deadline. MariaDB capability checks differ.
- Distinguish cancel requested, local stream stopped, server cancellation confirmed and unknown outcome. Context cancellation may close the driver connection; it does not prove that every remote operation has stopped or rolled back. Never automatically retry mutations after ambiguous outcomes.
- Optional server-side `KILL QUERY` must be explicitly scoped to a tracked owned execution, pinned connection and authorized DB identity; handle races and server capabilities. If safe ownership cannot be established, omit this feature and report cancellation as best-effort.
- Raw SQL is single-statement by default (disable driver multiStatements); use a maintained dialect-aware parser or conservative capability policy, not regex alone. Unsupported statements must not bypass authorization. Read-only enforcement is based on actual database grants, not SQL parsing.

### 5.3 Browser performance

- TanStack Table manual modes; TanStack Virtual for rows and columns. Use stable cell keys and memoized renderers. Server filters operate on all matching data, never only the loaded rows.
- Keep at most 5 pages / roughly 500 rows at default settings per active tab; enforce an additional byte budget and global tab cache budget. Evict old results and cancel stale requests. `gcTime` is not a hard cache bound; explicitly cap page count and bytes.
- SQL editor and optional JSON detail views load on demand. Do not retain closed-tab large result sets in Zustand, logs or browser persistence.
- Render placeholder previews for huge fields; support explicit capped value viewing. Display progress and limits; keep navigation available during slow queries.

### 5.4 Export/import

Stream CSV, JSON Lines and a documented limited SQL export; never buffer whole files. Keep downloads separate from interactive browsing. Bound export queue, runtime and spool disk usage; use opaque IDs, private files, ownership checks and expiry. Use a dedicated limited export pool so jobs do not starve interactive browsing. Provide spreadsheet-safe CSV mode with formula-injection mitigation, and distinguish it from raw lossless CSV. Document snapshot consistency tradeoffs; long snapshots can increase production undo retention. SQL dump is not automatically a complete backup/restore solution.

Imports stream CSV with mapped columns and prepared statements in bounded batches. Explicitly document partial commits; offer transactional mode within configured limits. SQL script import is restricted to a separately authorized, bounded and supported dialect subset, or deferred until parser correctness is demonstrated. Do not naïvely split SQL on semicolons or claim full mysqldump compatibility.

## 6. Production safety and security

- First-run setup requires a one-time secret or equivalent secure bootstrap; no default credentials, public self-registration or anonymous access. Use Argon2id password hashing, rate limits, secure server-side sessions, session rotation and expiry. Cookies HttpOnly, Secure under HTTPS, appropriate SameSite; validate CSRF for writes and other privileged requests.
- Same-origin frontend, restrictive CORS, CSP tailored for Monaco workers, no third-party scripts/CDNs. Render all database values as untrusted text; never execute HTML from cells. Validate request body sizes, identifiers, filenames and all untrusted inputs.
- Roles: administrator (manage users/connections), operator (explicitly assigned DB access), viewer (read-only assigned DB access). Check access on every endpoint, job, cursor and download. Separate target DB identities and pools for read-only versus write-enabled profiles; use actual DB grants as boundary. Do not reuse privileged pools for viewers.
- Saved credentials are optional; encrypt with AES-GCM and unique nonces; supply a master key via a mounted secret, not the database file or image. Document key backup, rotation and credential re-entry on loss. Never return saved passwords/DSNs to clients or log secrets. No permissive TLS or insecure auth fallback by default.
- Connection registration is admin-only. Enforce configurable outbound host/port/network allowlists, including validated resolved addresses (IPv4/IPv6) and protection against DNS rebinding. Private DB networks are allowed only by explicit policy; block cloud metadata, loopback and unrelated services unless deliberately authorized. Restrict egress at container/network level where possible.
- Write mode is opt-in per profile and user. Confirmation of destructive operations must bind to exact target, operation and actor; show SQL preview and potential scope. Warn about missing WHERE and risky DDL; do not imply warnings are a security boundary or that EXPLAIN estimates exact affected rows. Never use EXPLAIN ANALYZE as a safe preview of arbitrary statements (it executes supported queries).
- Row edit/delete requires a reliable unique identity; use optimistic concurrency comparison with original relevant values where reliable, and return conflict instead of overwriting silently. No arbitrary edits to keyless rows. DDL may auto-commit; communicate non-reversibility. Transactions use pinned connections and idle/absolute limits.
- Audit records include actor, connection ID, database, operation category, timestamps, result status, duration and request ID; SQL text and cell contents are not recorded by default. Provide bounded retention, access controls and redaction. Local audit is not tamper-proof against server administrators; external shipping is optional.
- Security model and threat model must cover stolen sessions, unauthorized connection access, injection, SSRF, malicious SQL output, CSV injection, credential theft, resource exhaustion, audit gaps, stale writes and cancellation races. Keep production access disabled until release security gate passes.

## 7. API outline

All endpoints are under `/api/v1`, authenticated except bootstrap/login and minimal liveness. Use stable opaque IDs and request IDs; no credentials in URLs. Document request/response formats in OpenAPI.

| Area | Endpoints (representative) |
|---|---|
| Auth | `POST /setup`, `POST /auth/login`, `POST /auth/logout`, `GET /auth/me` |
| Connections | `GET/POST /connections`, `PATCH/DELETE /connections/:id`, `POST /connections/:id/check` |
| Explorer | `GET /connections/:id/schemas`, `GET /connections/:id/tables`, `GET /connections/:id/table-metadata` |
| Browse | `POST /connections/:id/browse`, `POST /connections/:id/cell`, `POST /connections/:id/count` |
| Query | `POST /connections/:id/queries`, `GET /queries/:id/stream`, `POST /queries/:id/cancel`, `GET /queries/:id` |
| Write | `POST /connections/:id/rows/{insert,update,delete}`, `POST /connections/:id/schema/preview`, `POST /connections/:id/schema/apply` |
| Jobs | `POST /exports`, `POST /imports`, `GET /jobs/:id`, `GET /jobs/:id/events`, `POST /jobs/:id/cancel`, `GET /jobs/:id/download` |
| Admin | `GET/POST /users`, `PATCH /users/:id`, `GET /audit`, `GET/PATCH /settings` |

A query creation endpoint reserves bounded execution capacity; execution starts on an authorized, single-consumer stream attachment or explicit job mode. Expire unattached requests. A disconnected interactive stream cancels its context; background jobs have separate lifetime. NDJSON terminal events identify `completed`, `truncated`, `failed`, `cancelled` or `unknown`; a transport failure is never presented as successful completion. SSE progress uses normal same-origin session auth. Health endpoints expose no sensitive details.

## 8. UI/UX specification

Desktop-first workspace inspired by modern IDE/database clients, with responsive narrow-screen fallback. Use an original visual design; do not copy proprietary assets. Define `docs/DESIGN.md` before building screens, then use it consistently.

- Left collapsible connection/schema/table explorer with lazy expansion, searchable loaded objects and explicit refresh.
- Main multi-tab workspace: table data, structure, SQL editor, query results, jobs; unsaved drafts remain distinguishable from executed SQL.
- Grid: sticky headers, resizable columns, pinned identity column, virtualized rows/columns, keyboard navigation, copy cell/row, SQL NULL indicators, type badges, filters, multi-sort where supported, page navigation and visible loading/error/limited states.
- Detail drawer for JSON/text/binary preview, row edit and metadata. Destructive dialogs clearly state target DB/table and write mode. Show persistent read-only/read-write environment indicator and optional production label.
- SQL editor: Monaco with dialect highlighting, schema-aware completion from bounded lazy metadata, selected-statement execution, cancel button, duration and result-limit indicator. History local to the user, disabled or redacted by default for sensitive queries.
- Settings: connection profiles, permissions, query limits, appearance, audit and job retention. Keyboard accessible, clear focus states, sensible density, dark/light theme, no unnecessary animations.
- Do not show a false exact total for large tables or display truncated fields as complete values.

## 9. Implementation phases

Each phase below follows the mandatory workflow in Section 2. The **Implementation** subsection is completed in full before running anything in the **End-of-phase gate** subsection. Testing and fixing are confined to that gate. Test cases may be authored during implementation but are executed only at the end. Every gate includes relevant previous-phase regression checks, defect fixes, reruns and a phase status report. Do not start the next phase until the current gate passes.

### Phase 1 — Project foundation and application shell

**Implementation**

1. Initialize Go module, Gin service, React/Vite TypeScript SPA, Tailwind v4, shadcn/ui, router, Zustand and TanStack Query. Pin dependency versions and lockfiles.
2. Create repository structure, `AGENTS.md`, design specification, architectural decision records, OpenAPI skeleton and phase log.
3. Implement typed config, structured logging, request IDs, graceful shutdown, request body limits, common API errors and static SPA serving with `go:embed`. API paths must not fall back to index.html.
4. Implement internal SQLite storage, versioned migrations, private state directory and persistence interfaces. Define core application models for profiles, users, sessions, jobs and audit events.
5. Build responsive workspace shell, themes, navigation, empty/loading/error states and reusable UI primitives. No functional unauthenticated DB endpoints.
6. Create development Compose fixtures for disposable MySQL/MariaDB and initial multi-stage Dockerfile. Add phase-gate scripts and manual CI workflow; do not run validation automatically during the implementation portion.

**End-of-phase gate — testing and fixing only now**

- Build frontend then embedded Go executable; run Go/TS checks and baseline unit tests; verify SPA routes, error API, shutdown and migrations.
- Build and run image in disposable environment; verify persisted SQLite data after restart and static assets without Node runtime.
- Verify UI shell at desktop and narrow sizes, keyboard navigation and dark/light themes.
- Fix all gate failures, rerun checks, record results and checkpoint.

### Phase 2 — Authentication, connection management and database explorer

**Implementation**

1. Implement secure bootstrap, password hashing, session issuance/revocation/rotation, cookie policy, CSRF, login throttling and authorization middleware. Initial administrator and read-only use; no raw SQL or write routes yet.
2. Implement encrypted optional credentials, master-key configuration, connection/profile APIs and connection ownership, outbound host/network policy and verified database TLS. Establish safe default permissions and error redaction.
3. Build framework-independent database adapter, native SQL connection registry, bounded pools, global/per-profile limits, idle eviction, clean shutdown and capability detection for MySQL/MariaDB.
4. Implement lazy discovery of databases, tables, views, columns, primary/unique keys, indexes, foreign keys, approximate sizes/counts and schema cache invalidation. Use privileges-aware metadata queries; do not scan actual table contents for discovery.
5. Build login/setup UI, connection forms, connection diagnostics, profile switching and searchable lazy schema tree. Add structure read-only view and refresh actions.
6. Add baseline audit events and document how to create least-privileged DB accounts.

**End-of-phase gate — testing and fixing only now**

- Validate authentication lifecycle, CSRF, authorization isolation, credential encryption/restart, redaction, outbound network restrictions and safe TLS failure.
- Verify connections with both dialects, invalid credentials, expired connections, permission-limited accounts, idle eviction, connection pool caps and server loss.
- Verify schema discovery for composite keys, unusual identifiers, views, large schemas and restricted accounts. Ensure no table count is triggered automatically.
- Run UI E2E login, connection creation and explorer workflows; fix and rerun all relevant checks before checkpoint.

### Phase 3 — High-performance table browser (core differentiator)

**Implementation**

1. Implement lossless dynamic column/cell model and validated, parameterized filter builder with a defined operator set. Enforce supported types and quote identifiers correctly.
2. Implement indexed keyset pagination, direction handling, authenticated cursors, deterministic ordering and bounded offset fallback. Expose explicit pagination strategy and capability metadata.
3. Implement bounded result projection, large-cell previews and authorized lazy cell reads. Add optional estimated/exact count endpoints with separate timeout and budgets; never count by default.
4. Implement data-grid virtualization in both axes, server-side sort/filter, bounded page caching, cancellation, page-size control, resizable columns, column visibility, selection and copy behavior. Preserve accurate status for estimated counts and truncated data.
5. Implement tab reuse, stale-request cancellation, request deduplication, metadata refresh, unsupported-key warnings and distinct errors for empty tables versus unavailable connections.
6. Add synthetic generators for 100k, 1M, 10M and optional 100M row datasets plus wide/large-cell/keyless tables. Prepare benchmark harness and metrics capture; do not execute it during implementation.

**End-of-phase gate — testing and fixing only now**

- Validate next/previous page correctness, composite and descending keys, duplicate sort values, nullable fallback, filters and cursor tampering/reuse. Verify bounded deep-offset behavior and disclose concurrent-write effects.
- Test data types including NULL, unsigned BIGINT, DECIMAL, zero dates, binary, JSON, non-ASCII identifiers and wide columns. Verify no accidental full-cell fetch in generated browse projections.
- Run frontend virtualization, cache eviction, rapid filter/tab-switch tests, slow-network cases and request cancellation.
- Benchmark identical indexed first-page and deep-keyset operations across dataset tiers, plus unindexed fallback and wide-cell stress cases. Confirm no automatic exact count. Capture p50/p95, memory, payload sizes and query plans.
- Fix correctness/performance defects, rerun tests and compare against acceptance targets in Section 10. If 100M environment is unavailable, explicitly mark that scale unverified; no marketing claim at that scale.

### Phase 4 — SQL workspace and bounded query execution

**Implementation**

1. Integrate lazy-loaded Monaco Editor, multi-tab SQL editor, selection execution, bounded schema completion and user-scoped draft/history settings.
2. Build query request registry, admission control, pinned execution context where required, row streaming encoder and explicit terminal events. Apply duration, row, byte, column, queue and concurrency budgets. Raw SQL initially uses a genuinely least-privileged read-only database identity.
3. Implement bounded NDJSON stream client, batched grid updates, backpressure/disconnect handling, result truncation, query status, cancellation and clear errors.
4. Add optional plain EXPLAIN for supported statement types, estimated plan summaries and advisory warnings. Avoid automatically running explain or expensive metadata queries on every keystroke.
5. Implement dialect-aware single-statement classification, safe restrictions for unsupported SQL and optional explicit control of server cancellation if ownership can be established. Record ambiguous execution outcomes honestly.
6. Add query timing/status audit records without storing sensitive SQL or row contents by default.

**End-of-phase gate — testing and fixing only now**

- Exercise simple queries, joins, CTEs, duplicate output columns, empty results, invalid SQL, limits, malformed stream handling and remote failures. Verify actual DB permissions reject writes even when parser classification fails.
- Test long query timeout, cancellation before and during streaming, disconnected clients, slow readers, concurrent queries, queue saturation and cleanup. Inspect remote operation status separately from local cancellation.
- Verify stream caps and absence of whole-result buffering using synthetic large results; verify editor and navigation remain usable. Test stored routine/unsupported statement restrictions.
- Fix and rerun unit, integration, security and E2E checks before checkpoint.

### Phase 5 — Safe record editing and schema management

**Implementation**

1. Implement role/connection assignments, separate write-enabled database identity and explicit write-mode controls. Keep existing viewer paths read-only. Authorize every new endpoint before exposure.
2. Implement row insert, update and delete with reliable unique identity, original-value concurrency checks, prepared values, NULL/default distinctions and affected-row validation. Keyless or ambiguous rows remain read-only.
3. Build edit forms and inline edit state, SQL previews, conflict handling, refresh and exact-target confirmations. Avoid automatic mutation retries.
4. Implement basic schema operations: create/drop table, add/modify/drop column, create/drop index; validate dialect, privilege and operation support. Provide structure comparison and refresh. Handle foreign-key dependencies and auto-commit semantics explicitly.
5. Add opt-in write-capable SQL execution for supported single statements, risk warnings, bounded pinned transaction sessions and timeout cleanup. Show transaction state and unknown outcomes; do not imply DDL rollback is universally possible.
6. Implement complete mutation/audit coverage, admin permission UI and production labeling. Keep production deployment disabled until Phase 8.

**End-of-phase gate — testing and fixing only now**

- Test read/write role isolation at API and actual DB grant levels, CSRF, confirmation replay/tampering, cross-profile access, identifier/value injection and unauthorized schema changes.
- Test CRUD with composite keys, NULL/defaults, stale rows, simultaneous edits, zero/multiple affected rows, keyless tables and disconnects. Verify no accidental overwrite or mutation retry.
- Test supported DDL on disposable databases, incompatible dialect features, foreign-key constraints, transaction commit/rollback and idle expiry. Verify cache invalidation.
- Run UI E2E for edit/confirm/cancel/conflict and audit coverage. Fix and rerun before checkpoint.

### Phase 6 — Import, export and bounded background jobs

**Implementation**

1. Implement internal persistent job records and bounded in-process workers with restart reconciliation, owner binding, queue limits, concurrency limits, timeouts and cancellation. Mark interrupted jobs explicitly; do not automatically replay partial imports.
2. Implement streaming CSV and JSON Lines export, schema/limited SQL export with correct dialect quoting and lossless serialization; expose raw versus spreadsheet-safe CSV mode. Record scope and consistency mode.
3. Implement private spool directory, disk quota, file ownership, sanitized names, expiry, cleanup, authorized downloads and safe partial-file handling. Use bounded export pools.
4. Implement streaming CSV import with header/column mapping, validation, row-level error reports, bounded batch writes and explicit transactional versus partial-commit mode. Restrict upload size and file types. SQL script import is optional and must remain disabled unless supported parser behavior is implemented.
5. Build job dashboard, SSE progress with reconnect and terminal state, import preview, export options and cancel/download UI. Progress may use processed rows/bytes without exact total counts.
6. Document what is and is not covered by export (e.g., routines, triggers, grants and point-in-time recovery are not a full backup unless separately implemented and proven).

**End-of-phase gate — testing and fixing only now**

- Validate large streaming exports with bounded memory, disk quotas, slow downloads, interrupted jobs and simultaneous interactive browsing. Verify authorized downloads and safe expiry.
- Test CSV quoting, newlines, Unicode, formula mitigation, binary/type handling and round-trip behavior for explicitly supported formats.
- Test import invalid rows, limits, malformed files, transactional rollback versus partial commits, restarts, cancellation and duplicate-key failures. If SQL import is included, validate dialect parser and reject unsupported constructs.
- Verify job isolation, SSE reconnect, cleanup and no orphaned tasks. Fix and rerun before checkpoint.

### Phase 7 — Performance engineering and operational readiness

**Implementation**

1. Add bounded operational metrics (request latency, pool usage, running queries, jobs, resource limits, errors), structured health/readiness, secure diagnostics and log rotation/retention guidance. No high-cardinality SQL text labels or public diagnostic endpoints.
2. Prepare deterministic benchmark scenarios and runners comparing the product with phpMyAdmin, WhoDB, DbGate and optionally Adminer/CloudBeaver. Use fixed tool versions, same DB, query semantics, page size, concurrency and hardware; record non-equivalent features.
3. Add workload profiles for browsing, filtering, raw queries, large cells, concurrent users, exports/imports, sustained sessions and failure/recovery. Prepare process/container RSS and CPU sampling plus browser heap/scroll measurements.
4. Implement pre-planned performance features: lazy metadata caching, bounded adaptive batch sizing within budgets, minimal static bundles, cancellation propagation and graceful load shedding. No benchmark-driven tuning until gate.
5. Implement production config template, resource-limit documentation and observable overload errors; make limits configurable within safe boundaries.

**End-of-phase gate — testing and fixing only now**

- Execute benchmark matrix and record raw artifacts, versions, hardware and p50/p95/p99. Verify 100k/1M/10M tiers and 100M if infrastructure is available.
- Measure idle/peak RSS, CPU, browser heap, query latency, export throughput, image size and cold startup. Perform sustained workload and failure recovery tests; investigate leaks and saturation.
- Tune and fix during this gate only; rerun identical scenarios after changes, retain before/after evidence. Compare alternatives fairly and do not manufacture favorable workloads or results.
- Require correctness, bounded resource behavior and responsive UI under declared benchmark conditions; document any unmet aspirational target and decide whether to block release or revise target transparently. Checkpoint after mandatory criteria pass.

### Phase 8 — Security hardening, Docker packaging and V1 release

**Implementation**

1. Complete threat model, permission matrix, deployment guide, configuration reference, migration/rollback procedures, operations runbook and known limitations. Review high-risk execution boundaries and ensure protections are implemented, not just UI warnings.
2. Finalize multi-stage Docker build, non-root user, minimal base image with CA certificates, persistent private state volume, graceful shutdown, healthcheck, supported amd64/arm64 builds and explicit version tags. Pin base versions/digests through release tooling.
3. Add release CI gate, dependency/SBOM generation, vulnerability scanning, image signing/provenance where supported, checksums and changelog workflow. Use Apache-2.0 as proposed license after dependency/license review.
4. Provide secure Compose and Cloudflare Access/reverse proxy examples. Bind host port to loopback by default, no exposed target DB port, enforce app auth even behind proxy, restrict trusted proxy headers and configure secret mounts and HTTPS.
5. Implement secure upgrade/migration workflow for internal SQLite and secret handling; document application-state backups versus target DB backups. Add rollback compatibility instructions and incident response guidance.
6. Disable incomplete functionality, verify release metadata configuration and prepare a deployment acceptance checklist. Do not publish image or enable production access during implementation.

**End-of-phase gate — testing and fixing only now**

- Run full unit, integration, E2E, race detector, dependency/security scans, API authorization matrix, parser fuzz tests, secret/log review and container hardening checks. Obtain independent security review before recommending production write access.
- Test supported DB/version matrix and both container architectures, persistent restart, image upgrades, migration failure, application-state backup/restore and graceful termination. Run final benchmark regression.
- Test TLS, auth, proxy trust, SSRF, XSS from SQL cells, CSRF, session/role isolation, cursor/job tampering, resource exhaustion, CSV injection and cancellation/transaction races. No unresolved critical/high security findings for release; document any lower-risk accepted findings.
- Perform acceptance on sanitized staging copy of representative hotel schema, using read-only credentials first; then write-enabled credentials only on disposable staging. Never perform destructive validation on actual production data.
- Fix findings, rerun affected and full release checks, record artifacts and final sign-off. Publish versioned image only after explicit authorization. First production adoption should be read-only with separate approval for write access.

### Phase 9 — Optional post-V1 expansion (not a release dependency)

Only start once V1 is accepted. Prioritize actual demand: PostgreSQL adapter, managed SQLite, SSH tunnels, more advanced schema tools or robust dump/restore integration. Split each expansion into its own separately scoped implementation phase with the identical end-of-phase testing/fixing rule. Do not implement them during V1.

## 10. Performance acceptance and benchmark methodology

These are proposed engineering targets, not existing measurements or guarantees. Record hardware, database location, DB settings, seed, schema, versions, concurrency and cold/warm state. Benchmark on synthetic data; test against both ordinary narrow transaction tables and adversarial wide tables.

| Metric | Proposed target / required behavior |
|---|---|
| Idle container RSS | Aim for <50 MiB after warm-up; measure actual steady-state usage |
| Runtime image size | Aim for <100 MiB uncompressed; report compressed size separately |
| Cold startup | Aim for <2 seconds to local readiness, excluding image pull and remote DB connection |
| Indexed page retrieval | Aim for p95 <100 ms API time on nearby healthy DB, 100 narrow rows, warmed index, declared single-user scenario |
| Data scale | Verify up to 10M rows for initial claim; 100M target if benchmark infrastructure permits |
| Scrolling | Aim for 60 FPS on specified browser/device with representative rows and columns; measure frame times |
| Browse page cap | 100 rows default, 1,000 max, plus byte cap; limits enforced backend and client |
| Result/stream limits | Suggested defaults: 10,000 rows or 32 MiB wire payload, whichever comes first; explicit truncation |
| Browse payload | Suggested cap 4 MiB; return truncated/partial state or require narrower projection |
| Cell preview | Suggested 4 KiB; explicit detail fetch with separate size cap |
| Query deadline | Suggested 30 seconds interactive; 10 seconds browse; configurable with maximums |
| Active queries | Suggested global 16, per profile 4, per user 2; validate pool caps and fairness |
| Export/import | Suggested 1 active job per profile and global 2; configurable disk, row and runtime limits |
| Cache | Default 5 pages per active tab, with byte cap (e.g. 8 MiB per tab, 32 MiB overall); evict inactive results |
| Cancellation | UI acknowledges immediately after accepted cancel; record actual local/server cancellation separately |
| Sustained load | No unbounded memory, file descriptor, connection, job or cache growth; measure over a reproducible soak test |
| Slow query isolation | Other tabs and navigation remain usable; unrelated connections can progress within configured capacity |

Suggested benchmark scenarios: indexed first/deep pages with comparable SQL, offset fallback, filtered indexed/unindexed sorts, 500-column tables where supported, large JSON/BLOB columns, 1/5/10 concurrent sessions, slow clients, database interruption, large streaming export and simultaneous browsing. Compare alternatives on equivalent work, report unsupported cases as such, and include cold/warm cache distinction. Do not judge performance solely by Go versus PHP/Java/Node architecture. Memory caps apply to retained application buffers; database/server/driver allocations need separate measurement and protections.

Mandatory release conditions: no incorrect rows or lost precision; no automatic exact count; limits enforced; no full-result buffering; permission isolation; stable behavior under the documented supported workload. Numerical stretch targets may be revised only with recorded evidence and explicit disclosure, never silently.

## 11. Deployment specification

Illustrative Compose configuration (image name and environment variable names are planned contracts, not an already published image):

```yaml
services:
  db-manager:
    image: ghcr.io/your-org/db-manager:${DB_MANAGER_VERSION:?Set a tested release version}
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      APP_DATA_DIR: /data
      APP_MASTER_KEY_FILE: /run/secrets/db_manager_key
      APP_BOOTSTRAP_SECRET_FILE: /run/secrets/db_manager_bootstrap
      APP_PUBLIC_URL: https://db.example.com
      APP_MAX_ACTIVE_QUERIES: "16"
    secrets:
      - db_manager_key
      - db_manager_bootstrap
    volumes:
      - db-manager-data:/data
    read_only: true
    tmpfs:
      - /tmp:size=64m
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
    mem_limit: 512m
    cpus: 1.0
    networks:
      - db-admin-network

volumes:
  db-manager-data:

secrets:
  db_manager_key:
    file: ./secrets/master-key
  db_manager_bootstrap:
    file: ./secrets/bootstrap-secret

networks:
  db-admin-network:
    external: true
```

Create the private network and attach only authorized database endpoints. Ensure mounted volume and secrets are accessible to the chosen non-root UID with restrictive permissions. Remove/revoke the bootstrap secret after setup as documented. Set network allowlists, trusted proxies, DB TLS and actual operational limits for the deployment. If cloudflared is on the host, loopback works; if cloudflared runs in Docker, use an explicitly shared private ingress network and the service address rather than its own localhost. Keep Cloudflare Access/MFA as an extra layer, not a replacement for app authorization. Do not expose MySQL publicly. The 512 MiB memory and 1 CPU limits are initial safety settings to validate, not proven minimum requirements.

## 12. Phase status report template

Create `docs/PHASE_STATUS.md` and append one report per phase:

```markdown
## Phase N — Name
- Status: Not started | Implementation | Validation | Blocked | Passed
- Implemented scope:
- Explicitly deferred scope:
- Validation window started after implementation completed: yes/no
- Commands executed and results:
- Tests / benchmarks / security findings:
- Defects fixed in validation window:
- Regression rerun results:
- Limitations or unavailable infrastructure:
- Evidence / logs / benchmark artifacts:
- Completion criteria satisfied: yes/no
- Checkpoint commit (if applicable):
```

Suggested gate commands (adapt to actual scripts; run only within validation windows): `go test ./...`, `go test -race ./...` where supported, `go vet ./...`, frontend lint/typecheck/unit test/build scripts, `go build ./cmd/server` after assets exist, Testcontainers integration tests, Playwright E2E, Docker build/smoke checks, and phase-specific benchmark/security commands. CI should be manually triggered or run on checkpoint commits rather than on every implementation edit. Record precise actual commands, not just this suggested list.

## 13. Definition of done for V1

- A single Docker image serves a modern UI and Go API; no additional runtime services required apart from target databases.
- Authenticated users can manage authorized MySQL/MariaDB connections, explore schema, browse data, run bounded SQL, and perform authorized edits/schema operations and import/export.
- Large-table browsing is correct and bounded; no unrequested full counts, unlimited result loading or browser rendering of entire tables.
- Security and permission boundaries are enforced server-side and at the DB; release security review and production-readiness checklist completed.
- Benchmarks, compatibility matrix, known limitations, security docs and deployment/upgrade instructions are published with actual results.
- All eight required phase gates passed; testing/fixing happened only after each phase's implementation was complete; any blocked or unverified scope is clearly disclosed.
- Production rollout begins read-only; write access requires explicit approval and least-privilege DB identities.

## 14. Technical references

Use official docs when implementing and pinning dependencies. These references clarify key design assumptions; they are not claims that this project has been implemented or benchmarked.

- Go database/sql: https://pkg.go.dev/database/sql
- Go embed: https://pkg.go.dev/embed
- Gin: https://gin-gonic.com/docs/
- MySQL driver (pooling, cancellation behavior): https://github.com/go-sql-driver/mysql
- MySQL SELECT syntax: https://dev.mysql.com/doc/refman/8.4/en/select.html
- MySQL timeout variables (SELECT limitations): https://dev.mysql.com/doc/refman/8.4/en/server-system-variables.html
- MariaDB documentation: https://mariadb.com/docs/
- TanStack Table pagination: https://tanstack.com/table/v8/docs/guide/pagination
- TanStack Table virtualization: https://tanstack.com/table/latest/docs/framework/react/guide/virtualization
- TanStack Query: https://tanstack.com/query/latest/docs/framework/react/overview
- Vite: https://vite.dev/guide/
- shadcn/ui: https://ui.shadcn.com/docs
- Monaco: https://github.com/microsoft/monaco-editor
- Docker multi-stage builds: https://docs.docker.com/build/building/multi-stage/
- OWASP ASVS: https://owasp.org/www-project-application-security-verification-standard/

**Execution instruction:** Start Phase 1 only. Implement the entire phase, then run its end-of-phase validation, fix defects, rerun and update the phase report. Repeat this sequence for every subsequent phase. Do not test or fix between implementation tasks, and do not claim completion without gate evidence.
