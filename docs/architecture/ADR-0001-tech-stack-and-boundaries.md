# ADR-0001: Technology Stack & Package Boundaries

- **Status:** Accepted (Phase 1)
- **Date:** 2026-12-16
- **Context:** We need a single-binary, self-hosted MySQL/MariaDB administration workspace that stays predictable and responsive under large production workloads without requiring external caches, Node runtime servers, or ORMs.

## Decision

1. **HTTP & Backend (`Go + Gin`):**
   - Pin Go `1.26+` with `github.com/gin-gonic/gin` strictly confined to `internal/httpapi` (routing, DTO parsing, HTTP security headers, body limits, error envelopes).
   - Keep `internal/app` as the lifecycle composition root and `internal/database` framework-independent (plain Go structs and interfaces accepting `context.Context`, zero Gin imports).
2. **Frontend (`React + TypeScript + Vite + Tailwind CSS v4 + shadcn/ui`):**
   - Build a static SPA under `web/` using React 19/18, TypeScript, Vite, Tailwind CSS v4, copy-owned shadcn/ui primitives (`cva` + `cn`), Lucide icons (`1.5px` stroke), TanStack Query (server state), Zustand (UI layout/tab state only), and React Router (deep-linkable non-secret paths).
   - Self-host `@fontsource/ibm-plex-sans` and `@fontsource/jetbrains-mono` so strict CSP (`font-src 'self'; script-src 'self'; style-src 'self'`) never contacts external CDNs.
3. **Target Database Policy:**
   - No ORM for target MySQL/MariaDB instances. Direct SQL via `database/sql` and `github.com/go-sql-driver/mysql` will be introduced in Phase 2 inside `internal/database/mysql` with explicit dialect capability flags.

## Consequences

- `internal/database` can later power a CLI or alternative HTTP router with zero HTTP coupling.
- Single runtime container requires zero Node.js runtime or Redis process.
- Strict separation between server state (TanStack Query) and local UI state (Zustand) prevents stale cached query results from leaking across sessions or tabs.
