# Phase 3 Benchmark Report — Keyset vs Offset Pagination & Wide/Large Cell Stress

## Test Environment

- **Host OS / Kernel:** Linux `6.18.33.2-microsoft-standard-WSL2` (`x86_64`)
- **CPU / Memory:** 20 logical CPUs (`12th Gen Intel(R) Core(TM) i7-12700F`), `32012 MiB` system RAM
- **Go Runtime:** `go1.26.3 linux/amd64`
- **Database Container:** Docker `28.4.0` running MySQL `8.4.9` on `127.0.0.1:13306` (`compose.yaml` `mysql-dev` service)
- **Measurement Timestamp:** `2026-12-16T16:32:38Z`
- **Benchmark Harness:** `cmd/benchseed` (tiers `100k,1m` + synthetic stress tables) and `cmd/benchrun` (`30` warm iterations per scenario after 1 cold metadata+query pass; `BrowseTimeout=10s`, `MaxPayloadBytes=4194304`, `CellPreviewBytes=4096`)
- **Scale Disclosure:** `100k` and `1m` tiers plus the 250-column, 64 KiB large-cell, and 10k keyless tables were seeded and measured directly against live MySQL `8.4.9`. The `10m` and `100m` tiers were not seeded in this local validation run and remain unmeasured here.

## Synthetic Dataset Seeding (`cmd/benchseed --tiers 100k,1m`)

| Table | Shape | Rows Seeded | Seed Duration |
|---|---|---:|---:|
| `bench_events_100k` | `BIGINT` PK + `(status, id)` + `(tenant_id, id)` | `100,000` | `1.618s` |
| `bench_events_1m` | `BIGINT` PK + `(status, id)` + `(tenant_id, id)` | `1,000,000` | `13.492s` |
| `bench_wide_cols` | `251` columns (`id` + `250` `INT`/`TEXT`/`VARCHAR(16)` mix) | `500` | `570ms` |
| `bench_large_cells` | `MEDIUMTEXT` (`65,536 B`) + `MEDIUMBLOB` (`65,536 B`) per row | `120` | `612ms` |
| `bench_keyless_10k` | No PK / no unique key (`category`, `val`, `note`) | `10,000` | `293ms` |

## Query Latency, Payload Size, and `EXPLAIN` Plans (`cmd/benchrun`)

Go heap allocation measured via `runtime.ReadMemStats` after running all 8 scenarios: **`3.11 MiB`**. Zero automatic `SELECT COUNT(*)` queries executed (`row_count_exact: false` across all scenarios).

| Scenario | Table | Strategy | Cold (ms) | Warm p50 (ms) | Warm p95 (ms) | Rows | Payload (B) | Cap Hit | EXPLAIN (`type` / `key` / `rows` / `Extra`) |
|---|---|---|---:|---:|---:|---:|---:|---|---|
| `100k_indexed_first_page` | `bench_events_100k` | `keyset` | `4.10` | `0.87` | `1.12` | `100` | `24,574` | `false` | `index` / `PRIMARY` / `~101` |
| `100k_indexed_deep_keyset` | `bench_events_100k` | `keyset` | `4.20` | `0.89` | `1.12` | `100` | `25,346` | `false` | `range` / `PRIMARY` / `~9540` (`Using where`) |
| `1m_indexed_first_page` | `bench_events_1m` | `keyset` | `4.06` | `0.81` | `1.07` | `100` | `24,574` | `false` | `index` / `PRIMARY` / `~101` |
| `1m_indexed_deep_keyset` | `bench_events_1m` | `keyset` | `3.97` | `0.88` | `1.13` | `100` | `25,387` | `false` | `range` / `PRIMARY` / `~104644` (`Using where`) |
| `1m_filtered_indexed_sort` | `bench_events_1m` | `keyset` | `17.33` | `1.23` | `1.60` | `100` | `24,491` | `false` | `ref` / `idx_status_id` / `~498057` |
| `10k_keyless_offset_fallback` | `bench_keyless_10k` | `offset` | `4.32` | `0.75` | `1.03` | `100` | `17,744` | `false` | `ALL` / `(none)` / `~10159` |
| `wide_250_cols` | `bench_wide_cols` | `keyset` | `9.77` | `4.74` | `5.20` | `100` | `975,692` | `false` | `index` / `PRIMARY` / `~101` |
| `large_cells_64k_stress` | `bench_large_cells` | `keyset` | `6.37` | `2.66` | `3.21` | `100` | `976,584` | `false` | `index` / `PRIMARY` / `~101` |

## Key Observations

- **Constant-time deep pagination at 1M rows:** Deep keyset seek at ~950k (`1m_indexed_deep_keyset`) recorded `0.88 ms` warm p50 / `1.13 ms` warm p95 vs `0.81 ms` p50 / `1.07 ms` p95 on page 1, using an index range scan (`PRIMARY`) rather than offset scanning.
- **SQL-level LOB preview truncation:** In `large_cells_64k_stress` (where 100 raw rows contain `100 × 128 KiB ≈ 12.8 MiB` of `MEDIUMTEXT` + `MEDIUMBLOB`), preview expressions bounded the browse payload to `976,584 B` (`< 1 MiB`) with `2.66 ms` p50 / `3.21 ms` p95 latency, deferring full-cell reads to `/api/v1/connections/:id/browse/cell`.
- **Wide-column responsiveness:** Browsing `100` rows across `251` columns returned in `4.74 ms` p50 / `5.20 ms` p95 (`975,692 B`), while column virtualization in `TableDataGrid.tsx` limits DOM cells rendered at once.
