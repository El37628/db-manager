package integration

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

func TestPhase3LiveMySQLAndMariaDBBrowse(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") != "1" {
		t.Skip("set DB_INTEGRATION=1 to run live MySQL/MariaDB integration tests")
	}

	mysqlPort := envPort("TEST_MYSQL_PORT", 13306)
	mariaPort := envPort("TEST_MARIADB_PORT", 13307)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	dataDir := t.TempDir()
	store, err := storage.Open(ctx, dataDir)
	if err != nil {
		t.Fatalf("storage.Open failed: %v", err)
	}
	defer store.Close()

	repo := storage.NewRepository(store)
	now := time.Now().UTC()
	admin := storage.User{
		ID:           "admin-p3",
		Username:     "adminp3",
		DisplayName:  "Admin P3",
		Role:         storage.RoleAdmin,
		PasswordHash: "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.CreateUser(ctx, admin); err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowLoopback: true,
		AllowedPorts:  []int{mysqlPort, mariaPort},
	})
	if err != nil {
		t.Fatalf("NewNetworkPolicy failed: %v", err)
	}

	masterKey := []byte("0123456789abcdef0123456789abcdef")
	connSvc, err := connections.NewService(connections.ServiceOptions{
		Repo:      repo,
		NetPolicy: netPol,
		MasterKey: masterKey,
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("connections.NewService failed: %v", err)
	}

	poolReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPol,
		MaxPerProfile: 3,
		MaxGlobal:     6,
		IdleTTL:       2 * time.Minute,
	})
	defer poolReg.CloseAll()

	schemaSvc := schema.NewService(poolReg, time.Minute, nil)
	signer, err := browse.NewCursorSigner(masterKey, nil)
	if err != nil {
		t.Fatalf("NewCursorSigner failed: %v", err)
	}
	browseSvc := browse.NewService(schemaSvc, poolReg, signer, browse.ServiceConfig{
		DefaultPageSize:    100,
		MaxPageSize:        1000,
		MaxPayloadBytes:    4 << 20,
		CellPreviewBytes:   4096,
		MaxCellDetailBytes: 1 << 20,
		MaxOffset:          5, // Low offset limit to test ErrResultLimit cleanly against keyless_events (12 rows).
		BrowseTimeout:      10 * time.Second,
		CountTimeout:       5 * time.Second,
	})

	mysqlProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "p3-mysql",
		Dialect:         "mysql",
		Host:            "127.0.0.1",
		Port:            mysqlPort,
		DefaultDatabase: "dbmanager_sandbox",
		TLSMode:         "preferred",
		Username:        "dbm_viewer",
		Password:        "dev-only-viewer-pass",
		ReadOnly:        true,
	})
	if err != nil {
		t.Fatalf("create mysql profile failed: %v", err)
	}

	mariaProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "p3-mariadb",
		Dialect:         "mariadb",
		Host:            "127.0.0.1",
		Port:            mariaPort,
		DefaultDatabase: "dbmanager_sandbox",
		TLSMode:         "preferred",
		Username:        "dbm_viewer",
		Password:        "dev-only-viewer-pass",
		ReadOnly:        true,
	})
	if err != nil {
		t.Fatalf("create mariadb profile failed: %v", err)
	}

	for _, tc := range []struct {
		label string
		id    string
	}{
		{"mysql", mysqlProf.ID},
		{"mariadb", mariaProf.ID},
	} {
		// 1. Composite PK forward & backward keyset pagination on order_items (8 rows, pageSize=3).
		p1, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:   "dbmanager_sandbox",
			Table:    "order_items",
			PageSize: 3,
		})
		if err != nil {
			t.Fatalf("%s order_items p1 failed: %v", tc.label, err)
		}
		if p1.RowCountExact || p1.Pagination.Strategy != browse.StrategyKeyset || len(p1.Rows) != 3 || !p1.Pagination.HasNext || p1.Pagination.HasPrev {
			t.Fatalf("%s unexpected p1 metadata: %+v len=%d", tc.label, p1.Pagination, len(p1.Rows))
		}

		p2, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:    "dbmanager_sandbox",
			Table:     "order_items",
			PageSize:  3,
			Cursor:    p1.Pagination.NextCursor,
			Direction: browse.DirectionNext,
		})
		if err != nil {
			t.Fatalf("%s order_items p2 failed: %v", tc.label, err)
		}
		if len(p2.Rows) != 3 || !p2.Pagination.HasNext || !p2.Pagination.HasPrev {
			t.Fatalf("%s unexpected p2 state: rows=%d %+v", tc.label, len(p2.Rows), p2.Pagination)
		}
		// Ensure page 2 has no overlap with page 1.
		p1LastKey := p1.Rows[2].RowKey["order_id"] + ":" + p1.Rows[2].RowKey["line_no"]
		p2FirstKey := p2.Rows[0].RowKey["order_id"] + ":" + p2.Rows[0].RowKey["line_no"]
		if p1LastKey == p2FirstKey {
			t.Fatalf("%s duplicate boundary key %s across page 1 and 2", tc.label, p1LastKey)
		}

		// Go backward cleanly from page 2 back to page 1.
		backToP1, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:    "dbmanager_sandbox",
			Table:     "order_items",
			PageSize:  3,
			Cursor:    p2.Pagination.PrevCursor,
			Direction: browse.DirectionPrev,
		})
		if err != nil {
			t.Fatalf("%s order_items prev back to p1 failed: %v", tc.label, err)
		}
		if backToP1.Pagination.HasPrev || len(backToP1.Rows) != 3 || backToP1.Rows[0].RowKey["order_id"] != p1.Rows[0].RowKey["order_id"] {
			t.Fatalf("%s backward navigation mismatch: got first row %+v want %+v", tc.label, backToP1.Rows[0].RowKey, p1.Rows[0].RowKey)
		}

		// Cursor tampering rejected.
		if _, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:    "dbmanager_sandbox",
			Table:     "order_items",
			PageSize:  3,
			Cursor:    p1.Pagination.NextCursor + "x",
			Direction: browse.DirectionNext,
		}); !errors.Is(err, browse.ErrInvalidCursor) {
			t.Fatalf("%s tampered cursor got %v, want ErrInvalidCursor", tc.label, err)
		}

		// Duplicate sort values (orders.customer_id has duplicates) + descending order remain keyset deterministic.
		dupDesc, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:   "dbmanager_sandbox",
			Table:    "orders",
			PageSize: 2,
			Sort:     []browse.SortSpec{{Column: "customer_id", Direction: "desc"}},
		})
		if err != nil || dupDesc.Pagination.Strategy != browse.StrategyKeyset || len(dupDesc.Rows) != 2 {
			t.Fatalf("%s orders duplicate DESC failed: err=%v %+v", tc.label, err, dupDesc.Pagination)
		}

		// 2. Lossless types + large-cell preview + lazy FetchCell on edge_data_types.
		edgePage, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:   "dbmanager_sandbox",
			Table:    "edge_data_types",
			PageSize: 10,
		})
		if err != nil {
			t.Fatalf("%s edge_data_types browse failed: %v", tc.label, err)
		}
		if len(edgePage.Rows) != 4 {
			t.Fatalf("%s expected 4 rows in edge_data_types, got %d", tc.label, len(edgePage.Rows))
		}
		row1 := edgePage.Rows[0]
		// Cols: 0=id, 1=u64_val, 2=amount, 3=nullable_note, 4=empty_text, 5=json_doc, 6=bin_payload, 7=large_text, 8=café label
		if row1.Cells[1].Text != "18446744073709551615" {
			t.Fatalf("%s uint64 max precision lost: got %q", tc.label, row1.Cells[1].Text)
		}
		if row1.Cells[2].Text != "9876543210123456.78901234" {
			t.Fatalf("%s DECIMAL(24,8) precision lost: got %q", tc.label, row1.Cells[2].Text)
		}
		if !row1.Cells[3].IsNull {
			t.Fatalf("%s expected NULL nullable_note on row1, got %+v", tc.label, row1.Cells[3])
		}
		if row1.Cells[4].IsNull || row1.Cells[4].Text != "" {
			t.Fatalf("%s expected empty non-NULL string on row1, got %+v", tc.label, row1.Cells[4])
		}
		if !row1.Cells[6].IsBinary || len(row1.Cells[6].BinaryBase64) == 0 {
			t.Fatalf("%s expected binary payload on row1, got %+v", tc.label, row1.Cells[6])
		}
		decBin, err := base64.StdEncoding.DecodeString(row1.Cells[6].BinaryBase64)
		if err != nil || len(decBin) != 7 || decBin[0] != 0xDE {
			t.Fatalf("%s unexpected binary decode: %x err=%v", tc.label, decBin, err)
		}
		if !row1.Cells[7].Truncated || row1.Cells[7].ByteLength != 6000 || len(row1.Cells[7].Text) != 4096 {
			t.Fatalf("%s expected 4096-byte preview of 6000-byte cell, got truncated=%t byteLen=%d textLen=%d",
				tc.label, row1.Cells[7].Truncated, row1.Cells[7].ByteLength, len(row1.Cells[7].Text))
		}

		// Lazy FetchCell returns full 6000 bytes cleanly.
		fullCell, err := browseSvc.FetchCell(ctx, admin, tc.id, browse.CellRequest{
			Schema: "dbmanager_sandbox",
			Table:  "edge_data_types",
			Column: "large_text",
			RowKey: row1.RowKey,
		})
		if err != nil || fullCell.Cell.Truncated || len(fullCell.Cell.Text) != 6000 {
			t.Fatalf("%s FetchCell failed: cell=%+v err=%v", tc.label, fullCell.Cell, err)
		}

		// Filter escaping %, _, and ! cleanly on edge_data_types.
		pctFiltered, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema: "dbmanager_sandbox",
			Table:  "edge_data_types",
			Filters: []browse.FilterCondition{
				{Column: "nullable_note", Operator: "contains", Value: "100% ready_"},
			},
		})
		if err != nil || len(pctFiltered.Rows) != 1 || pctFiltered.Rows[0].Cells[0].Text != "2" {
			t.Fatalf("%s LIKE escaping filter got %d rows err=%v", tc.label, len(pctFiltered.Rows), err)
		}

		// Non-ASCII identifier spaced table browse works cleanly.
		oddPage, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema: "dbmanager_sandbox",
			Table:  "audit log 2026",
		})
		if err != nil || len(oddPage.Rows) < 2 {
			t.Fatalf("%s audit log 2026 browse failed: rows=%d err=%v", tc.label, len(oddPage.Rows), err)
		}

		// Nullable column sort & keyless table fall back to bounded offset + enforce MaxOffset (5).
		nullSortPage, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema: "dbmanager_sandbox",
			Table:  "edge_data_types",
			Sort:   []browse.SortSpec{{Column: "nullable_note", Direction: "asc"}},
		})
		if err != nil || nullSortPage.Pagination.Strategy != browse.StrategyOffset || !strings.Contains(nullSortPage.Pagination.Warning, "nullable") {
			t.Fatalf("%s nullable sort fallback unexpected: %+v err=%v", tc.label, nullSortPage.Pagination, err)
		}

		kl1, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:   "dbmanager_sandbox",
			Table:    "keyless_events",
			PageSize: 4,
		})
		if err != nil || kl1.Pagination.Strategy != browse.StrategyOffset || len(kl1.Rows) != 4 || !kl1.Pagination.HasNext {
			t.Fatalf("%s keyless p1 unexpected: %+v err=%v", tc.label, kl1.Pagination, err)
		}
		kl2, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:    "dbmanager_sandbox",
			Table:     "keyless_events",
			PageSize:  4,
			Cursor:    kl1.Pagination.NextCursor,
			Direction: browse.DirectionNext,
		})
		if err != nil || len(kl2.Rows) != 4 {
			t.Fatalf("%s keyless p2 failed: err=%v", tc.label, err)
		}
		// Page 3 would start at offset 8 > MaxOffset(5) -> HasNext=false on p2 and explicit >MaxOffset returns ErrResultLimit.
		if kl2.Pagination.HasNext {
			t.Fatalf("%s expected HasNext=false when next offset (8) > MaxOffset (5)", tc.label)
		}
		klMeta, _, err := schemaSvc.GetTableMetadata(ctx, admin, tc.id, "dbmanager_sandbox", "keyless_events", false)
		if err != nil {
			t.Fatalf("%s GetTableMetadata keyless failed: %v", tc.label, err)
		}
		klPlan, err := browse.BuildBrowsePlan(klMeta, nil)
		if err != nil {
			t.Fatalf("%s BuildBrowsePlan keyless failed: %v", tc.label, err)
		}
		_, _, klFH, err := browse.BuildWhereClause(klMeta, nil)
		if err != nil {
			t.Fatalf("%s BuildWhereClause keyless failed: %v", tc.label, err)
		}
		overTok, err := signer.DecodeAndVerify(kl1.Pagination.NextCursor, admin.ID, tc.id, "dbmanager_sandbox", "keyless_events", klPlan.SortHash, klFH)
		if err != nil {
			t.Fatalf("%s decode kl1 cursor failed: %v", tc.label, err)
		}
		overTok.Offset = 8
		overCursor, err := signer.Encode(overTok)
		if err != nil {
			t.Fatalf("%s encode over-offset cursor failed: %v", tc.label, err)
		}
		if _, err := browseSvc.BrowsePage(ctx, admin, tc.id, browse.PageRequest{
			Schema:    "dbmanager_sandbox",
			Table:     "keyless_events",
			PageSize:  4,
			Cursor:    overCursor,
			Direction: browse.DirectionNext,
		}); err == nil {
			t.Fatalf("%s expected ErrResultLimit when offset > MaxOffset", tc.label)
		} else if domErr, ok := database.AsDomainError(err); !ok || domErr.Code != database.ErrResultLimit {
			t.Fatalf("%s over-offset got %v, want DomainError(result_limit)", tc.label, err)
		}

		// Keyless FetchCell returns ErrCellLookupUnsupported.
		if _, err := browseSvc.FetchCell(ctx, admin, tc.id, browse.CellRequest{
			Schema: "dbmanager_sandbox",
			Table:  "keyless_events",
			Column: "payload",
			RowKey: map[string]string{"event_code": "EVT-01"},
		}); !errors.Is(err, browse.ErrCellLookupUnsupported) {
			t.Fatalf("%s keyless FetchCell got %v, want ErrCellLookupUnsupported", tc.label, err)
		}

		// Opt-in CountRows exact vs estimated.
		estCount, err := browseSvc.CountRows(ctx, admin, tc.id, browse.CountRequest{
			Schema: "dbmanager_sandbox",
			Table:  "order_items",
			Mode:   "estimated",
		})
		if err != nil || estCount.Exact {
			t.Fatalf("%s estimated count unexpected: %+v err=%v", tc.label, estCount, err)
		}
		exactCount, err := browseSvc.CountRows(ctx, admin, tc.id, browse.CountRequest{
			Schema: "dbmanager_sandbox",
			Table:  "order_items",
			Mode:   "exact",
		})
		if err != nil || !exactCount.Exact || exactCount.Count == nil || *exactCount.Count != 8 {
			t.Fatalf("%s exact count got %+v err=%v, want 8", tc.label, exactCount, err)
		}
	}

	// Restricted DB identity check: allowed on customers, denied on orders.
	restrictedProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "p3-restricted",
		Dialect:         "mysql",
		Host:            "127.0.0.1",
		Port:            mysqlPort,
		DefaultDatabase: "dbmanager_sandbox",
		TLSMode:         "preferred",
		Username:        "dbm_restricted",
		Password:        "dev-only-restricted-pass",
		ReadOnly:        true,
	})
	if err != nil {
		t.Fatalf("create restricted profile failed: %v", err)
	}
	if custPage, err := browseSvc.BrowsePage(ctx, admin, restrictedProf.ID, browse.PageRequest{
		Schema: "dbmanager_sandbox",
		Table:  "customers",
	}); err != nil || len(custPage.Rows) == 0 {
		t.Fatalf("dbm_restricted customers browse failed: rows=%d err=%v", len(custPage.Rows), err)
	}
	if _, err := browseSvc.BrowsePage(ctx, admin, restrictedProf.ID, browse.PageRequest{
		Schema: "dbmanager_sandbox",
		Table:  "orders",
	}); err == nil {
		t.Fatal("expected dbm_restricted orders browse to fail")
	} else if domErr, ok := database.AsDomainError(err); !ok || (domErr.Code != database.ErrPermissionDenied && domErr.Code != database.ErrConnectionUnavailable) {
		t.Fatalf("unexpected restricted orders error: %v", err)
	}
}
