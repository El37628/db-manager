# Phase 7 performance evidence

Fixture MySQL 8.4.9, Intel Core i7-12700F, 20 logical CPUs, Linux x86-64. The workload used Go 1.26.12, Chromium 141.0.7390.37 and local database containers. Each warm latency scenario collected 30 samples. Measurements describe this host and workload.

| Indexed browse scenario | Service p50 | Service p95 | Service p99 |
|---|---:|---:|---:|
| 100k first page | 1.08 ms | 1.71 ms | 2.50 ms |
| 1M first page | 1.06 ms | 1.44 ms | 1.47 ms |
| 10M first page | 1.10 ms | 1.75 ms | 1.85 ms |
| 10M deep keyset | 1.15 ms | 1.64 ms | 1.66 ms |

The 10M first-page HTTP measurements were 18.34 ms p95 with one worker, 66.71 ms with five, and 131.01 ms with ten. The under-100-ms target is scoped to one warm user. Service measurements exclude HTTP and browser costs. The 100M optional tier was outside this gate's declared fixture scope.

The 60-second five-worker soak returned 3,373 pages. Across the full HTTP workload, RSS peaked at 163,420 KiB after sign-in and fell to 44,160 KiB at the final sample. File descriptors peaked at 24 and ended at 15. The process consumed 9.92 CPU seconds over the roughly 70-second sampled interval. The 10,000-row CSV produced 32,058,905 bytes at 150 MiB/s from submission to observed availability. The 1,000-row import finished in 410 ms. A cancelled reservation was followed by a successful query. The job and query limits remain separate.

Chromium scroll frames had a 17.90-ms p95 during the 90-frame headless sample. JS heap grew from 7,386,056 to 10,204,788 bytes in that sample. This records one virtualized scroll interaction and does not establish a sustained physical-device frame rate. Leaving the SQL route restored the tab's runnable state when the user returned.

The initial entry chunk dropped from 652.61 kB raw and 185.40 kB gzip in Phase 6 to 423.82 kB raw and 128.05 kB gzip. Other routes now load their own bundles.

## Equivalent 1M-row query comparison

p95 milliseconds through full HTTP response and row verification. All tools returned the same 100 ordered IDs for the same two SQL statements. The results include different response formats and request counts. See [the comparator methodology](../../benchmarks/comparators/README.md).

| Client | First, 1 worker | First, 5 workers | Deep, 1 worker | Deep, 5 workers |
|---|---:|---:|---:|---:|
| DB Manager | 5.06 | 14.97 | 4.62 | 19.50 |
| phpMyAdmin 5.2.3 | 51.75 | 111.07 | 26.81 | 107.16 |
| WhoDB 0.139.0 | 3.67 | 13.79 | 4.69 | 8.34 |
| DbGate 7.3.7 | 7.55 | 9.04 | 4.30 | 51.84 |

Each scenario retains p50, p95, p99 and the raw samples in the phase evidence. These measurements cover bounded read SQL over the HTTP interfaces and supply no cross-tool comparison for exports, imports, virtual scrolling, or failure recovery. The Docker containers were limited to one CPU, and the native DB Manager comparison used GOMAXPROCS=1. Runtime memory accounting differs between the apps.

The final Docker build reached local readiness in 436 ms including container creation. Idle RSS was 20,016 KiB from the container process status. Docker reported 11.18 MiB of cgroup memory at that sample. The uncompressed root filesystem export was 24,414,720 bytes. The gzipped Docker archive was 10,758,074 bytes. These distinguish process memory, container accounting, and two image-size boundaries.
