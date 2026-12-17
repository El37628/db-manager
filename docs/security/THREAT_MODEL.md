# DB Manager threat model

DB Manager serves one same-origin application backed by private SQLite state. Target MySQL and MariaDB credentials determine target privileges. HTTPS is terminated by the configured reverse proxy. Restrict ingress, egress and host access at deployment.

| Boundary | Main risk | Controls |
|---|---|---|
| Browser and API | Session theft, CSRF, reflected or stored XSS | Secure host-only cookies under HTTPS, server-side expiry and revocation, CSRF on writes, strict CSP, React text escaping, and sanitized errors. |
| Login and setup | Guessing, repeated expensive password verification | One-time bootstrap and Argon2id, bounded authentication admission, per-IP rate limit, and login failure windows. |
| Connection registration and DNS | SSRF, DNS rebinding, accessing private infrastructure | Administrator-only registration, configured host/CIDR/port policy, validation of every resolved destination, pinned dial address, explicit egress firewall. |
| Target credentials | Credential leakage, role bypass | AES-GCM bound to connection identity, separate read/write pools, per-profile grants, state directory and key ownership, verified target TLS in production. |
| Browse and SQL | Unauthorized writes and unsafe SQL generation | Validated identifiers and parameters, bounded request and result sizes, read-only target grants, single-statement policy, cursor authentication. |
| Write controls | Intent mismatch, stale rows and ambiguous transaction outcomes | Server-side role and profile checks, approval tied to the current profile revision, optimistic verification, pinned transactions and timeouts. Run DDL separately from pinned transactions. Generate a fresh preview after an application restart. |
| Transfers | CSV formulas, import misuse, artifact exposure and exhaustion | Owner and grant checks, private quota and retention, spreadsheet-safe format, prepared import statements, bounds on workers/rows/uploads and immutable job scope. |
| Release and backup | Untrusted images or restored active credentials | Pinned inputs, artifact checksums and attestations, verified backup, session revocation on restore, separate protected master key. |
| Proxy forwarding | Forged client identity, origin access without the proxy | Explicit trusted-proxy addresses, loopback ingress and a private DB network. Keep application authentication even when using external access controls. |

## Roles and target permissions

| Operation | Viewer | Operator | Administrator |
|---|---|---|---|
| List, inspect, browse, read SQL and export | Assigned connections | Assigned connections | All connections |
| Edit rows, import, write SQL and supported DDL | — | Assigned operator access with explicit write grant, applicable profile and target write permissions | Applicable profile and target write permissions |
| Read, cancel or download transfers | Own, with current access | Own, with current access | Own, with current access |
| Change connection profiles, grants and users | — | — | Allowed |
| Read audit records and diagnostics | — | — | Allowed |

Local cancellation stops the application workflow. The server may still complete an operation after a timeout or connection loss. Confirm the target outcome before repeating an ambiguous write.

The app stores unencrypted transfer data in its short-lived private spool and encrypted passwords in application state. Protect app state, the master key and any backups. Application audit events are metadata-only and a host administrator can modify local state. Use an authorized external collector when audit evidence must survive host compromise.

## Incident response

1. Restrict ingress or temporarily stop the app. Turn off production write access and revoke affected application sessions and database grants.
2. Preserve a private state snapshot and the relevant proxy, app and database logs. Keep export contents and credentials out of incident messages.
3. Identify connection and transaction IDs, confirm any ambiguous outcomes on the target, and rotate affected database credentials. Replace the state encryption key if its custody was lost.
4. Restore service with audited read-only credentials and verify controls before restoring any writes.
