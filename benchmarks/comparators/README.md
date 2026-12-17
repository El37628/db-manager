# Equivalent SQL comparison

Run `scripts/phase7-gate.sh` to provision isolated disposable MySQL and MariaDB fixtures. The comparison uses the same seeded MySQL instance and the same SELECT-only credentials for every client. It verifies 100 ordered row identifiers from the 1M-row first and deep indexed pages. Warm samples run at concurrency 1 and 5. Their p50, p95 and p99 describe elapsed HTTP request through result decoding and row verification. Login and fixture setup are outside timed samples. The first request in each scenario can reuse a previously warmed database.

| Tool | Pinned version | Protocol |
|---|---|---|
| DB Manager | Current checkout | Query reservation plus full NDJSON response |
| phpMyAdmin | 5.2.3 | SQL form AJAX response |
| WhoDB | 0.139.0 | GraphQL SQL submission |
| DbGate | 7.3.7-alpine | SQL data HTTP endpoint |

Browser rendering, authentication setup and application-specific table widgets are outside these comparison timings. The tools serialize results differently. DB Manager runs as a local binary and the alternatives use loopback-published containers on the same host. DB Manager uses one Go worker thread for this comparison and comparator containers are limited to one Docker CPU and 512 MiB memory. Host scheduling and runtime memory accounting differ, so these are deployment-level timings. The app-specific browser measurements and the Go browse service benchmark are separate artifacts.

The comparator exits nonzero if a client image, adapter, or expected row sequence is unavailable. Other tools still run and write both raw samples and blockers to the JSON output. Sources include the [phpMyAdmin setup documentation](https://docs.phpmyadmin.net/en/latest/setup.html), [WhoDB GraphQL schema](https://raw.githubusercontent.com/clidey/whodb/0.139.0/core/graph/schema.graphqls), and [DbGate connection configuration](https://docs.dbgate.io/dbgate/customization/env-variables/).
