// Command benchrun executes Phase 3 table-browsing benchmarks against disposable MySQL/MariaDB
// through the real internal/browse.Service engine and records cold/warm p50/p95, payload sizes,
// memory footprint, and EXPLAIN plans.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

type scenarioResult struct {
	Name          string              `json:"name"`
	Table         string              `json:"table"`
	Strategy      string              `json:"strategy"`
	ColdMS        float64             `json:"cold_ms"`
	WarmP50MS     float64             `json:"warm_p50_ms"`
	WarmP95MS     float64             `json:"warm_p95_ms"`
	RowsReturned  int                 `json:"rows_returned"`
	PayloadBytes  int64               `json:"payload_bytes"`
	Truncated     bool                `json:"payload_truncated"`
	RowCountExact bool                `json:"row_count_exact"`
	Explain       []browse.ExplainRow `json:"explain"`
}

type benchmarkReport struct {
	Timestamp     string           `json:"timestamp"`
	Dialect       string           `json:"dialect"`
	ServerVersion string           `json:"server_version"`
	HostPort      string           `json:"host_port"`
	Iterations    int              `json:"iterations"`
	GoVersion     string           `json:"go_version"`
	HeapAllocMB   float64          `json:"heap_alloc_mb"`
	Scenarios     []scenarioResult `json:"scenarios"`
}

