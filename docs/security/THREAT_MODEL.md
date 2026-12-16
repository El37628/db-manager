# Threat Model & Security Verification Checklist (Phase 1 Foundation)

**Scope:** Phase 1 HTTP boundary, internal SQLite state persistence, static SPA embedding, and container runtime. Target DB access, authentication, credentials, and mutations remain disabled in Phase 1 and are explicitly tracked as `TODO(security)` boundaries for Phases 2–6.

---

## 1. Entry Points, Trust Boundaries & Assets

| Entry Point / Boundary | Trust Level | Phase 1 Protections | Deferred Scope (`TODO(security)`) |
|---|---|---|---|
| Browser -> Go HTTP server (`/`, `/assets/*`) | Untrusted client | Strict CSP (`script-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Permissions-Policy`, immutable asset caching, `no-cache` on `index.html`. | Phase 4 adds CSP worker directive strictly scoped for local Monaco workers (`worker-src 'self' blob:`) without CDN origins. |
| Browser -> API (`/api/v1/health`, `/api/v1/ready`) | Untrusted client | Method allowlist (405 JSON on `TRACE`/`PUT`/etc.), `http.MaxBytesReader` body limit (413 JSON), `Cache-Control: no-store`, strict origin-only CORS (disabled by default), explicit API 404 (no HTML fallback), request ID tracing. | Phase 2 adds Argon2id bootstrap/login, `__Host-` `HttpOnly` `Secure` `SameSite=Lax` sessions, CSRF validation, and per-route rate limiting before exposing non-health endpoints. |
| Go server -> Internal SQLite (`<APP_DATA_DIR>/app.db`) | Trusted boundary | `0700` private state directory, `0600` DB file, `ResolveUnderDir` trailing-separator traversal guard, parameterized `?` queries only, `PRAGMA foreign_keys = ON`, transactional migrations. | Phase 2 adds AES-GCM encrypted DB credentials backed by external `APP_MASTER_KEY_FILE`. |
| Logging & Error Responses | Internal/operator | `slog` redaction filter strips `password`, `secret`, `token`, `authorization`, `cookie`, `dsn`, `master_key`; generic JSON error codes without stack traces or SQL strings. | Phase 2 adds structured `audit_events` recording actor/connection/operation without storing raw SQL/row secrets. |
| Container Runtime | Host/Docker boundary | Multi-stage build, non-root UID/GID `10001`, no Node.js runtime, `read_only: true`, `cap_drop: [ALL]`, `no-new-privileges:true`, loopback host port `127.0.0.1:8080`. | Phase 8 performs full SBOM, vulnerability scan, and container hardening audit. |

---

## 2. Threat Scenarios Covered in Phase 1

1. **XSS / Script Injection via SPA or Headers:**
   - *Mitigation:* Zero `dangerouslySetInnerHTML`, `innerHTML`, `eval`, or inline `<script>`/`<style>` in `web/index.html` and React components; React auto-escaping everywhere; strict CSP blocks inline scripts and remote origins.
2. **Clickjacking & MIME Sniffing:**
   - *Mitigation:* `X-Frame-Options: DENY`, CSP `frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`.
3. **Path Traversal / Prefix Bypass in State Directory:**
   - *Mitigation:* `storage.ResolveUnderDir` rejects `..`, absolute subpaths, and sibling prefix bypasses (`/data-evil` vs `/data/`) via `cleanBase + filepath.Separator`.
4. **SQL Injection in Internal Storage:**
   - *Mitigation:* All SQLite repository queries use static SQL strings with `?` positional parameters.
5. **Sensitive Error / Secret Disclosure in Logs or API:**
   - *Mitigation:* Structured logger redacts secret keys; API errors return sanitized `ErrorCode` + `request_id`; `/api/v1/health` and `/api/v1/ready` expose only non-secret status booleans.
6. **Oversized Request DoS / Unsupported HTTP Verbs:**
   - *Mitigation:* `BodyLimitMiddleware` caps body reads via `http.MaxBytesReader` (default 1 MiB); `MethodAllowlistMiddleware` blocks `TRACE`, `CONNECT`, `PUT`, etc.

---

## 3. Mandatory Security Verification Plan (Executed in Phase 1 Gate)

- Verify HTTP headers on `/`, `/api/v1/health`, and `/api/v1/ready` confirm strict CSP (no `unsafe-inline`, no `unsafe-eval`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Permissions-Policy`, and `Cache-Control: no-store` on `/api/*`.
- Verify `/api/v1/nonexistent` returns JSON `404` (never `index.html`).
- Verify `TRACE /api/v1/health` returns JSON `405`.
- Verify oversized payload triggers `413 payload_too_large`.
- Verify `ResolveUnderDir` unit tests fail closed on `../`, absolute paths, and sibling prefix collisions.
- Verify static code scan finds zero `dangerouslySetInnerHTML`, `innerHTML`, `alert(`, `confirm(`, `prompt(`, `localStorage` auth tokens, SQL concatenation, or `0.0.0.0` listeners in Go/Vitest test files.
- Verify Docker runtime image contains no `node` binary and runs as non-root UID `10001`.
