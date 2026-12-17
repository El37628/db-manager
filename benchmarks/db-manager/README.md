# DB Manager workloads

The Phase 7 gate seeds deterministic InnoDB fixtures and records system information, server versions and raw percentile samples. The Go harness measures first-page, deep-keyset, filtered, wide-table, large-cell and keyless scenarios at the service boundary. It verifies bounded rows and the absence of automatic exact counts.

The HTTP harness runs first pages with 1, 5 and 10 workers, then filtering, large cells, and equivalent bounded raw SQL at each selected depth. It measures the time from queue request to completed export, reads the attachment in 64 KiB chunks, and checks that a 1,000-row CSV import committed. Its recovery check cancels a reservation and executes a fresh query. The Chromium fixture records virtual-grid scroll frame intervals and heap before and after scrolling. It verifies focus through navigation and that leaving the SQL workspace clears an active query. A concurrent five-worker soak records process RSS, CPU time, thread and file-descriptor samples.

Run `scripts/phase7-gate.sh`. Set `PHASE7_ARTIFACT_DIR` to a private output directory. Defaults are 30 iterations, a 60-second soak and 100k, 1M, and 10M tiers. The optional 100M dataset requires a longer seed run and sufficient disposable disk space. The separate [client comparison](../comparators/README.md) measures HTTP completion under identical result semantics.