func main() {
	var (
		host       = flag.String("host", "127.0.0.1", "Target DB host")
		port       = flag.Int("port", 13306, "Target DB port")
		dialect    = flag.String("dialect", "mysql", "Target DB dialect (mysql or mariadb)")
		user       = flag.String("user", "dbm_viewer", "Least-privilege DB viewer username")
		password   = flag.String("password", "dev-only-viewer-pass", "DB viewer password")
		database   = flag.String("database", "dbmanager_sandbox", "Database schema")
		iterations = flag.Int("iterations", 30, "Warm iterations per scenario")
		outJSON    = flag.String("out-json", "", "Optional output JSON path")
		outMD      = flag.String("out-md", "", "Optional output Markdown summary path")
	)
	flag.Parse()

	tmpDir, err := os.MkdirTemp("", "dbm-bench-*")
	if err != nil {
		log.Fatalf("mkdtemp: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	store, err := storage.Open(ctx, tmpDir)
	if err != nil {
		log.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()

	repo := storage.NewRepository(store)
	now := time.Now().UTC()
	actor := storage.User{
		ID:           "bench-admin",
		Username:     "benchadmin",
		DisplayName:  "Bench Admin",
		Role:         storage.RoleAdmin,
		PasswordHash: "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.CreateUser(ctx, actor); err != nil {
		log.Fatalf("CreateUser: %v", err)
	}

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowLoopback: true,
		AllowedCIDRs:  []string{"127.0.0.1/32"},
		AllowedPorts:  []int{*port},
	})
	if err != nil {
		log.Fatalf("NewNetworkPolicy: %v", err)
	}

	masterKey := []byte("0123456789abcdef0123456789abcdef")
	connSvc, err := connections.NewService(connections.ServiceOptions{
		Repo:      repo,
		NetPolicy: netPol,
		MasterKey: masterKey,
		DataDir:   tmpDir,
	})
	if err != nil {
		log.Fatalf("connections.NewService: %v", err)
	}

	poolReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPol,
		MaxPerProfile: 4,
		MaxGlobal:     8,
		IdleTTL:       5 * time.Minute,
	})
	defer poolReg.CloseAll()

	prof, err := connSvc.Create(ctx, actor, connections.CreateInput{
		Name:            "bench-target",
		Dialect:         *dialect,
		Host:            *host,
		Port:            *port,
		DefaultDatabase: *database,
		TLSMode:         "preferred",
		Username:        *user,
		Password:        *password,
		ReadOnly:        true,
	})
	if err != nil {
		log.Fatalf("Create profile: %v", err)
	}

	diag, err := poolReg.Diagnose(ctx, actor, prof.ID)
	if err != nil {
		log.Fatalf("Diagnose: %v", err)
	}

	schemaSvc := schema.NewService(poolReg, 60*time.Second, nil)
	signer, err := browse.NewCursorSigner(masterKey, nil)
	if err != nil {
		log.Fatalf("NewCursorSigner: %v", err)
	}
	browseSvc := browse.NewService(schemaSvc, poolReg, signer, browse.ServiceConfig{
		DefaultPageSize:    100,
		MaxPageSize:        1000,
		MaxPayloadBytes:    4 << 20,
		CellPreviewBytes:   4096,
		MaxCellDetailBytes: 1 << 20,
		MaxOffset:          10000,
		BrowseTimeout:      10 * time.Second,
		CountTimeout:       5 * time.Second,
	})

	// Precompute a deep cursor on 100k (~95,000) and 1M (~950,000) cleanly via BrowsePage + plan hashes.
	deep100kCursor, err := makeDeepCursor(ctx, browseSvc, schemaSvc, signer, actor, prof.ID, *database, "bench_events_100k", "95000", 95000)
	if err != nil {
		log.Fatalf("makeDeepCursor 100k: %v", err)
	}
	deep1mCursor, err := makeDeepCursor(ctx, browseSvc, schemaSvc, signer, actor, prof.ID, *database, "bench_events_1m", "950000", 950000)
	if err != nil {
		log.Fatalf("makeDeepCursor 1m: %v", err)
	}

	specs := []struct {
		name string
		req  browse.PageRequest
	}{
		{
			name: "100k_indexed_first_page",
			req:  browse.PageRequest{Schema: *database, Table: "bench_events_100k", PageSize: 100},
		},
		{
			name: "100k_indexed_deep_keyset",
			req:  browse.PageRequest{Schema: *database, Table: "bench_events_100k", PageSize: 100, Cursor: deep100kCursor, Direction: browse.DirectionNext},
		},
		{
			name: "1m_indexed_first_page",
			req:  browse.PageRequest{Schema: *database, Table: "bench_events_1m", PageSize: 100},
		},
		{
			name: "1m_indexed_deep_keyset",
			req:  browse.PageRequest{Schema: *database, Table: "bench_events_1m", PageSize: 100, Cursor: deep1mCursor, Direction: browse.DirectionNext},
		},
		{
			name: "1m_filtered_indexed_sort",
			req: browse.PageRequest{
				Schema:   *database,
				Table:    "bench_events_1m",
				PageSize: 100,
				Sort:     []browse.SortSpec{{Column: "status", Direction: "asc"}, {Column: "id", Direction: "asc"}},
				Filters:  []browse.FilterCondition{{Column: "status", Operator: "eq", Value: "paid"}},
			},
		},
		{
			name: "10k_keyless_offset_fallback",
			req:  browse.PageRequest{Schema: *database, Table: "bench_keyless_10k", PageSize: 100},
		},
		{
			name: "wide_250_cols",
			req:  browse.PageRequest{Schema: *database, Table: "bench_wide_cols", PageSize: 100},
		},
		{
			name: "large_cells_64k_stress",
			req:  browse.PageRequest{Schema: *database, Table: "bench_large_cells", PageSize: 100},
		},
	}

	results := make([]scenarioResult, 0, len(specs))
	for _, sc := range specs {
		// Cold run (evict schema cache to include cold metadata read once, then measure warm).
		schemaSvc.InvalidateConnection(prof.ID)
		coldStart := time.Now()
		firstResp, err := browseSvc.BrowsePage(ctx, actor, prof.ID, sc.req)
		coldDur := float64(time.Since(coldStart).Microseconds()) / 1000.0
		if err != nil {
			log.Fatalf("scenario %s cold run failed: %v", sc.name, err)
		}
		if firstResp.RowCountExact {
			log.Fatalf("scenario %s unexpectedly returned RowCountExact=true", sc.name)
		}

		// Warm runs
		durs := make([]float64, 0, *iterations)
		var lastResp browse.PageResponse
		for i := 0; i < *iterations; i++ {
			t0 := time.Now()
			resp, err := browseSvc.BrowsePage(ctx, actor, prof.ID, sc.req)
			dur := float64(time.Since(t0).Microseconds()) / 1000.0
			if err != nil {
				log.Fatalf("scenario %s warm iter %d failed: %v", sc.name, i, err)
			}
			durs = append(durs, dur)
			lastResp = resp
		}

		explainRows, err := browseSvc.ExplainPage(ctx, actor, prof.ID, sc.req)
		if err != nil {
			log.Fatalf("scenario %s explain failed: %v", sc.name, err)
		}

		slices.Sort(durs)
		p50 := percentile(durs, 0.50)
		p95 := percentile(durs, 0.95)

		results = append(results, scenarioResult{
			Name:          sc.name,
			Table:         sc.req.Table,
			Strategy:      lastResp.Pagination.Strategy,
			ColdMS:        round2(coldDur),
			WarmP50MS:     round2(p50),
			WarmP95MS:     round2(p95),
			RowsReturned:  len(lastResp.Rows),
			PayloadBytes:  lastResp.PayloadBytes,
			Truncated:     lastResp.PayloadTruncated,
			RowCountExact: lastResp.RowCountExact,
			Explain:       explainRows,
		})
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	report := benchmarkReport{
		Timestamp:     time.Now().UTC().Format(time.RFC3339),
		Dialect:       string(diag.Dialect),
		ServerVersion: diag.Version,
		HostPort:      fmt.Sprintf("%s:%d", *host, *port),
		Iterations:    *iterations,
		GoVersion:     runtime.Version(),
		HeapAllocMB:   round2(float64(ms.HeapAlloc) / (1024 * 1024)),
		Scenarios:     results,
	}

	if *outJSON != "" {
		if err := os.MkdirAll(filepath.Dir(*outJSON), 0o755); err != nil {
			log.Fatalf("mkdir json dir: %v", err)
		}
		raw, _ := json.MarshalIndent(report, "", "  ")
		if err := os.WriteFile(*outJSON, raw, 0o644); err != nil {
			log.Fatalf("write json: %v", err)
		}
	}

	md := renderMarkdown(report)
	if *outMD != "" {
		if err := os.MkdirAll(filepath.Dir(*outMD), 0o755); err != nil {
			log.Fatalf("mkdir md dir: %v", err)
		}
		if err := os.WriteFile(*outMD, []byte(md), 0o644); err != nil {
			log.Fatalf("write md: %v", err)
		}
	}
	fmt.Println(md)
}

