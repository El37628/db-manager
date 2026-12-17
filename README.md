# DB Manager

Self-hosted, production-first web administration workspace for MySQL and MariaDB, packaged as a single Go binary and Docker image with an embedded React + TypeScript SPA.

## Current Status

**Phase 8 — V1 release candidate** (see [Phase Status](docs/PHASE_STATUS.md) and the [implementation plan](database-manager-implementation-plan.md)).

DB Manager includes authenticated connection profiles, a schema explorer, a virtualized table browser, an SQL workspace with bounded execution, and opt-in writes with separate database credentials. Open **Jobs** to export individual tables or views and to preview and import mapped CSV rows into InnoDB tables. See [Import and export jobs](docs/TRANSFER_JOBS.md) for format, scope, access and retention details.

## Local Development

### Prerequisites
- Go 1.26.12+
- Node.js 22.12+ and npm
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

### Release Candidate Validation Gate
```bash
./scripts/phase8-gate.sh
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
- [Operational limits and diagnostics](docs/performance/OPERATIONS.md)
- [Deployment and configuration](docs/DEPLOYMENT.md)
- [State backup, upgrade and rollback](docs/UPGRADE.md)
- [Release packaging and acceptance](docs/RELEASE.md)
- [OpenAPI Specification](api/openapi.yaml)
- [Phase Status Log](docs/PHASE_STATUS.md)
