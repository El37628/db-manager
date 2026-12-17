# Operational limits

An administrator can retrieve a snapshot at `GET /api/v1/diagnostics` using the same authenticated session as the workspace. The endpoint groups HTTP latency and errors by registered route template and method. Its fixed non-cumulative bucket boundaries are in milliseconds, with an extra bucket for requests above the last boundary. Counts reset with the process. Pool wait counters cover current pools and can fall after eviction. Query and transfer snapshots may change independently while the response is collected.

Public `/api/v1/health` reports process liveness and version. `/api/v1/ready` checks access to internal state and returns 503 during drain or storage unavailability. Readiness has no dependency on a saved target database. Use the connection check in the workspace for target readiness.

Copy [the environment template](../../deployment/app.env.example) and adjust it for your deploy. Existing query, transaction, spool and connection pool limits continue to apply independently of HTTP admission.

| Limit | Default | Configured range |
|---|---:|---:|
| Ordinary API requests | 32 | 1–256 |
| Long streams and uploads | 24 | 1–128 |
| Password-hashing requests | 2 | 1–8 |
| Readiness, cancellation, logout and rollback | 8 | Fixed |
| Retained interactive query records | 2,048 | Fixed, oldest finished evicted first |
| Metadata cache | 1,000 entries, approximately 16 MiB | Fixed bounds with configurable TTL |

An admission rejection returns `503 service_unavailable` and `Retry-After: 1`. Per-IP rate limiting and exhausted query or job queues can return 429. Retry a rejected read with backoff. For writes or imports, only retry when admission explicitly rejected the request before the operation started. If the connection drops after submission, check the actual job or transaction outcome first.

## Logs

The server writes structured logs to standard output. Set `APP_LOG_FORMAT=json` for a collector and `APP_LOG_LEVEL=info` for ordinary operation. Keep logs private. Bound retention in the hosting system. Docker's local logging driver supports rotation through its `max-size` and `max-file` options, such as 10 MB × 5 files. Logging settings apply when creating a container. [Docker local file logging driver](https://docs.docker.com/engine/logging/drivers/local/)

Use the diagnostic counters or sample logs over comparable traffic windows. A single snapshot lacks historical percentiles, and a high cumulative pool wait count can reflect earlier traffic. Avoid collecting row values or SQL text.