func makeDeepCursor(
	ctx context.Context,
	svc *browse.Service,
	schemaSvc *schema.Service,
	signer *browse.CursorSigner,
	actor storage.User,
	connID string,
	schemaName string,
	tableName string,
	startID string,
	offset int64,
) (string, error) {
	probe, err := svc.BrowsePage(ctx, actor, connID, browse.PageRequest{
		Schema:   schemaName,
		Table:    tableName,
		PageSize: 1,
	})
	if err != nil {
		return "", err
	}
	if probe.Pagination.NextCursor == "" {
		return "", fmt.Errorf("expected next cursor for %s.%s", schemaName, tableName)
	}
	meta, _, err := schemaSvc.GetTableMetadata(ctx, actor, connID, schemaName, tableName, false)
	if err != nil {
		return "", err
	}
	plan, err := browse.BuildBrowsePlan(meta, nil)
	if err != nil {
		return "", err
	}
	_, _, filterHash, err := browse.BuildWhereClause(meta, nil)
	if err != nil {
		return "", err
	}
	tok, err := signer.DecodeAndVerify(probe.Pagination.NextCursor, actor.ID, connID, schemaName, tableName, plan.SortHash, filterHash)
	if err != nil {
		return "", fmt.Errorf("verify probe cursor: %w", err)
	}
	tok.Values = []string{startID}
	tok.Offset = offset
	return signer.Encode(tok)
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100.0
}

func renderMarkdown(rep benchmarkReport) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("## %s (%s) — %s\n\n", strings.ToUpper(rep.Dialect), rep.ServerVersion, rep.HostPort))
	sb.WriteString(fmt.Sprintf("- Timestamp: `%s` | Warm iterations: `%d` | Go heap after run: `%.2f MiB`\n\n",
		rep.Timestamp, rep.Iterations, rep.HeapAllocMB))
	sb.WriteString("| Scenario | Table | Strategy | Cold (ms) | Warm p50 (ms) | Warm p95 (ms) | Rows | Payload (B) | Cap Hit | Exact Count | EXPLAIN (type / key / rows) |\n")
	sb.WriteString("|---|---|---|---:|---:|---:|---:|---:|---|---|---|\n")
	for _, sc := range rep.Scenarios {
		expSummary := "—"
		if len(sc.Explain) > 0 {
			e := sc.Explain[0]
			k := e.Key
			if k == "" {
				k = "(none)"
			}
			expSummary = fmt.Sprintf("`%s` / `%s` / ~%d", e.Type, k, e.Rows)
		}
		sb.WriteString(fmt.Sprintf("| `%s` | `%s` | `%s` | %.2f | %.2f | %.2f | %d | %d | %t | %t | %s |\n",
			sc.Name, sc.Table, sc.Strategy, sc.ColdMS, sc.WarmP50MS, sc.WarmP95MS,
			sc.RowsReturned, sc.PayloadBytes, sc.Truncated, sc.RowCountExact, expSummary))
	}
	return sb.String()
}
