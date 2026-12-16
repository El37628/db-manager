# Threat Model & Security Verification Checklist (Phase 2)

**Scope:** Phase 1 HTTP/SQLite/SPA foundation plus Phase 2 authentication, RBAC, CSRF, encrypted credentials, outbound network policy, target DB pooling, TLS verification, and lazy schema discovery. Target data browsing, raw SQL, mutations, and import/export remain disabled until Phases 3–6.

---

## 1. Entry Points, Trust Boundaries & Assets

| Entry Point / Boundary | Trust Level | Implemented Controls | Deferred Scope (`TODO(security)`) |
|---|---|---|---|
| Auth bootstrap & login (`/api/v1/setup`, `/api/v1/auth/*`) | Untrusted client | One-time `APP_BOOTSTRAP_SECRET` (`subtle.ConstantTimeCompare`), Argon2id (`64 MiB`, `t=3`, `p=2`), dummy Argon2id timing protection, bounded sliding-window login throttling, per-IP token-bucket rate limiter, 12–128 char password policy. | `TODO(security)`: Optional OAuth/OIDC, MFA, and leaked-password corpus checking in future hardening. |
| Sessions & CSRF | Untrusted browser | OS-random 256-bit tokens stored as SHA-256 hashes in SQLite, `__Host-` `HttpOnly` `Secure` `SameSite=Lax` cookies under HTTPS (`APP_SECURE_COOKIES`), idle + absolute expiry, periodic rotation, `LogoutAll` revoking all user sessions, double-submit + server-hash CSRF validation on all mutations. | `TODO(security)`: `APP_SECURE_COOKIES=false` fallback is strictly for local `127.0.0.1` HTTP dev/tests. |
| Saved DB Credentials (`connection_profiles`) | Admin input -> SQLite | Optional passwords encrypted with AES-256-GCM + unique 12-byte random nonces + AAD (`id|dialect|host`) using 32-byte mounted `APP_MASTER_KEY_FILE`/`APP_MASTER_KEY`; fails closed if key missing; never returned in API JSON or logged. | `TODO(security)`: Key rotation command & multi-version key keyring in Phase 8. |
| Outbound Target DB Connections (`policy.NetworkPolicy` + `mysql.OpenDB`) | Admin config -> Network | Host/port/CIDR allowlist, resolves DNS via `LookupIPAddr` and dials validated IP directly via `DialFunc` (prevents DNS rebinding), unconditionally blocks `0.0.0.0`, multicast, `169.254.0.0/16`, `fe80::/10`, `fd00:ec2::254`, blocks loopback unless `APP_ALLOW_LOOPBACK_DB=true`, requires explicit policy for RFC1918 private networks. | `TODO(security)`: Container-level egress firewall policies documented in Phase 8. |
| Target DB TLS & Driver | Network -> MySQL/MariaDB | `verify_full` (Min TLS 1.2 + CA + hostname) default; `verify_ca` (Min TLS 1.2 + CA verification without hostname check); `preferred` opt-in only; `multiStatements=false`, `interpolateParams=false`, `AllowAllFiles=false`, CA path contained via `storage.ResolveUnderDir` inside `certs/`. | Phase 5 adds separate write-mode DB identity pools. |
| Authorization & Schema Cache | Authenticated users | Admin-only profile/user/grant/audit endpoints; viewers/operators scoped strictly to `connection_grants`; schema TTL cache keyed by `(connectionID, actorUserID, ...)` preventing cross-user privilege leakage. | Phase 3 adds browse/keyset cursor signing; Phase 4/5 add SQL & write authorization. |
| Audit Trail (`audit_events`) | Internal SQLite | Records `request_id`, `actor_user_id`, `connection_id`, `database_name`, `operation_category`, `status`, `duration_ms` without storing passwords, tokens, SQL text, or cell values. | Phase 8 covers external log shipping and retention rotation. |

---

## 2. Phase 2 Security Verification Checklist

- Confirm unauthenticated calls to `/api/v1/connections*`, `/api/v1/users*`, `/api/v1/audit` return `401 unauthorized`.
- Confirm missing/mismatched `X-CSRF-Token` fails closed (`403`) on `POST /setup`, `POST /auth/login`, `POST /auth/logout`, and `POST/PATCH/DELETE /connections*`.
- Confirm `viewer` / `operator` cannot access admin endpoints (`403`) or non-granted connections (`403`).
- Confirm connection JSON payloads and `slog` output never contain plaintext passwords, hashes, session tokens, or raw SQL errors.
- Confirm `NetworkPolicy` blocks `169.254.169.254`, `fe80::1`, default loopback, private ranges outside allowlist, and unauthorized ports.
- Confirm `verify_full` rejects non-TLS / untrusted-cert MySQL/MariaDB connections safely.
- Confirm `DeactivateUser` and `LogoutAll` revoke all active sessions immediately.
- Confirm strict CSP (`script-src 'self'; style-src 'self'; font-src 'self'`) passes in Chromium with zero violations.

## 3. Phase 6 transfer boundaries

Transfer routes use existing same-origin session authentication. Submission and cancellation also require CSRF. The owner and current connection grant are checked for job data, events and file access. Imports additionally require a separate write identity, live write authorization, and a mapped InnoDB target. Background workers recheck the stored connection version before execution. Imports recheck write authorization before committing.

Uploads use a bounded multipart reader and private, opaque spool files. Worker, queue, row, upload, runtime, progress stream, download and shared-disk limits constrain resource use. The upload parser passes typed values as SQL parameters. Export downloads are attachments, and raw CSV is meant for machine processing. Spreadsheet-safe CSV alters potentially formula-like fields. See [Import and export jobs](../TRANSFER_JOBS.md) for format limits and restart behavior.

The spool contains sensitive data during its short retention window. Run the application under its dedicated account and protect the state volume and any state backup. Logging and CSV error reports omit uploaded cell values and raw database errors.
