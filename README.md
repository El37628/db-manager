# DB Manager

Self-hosted, production-first web administration workspace for MySQL and MariaDB, packaged as a single Go binary and Docker image with an embedded React + TypeScript SPA.

## Current Status

**Phase 1 — Project foundation and application shell** (see [docs/PHASE_STATUS.md](docs/PHASE_STATUS.md) and [database-manager-implementation-plan.md](database-manager-implementation-plan.md)).

Implemented in Phase 1:
- Go + Gin HTTP service with typed configuration, redacted structured `log/slog` logging, request IDs, strict security headers (CSP, `X-Content-Type-Options`, `X-Frame-Options`, `Permissions-Policy`), body limits, method allowlist, and graceful shutdown.
- Internal pure-Go SQLite storage (`modernc.org/sqlite`) with `0700` private state directory, traversal-safe path containment, and versioned SQL migrations.
- Embedded React + TypeScript + Vite + Tailwind CSS v4 workspace shell with Light/Dark themes, self-hosted fonts (`IBM Plex Sans` and `JetBrains Mono`), WCAG 2.2 AA accessibility, and live `/api/v1/health` + `/api/v1/ready` status monitoring.
- Multi-stage Docker image and disposable MySQL 8.4 / MariaDB 11.4 development fixtures (`compose.yaml`).

> **Note:** Target database connections, authentication, browsing, SQL execution, mutations, and import/export remain disabled in Phase 1 and are scheduled across Phases 2–6.

## Local Development

### Prerequisites
- Go 1.26+
- Node.js 22+ and npm
- Docker & Docker Compose (optional, for container packaging and disposable test databases)

### Build & Run
```bash
# Build frontend assets for go:embed
npm --prefix web ci
npm --prefix web run build

# Build and start server (listens on 127.0.0.1:8080 by default)
go build -o bin/db-manager ./cmd/server
APP_DATA_DIR=./data ./bin/db-manager
```

### Phase 1 Validation Gate
```bash
./scripts/phase1-gate.sh
```

### Disposable Database Fixtures (Phase 2+)
```bash
docker compose --profile dbs up -d
```

## Documentation
- [Implementation Plan](database-manager-implementation-plan.md)
- [Agent Workflow & UI Skills Contract](AGENTS.md)
- [Design System](docs/DESIGN.md)
- [Architecture Decision Records](docs/architecture/ADR-0001-tech-stack-and-boundaries.md)
- [Threat Model & Security Checklist](docs/security/THREAT_MODEL.md)
- [Performance Targets](docs/performance/README.md)
- [OpenAPI Specification](api/openapi.yaml)
- [Phase Status Log](docs/PHASE_STATUS.md)
