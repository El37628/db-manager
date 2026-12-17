package integration

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/httpapi"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/query"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

func TestPhase4LiveMySQLAndMariaDBQueryWorkspace(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") != "1" {
		t.Skip("set DB_INTEGRATION=1 to run live MySQL/MariaDB integration tests")
	}

	mysqlPort := envPort("TEST_MYSQL_PORT", 13306)
	mariaPort := envPort("TEST_MARIADB_PORT", 13307)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	dataDir := t.TempDir()
	store, err := storage.Open(ctx, dataDir)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()

	repo := storage.NewRepository(store)
	auditRec := audit.NewRecorder(repo, nil)
	now := time.Now().UTC()
	pwHash, err := auth.HashPassword("phase4-strong-pass-99")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	admin := storage.User{
		ID:           "admin-p4",
		Username:     "adminp4",
		DisplayName:  "Admin P4",
		Role:         storage.RoleAdmin,
		PasswordHash: pwHash,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.CreateUser(ctx, admin); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowLoopback: true,
		AllowedPorts:  []int{mysqlPort, mariaPort},
	})
	if err != nil {
		t.Fatalf("NewNetworkPolicy: %v", err)
	}

	masterKey := []byte("0123456789abcdef0123456789abcdef")
	connSvc, err := connections.NewService(connections.ServiceOptions{
		Repo:      repo,
		NetPolicy: netPol,
		MasterKey: masterKey,
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("connections.NewService: %v", err)
	}

	poolReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPol,
		MaxPerProfile: 4,
		MaxGlobal:     8,
		IdleTTL:       2 * time.Minute,
	})
	defer poolReg.CloseAll()

	schemaSvc := schema.NewService(poolReg, time.Minute, nil)
	qSvc := query.NewService(connSvc, poolReg, schemaSvc, auditRec, query.ServiceConfig{
		DefaultTimeout:      5 * time.Second,
		MaxTimeout:          15 * time.Second,
		DefaultMaxRows:      50,
		MaxRows:             5,
		MaxBytes:            4096,
		MaxColumns:          4,
		CellPreviewBytes:    128,
		MaxSQLBytes:         16384,
		MaxActiveGlobal:     8,
		MaxActivePerProfile: 4,
		MaxActivePerUser:    2,
		MaxQueued:           6,
		AttachTTL:           15 * time.Second,
		AllowServerKill:     true,
	})
	defer qSvc.Close()

	mysqlProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "p4-mysql",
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
		t.Fatalf("create mysql profile: %v", err)
	}

	mariaProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "p4-mariadb",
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
		t.Fatalf("create mariadb profile: %v", err)
	}

	targets := []struct {
		name    string
		id      string
		dialect string
		port    int
	}{
		{"MySQL 8.4", mysqlProf.ID, "mysql", mysqlPort},
		{"MariaDB 11.4", mariaProf.ID, "mariadb", mariaPort},
	}

	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			// 1. CTE + JOIN + duplicate column names + lossless types + invalid UTF-8 binary fallback.
			meta, rows, term := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: `WITH paid_orders AS (SELECT id, customer_id, total_cents FROM orders WHERE status = 'paid')
				      SELECT p.id, p.id, e.u64_val, UNHEX('FFFE80') AS raw_bad_utf8
				      FROM paid_orders p
				      CROSS JOIN edge_data_types e
				      WHERE e.id = 1
				      ORDER BY p.id ASC`,
				Schema: "dbmanager_sandbox",
			})
			if term.Status != query.StatusCompleted {
				t.Fatalf("CTE status = %s (%s)", term.Status, term.ErrorMessage)
			}
			if len(meta.Columns) != 4 || meta.Columns[0].Name != "id" || meta.Columns[1].Name != "id" {
				t.Fatalf("expected 4 columns with duplicate 'id' intact, got %+v", meta.Columns)
			}
			if len(rows) != 2 || rows[0][2].Text != "18446744073709551615" || !rows[0][3].IsBinary {
				t.Fatalf("lossless uint64 / invalid-UTF8 check failed: %+v", rows)
			}

			// 2. Empty result set returns column metadata cleanly, and '' vs NULL stays distinct.
			metaEmpty, rowsEmpty, termEmpty := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: "SELECT id, status FROM orders WHERE id = 999999",
			})
			if termEmpty.Status != query.StatusCompleted || len(metaEmpty.Columns) != 2 || len(rowsEmpty) != 0 {
				t.Fatalf("empty query unexpected: meta=%+v rows=%d term=%+v", metaEmpty, len(rowsEmpty), termEmpty)
			}
			_, nullVsEmptyRows, termNullEmpty := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: "SELECT '' AS empty_str, NULL AS null_col",
			})
			if termNullEmpty.Status != query.StatusCompleted || len(nullVsEmptyRows) != 1 || nullVsEmptyRows[0][0].IsNull || nullVsEmptyRows[0][0].Text != "" || !nullVsEmptyRows[0][1].IsNull {
				t.Fatalf("expected distinct non-NULL empty string vs SQL NULL, got %+v", nullVsEmptyRows)
			}

			// 3. Large text preview cap + MaxRows cap.
			_, truncRows, termTrunc := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: "SELECT id, large_text FROM edge_data_types ORDER BY id ASC",
			})
			if !truncRows[0][1].Truncated || len(truncRows[0][1].Text) != 128 {
				t.Fatalf("expected CellPreviewBytes=128 truncation, got len=%d trunc=%v", len(truncRows[0][1].Text), truncRows[0][1].Truncated)
			}
			if termTrunc.Status != query.StatusCompleted {
				t.Fatalf("unexpected termTrunc: %+v", termTrunc)
			}

			_, cappedRows, termCap := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: "SELECT event_code, status FROM keyless_events",
			})
			if termCap.Status != query.StatusTruncated || termCap.TruncationReason != "row_limit" || len(cappedRows) != 5 {
				t.Fatalf("expected MaxRows=5 truncation, got len=%d term=%+v", len(cappedRows), termCap)
			}

			// 4. MaxColumns exceeded fails cleanly in terminal frame.
			_, _, termCols := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: "SELECT 1, 2, 3, 4, 5",
			})
			if termCols.Status != query.StatusFailed || termCols.ErrorCode != "result_limit" {
				t.Fatalf("expected result_limit failure for 5 columns (max 4), got %+v", termCols)
			}

			// 5. Invalid SQL returns failed terminal event cleanly.
			_, _, termBad := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL: "SELECT * FROM table_does_not_exist_p4",
			})
			if termBad.Status != query.StatusFailed {
				t.Fatalf("expected failed status for missing table, got %+v", termBad)
			}

			// 6. Plain EXPLAIN + advisory warnings + SHOW EXPLAIN error.
			expRes, err := qSvc.Explain(ctx, admin, tg.id, "req-exp", query.ExplainRequest{
				SQL:    "SELECT * FROM keyless_events WHERE status = 'ok'",
				Schema: "dbmanager_sandbox",
			})
			if err != nil || len(expRes.Rows) == 0 || len(expRes.Warnings) == 0 {
				t.Fatalf("expected EXPLAIN rows & full-scan warning, got %+v err=%v", expRes, err)
			}
			if _, err := qSvc.Explain(ctx, admin, tg.id, "req-exp-bad", query.ExplainRequest{SQL: "SHOW TABLES"}); !errors.Is(err, query.ErrExplainUnsupported) {
				t.Fatalf("expected ErrExplainUnsupported for SHOW TABLES, got %v", err)
			}

			// 7. Timeout enforcement on SLEEP(3) with 1s timeout.
			_, _, termTO := runStreamQuery(t, ctx, qSvc, admin, tg.id, query.CreateRequest{
				SQL:       "SELECT SLEEP(3) AS s",
				TimeoutMS: 1000,
			})
			if termTO.Status != query.StatusFailed || termTO.ErrorCode != "query_timeout" {
				t.Fatalf("expected query_timeout failure, got %+v", termTO)
			}

			// 8. Scoped explicit Cancel + KILL QUERY on active SLEEP(5).
			createdCancel, err := qSvc.Create(ctx, admin, tg.id, query.CreateRequest{
				SQL:       "SELECT SLEEP(5) AS hold",
				TimeoutMS: 10000,
			})
			if err != nil {
				t.Fatalf("create cancel query: %v", err)
			}
			doneCancel := make(chan struct{})
			go func() {
				defer close(doneCancel)
				_ = qSvc.Stream(ctx, admin, createdCancel.QueryID, "req-stream-cancel", &syncBuffer{}, &noopFlusher{})
			}()

			// Wait briefly for SELECT SLEEP(5) to attach and capture server CONNECTION_ID().
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				snap, _ := qSvc.GetStatus(ctx, admin, createdCancel.QueryID)
				if snap.ServerOwnershipVerified {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			cancelRes, err := qSvc.Cancel(ctx, admin, createdCancel.QueryID, "req-cancel")
			if err != nil {
				t.Fatalf("Cancel failed: %v", err)
			}
			// Driver cancellation can close the server thread before the separate KILL request reaches it.
			threadAlreadyGone := cancelRes.CancelState == query.CancelStateLocalStopped &&
				cancelRes.Message == "local stream stopped; server query already finished"
			if !cancelRes.LocalStopped || !cancelRes.ServerKillAttempted ||
				(!cancelRes.ServerKillConfirmed && !threadAlreadyGone) {
				t.Fatalf("expected a stopped stream and a confirmed kill or closed server thread, got %+v", cancelRes)
			}
			select {
			case <-doneCancel:
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled stream did not stop within 3s")
			}
			afterCancel, err := qSvc.GetStatus(ctx, admin, createdCancel.QueryID)
			if err != nil || afterCancel.Status != query.StatusCancelled {
				t.Fatalf("expected cancelled terminal status, got %+v, error %v", afterCancel, err)
			}

			// 9. Client disconnect aborts SLEEP(5) stream cleanly.
			createdDisc, err := qSvc.Create(ctx, admin, tg.id, query.CreateRequest{SQL: "SELECT SLEEP(5)"})
			if err != nil {
				t.Fatalf("create disconnect query: %v", err)
			}
			reqCtx, reqCancel := context.WithCancel(ctx)
			doneDisc := make(chan struct{})
			go func() {
				_ = qSvc.Stream(reqCtx, admin, createdDisc.QueryID, "req-disc", &syncBuffer{}, &noopFlusher{})
				close(doneDisc)
			}()
			time.Sleep(150 * time.Millisecond)
			reqCancel()
			select {
			case <-doneDisc:
			case <-time.After(3 * time.Second):
				t.Fatal("disconnected stream did not abort within 3s")
			}

			// 10. Verify actual database grants on dbm_viewer reject writes directly even bypassing classifier.
			dbDirect, _, err := poolReg.GetOrOpen(ctx, admin, tg.id, connections.PoolModeQueryRead)
			if err != nil {
				t.Fatalf("GetOrOpen PoolModeQueryRead: %v", err)
			}
			if _, err := dbDirect.ExecContext(ctx, "DELETE FROM keyless_events LIMIT 1"); err == nil {
				t.Fatalf("expected DB-level grant rejection on dbm_viewer DELETE")
			}

			// Explicit schema selection cannot change either pool's default for later requests.
			noDefault, err := connSvc.Create(ctx, admin, connections.CreateInput{
				Name:     "p8-no-default-" + tg.dialect,
				Dialect:  tg.dialect,
				Host:     "127.0.0.1",
				Port:     tg.port,
				TLSMode:  "preferred",
				Username: "dbm_viewer",
				Password: "dev-only-viewer-pass",
				ReadOnly: true,
			})
			if err != nil {
				t.Fatalf("create profile without a default schema: %v", err)
			}
			if _, _, selected := runStreamQuery(t, ctx, qSvc, admin, noDefault.ID, query.CreateRequest{
				SQL: "SELECT id FROM orders ORDER BY id LIMIT 1", Schema: "dbmanager_sandbox",
			}); selected.Status != query.StatusCompleted {
				t.Fatalf("stream with selected schema did not complete: %+v", selected)
			}
			_, defaultRows, defaultTerm := runStreamQuery(t, ctx, qSvc, admin, noDefault.ID, query.CreateRequest{
				SQL: "SELECT DATABASE()",
			})
			if defaultTerm.Status != query.StatusCompleted || len(defaultRows) != 1 || !defaultRows[0][0].IsNull {
				t.Fatalf("stream inherited alternate schema: %+v (%+v)", defaultRows, defaultTerm)
			}
			if _, err := qSvc.Explain(ctx, admin, noDefault.ID, "req-exp-alt", query.ExplainRequest{
				SQL: "SELECT id FROM orders", Schema: "dbmanager_sandbox",
			}); err != nil {
				t.Fatalf("EXPLAIN with selected schema failed: %v", err)
			}
			explainPool, _, err := poolReg.GetOrOpen(ctx, admin, noDefault.ID, connections.PoolModeRead)
			if err != nil {
				t.Fatalf("open EXPLAIN pool: %v", err)
			}
			var actualDefault sql.NullString
			if err := explainPool.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&actualDefault); err != nil || actualDefault.Valid {
				t.Fatalf("EXPLAIN leaked alternate schema: %v (%v)", actualDefault, err)
			}

		})
	}

	// Verify HTTP layer saturation (429), double attach (409), and metadata-only audit log (no SQL stored).
	authSvc, err := auth.NewService(auth.ServiceOptions{
		Repo:            repo,
		BootstrapSecret: "p4-integration-secret",
		SessionTTL:      time.Hour,
		SessionIdleTTL:  30 * time.Minute,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	sessRes, err := authSvc.Login(ctx, "adminp4", "phase4-strong-pass-99", "127.0.0.1", "integration-test")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	signer, _ := browse.NewCursorSigner(masterKey, nil)
	browseSvc := browse.NewService(schemaSvc, poolReg, signer, browse.ServiceConfig{})
	logger := observability.NewLogger("error", "json", os.Stderr)
	router, err := httpapi.NewRouter(httpapi.RouterOptions{
		Logger:             logger,
		ReadyChecker:       store,
		Version:            "0.4.0-test",
		MaxBodyBytes:       1 << 20,
		AuthService:        authSvc,
		ConnectionsService: connSvc,
		PoolRegistry:       poolReg,
		SchemaService:      schemaSvc,
		BrowseService:      browseSvc,
		QueryService:       qSvc,
		AuditRecorder:      auditRec,
		CookiePolicy:       httpapi.CookiePolicy{Secure: false, MaxAgeSecs: 3600},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	doAuthedPost := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", sessRes.CSRFToken)
		req.AddCookie(&http.Cookie{Name: "dbm_session", Value: sessRes.SessionToken})
		req.AddCookie(&http.Cookie{Name: "dbm_csrf", Value: sessRes.CSRFToken})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	const sentinelSecretSQL = "SELECT 'SUPER_SECRET_SHOULD_NOT_AUDIT' AS s"
	r1 := doAuthedPost("/api/v1/connections/"+mysqlProf.ID+"/queries", query.CreateRequest{SQL: sentinelSecretSQL})
	if r1.Code != http.StatusCreated {
		t.Fatalf("first HTTP create status = %d: %s", r1.Code, r1.Body.String())
	}
	var c1 query.CreateResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &c1)

	r2 := doAuthedPost("/api/v1/connections/"+mysqlProf.ID+"/queries", query.CreateRequest{SQL: "SELECT 2"})
	if r2.Code != http.StatusCreated {
		t.Fatalf("second HTTP create status = %d", r2.Code)
	}
	r3 := doAuthedPost("/api/v1/connections/"+mysqlProf.ID+"/queries", query.CreateRequest{SQL: "SELECT 3"})
	if r3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 saturation on 3rd per-user reservation, got %d: %s", r3.Code, r3.Body.String())
	}

	// Cleanly drain first reservation and assert second consumer attach returns 409 Conflict.
	reqS1 := httptest.NewRequest(http.MethodGet, "/api/v1/queries/"+c1.QueryID+"/stream", nil)
	reqS1.AddCookie(&http.Cookie{Name: "dbm_session", Value: sessRes.SessionToken})
	recS1 := httptest.NewRecorder()
	router.ServeHTTP(recS1, reqS1)
	if recS1.Code != http.StatusOK || !strings.Contains(recS1.Body.String(), `"type":"terminal"`) {
		t.Fatalf("unexpected HTTP stream response: code=%d body=%s", recS1.Code, recS1.Body.String())
	}

	reqS2 := httptest.NewRequest(http.MethodGet, "/api/v1/queries/"+c1.QueryID+"/stream", nil)
	reqS2.AddCookie(&http.Cookie{Name: "dbm_session", Value: sessRes.SessionToken})
	recS2 := httptest.NewRecorder()
	router.ServeHTTP(recS2, reqS2)
	if recS2.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate stream attach, got %d", recS2.Code)
	}

	// Audit records must exist and must NEVER contain the SQL text or literal string.
	events, err := auditRec.ListRecent(ctx, 50)
	if err != nil {
		t.Fatalf("ListRecent: %v", err)
	}
	for _, ev := range events {
		if strings.Contains(ev.OperationCategory, "SECRET") || strings.Contains(ev.DatabaseName, "SECRET") {
			t.Fatalf("audit leaked SQL literal: %+v", ev)
		}
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

type noopFlusher struct{}

func (n *noopFlusher) Flush() {}

func runStreamQuery(t *testing.T, ctx context.Context, svc *query.Service, actor storage.User, connID string, req query.CreateRequest) (query.StreamMetaEvent, [][]browse.CellPayload, query.StreamTerminalEvent) {
	t.Helper()
	created, err := svc.Create(ctx, actor, connID, req)
	if err != nil {
		t.Fatalf("Create failed for SQL %q: %v", req.SQL, err)
	}
	var buf bytes.Buffer
	if err := svc.Stream(ctx, actor, created.QueryID, "req-int", &buf, &noopFlusher{}); err != nil {
		t.Fatalf("Stream failed for SQL %q: %v", req.SQL, err)
	}
	var meta query.StreamMetaEvent
	var rows [][]browse.CellPayload
	var term query.StreamTerminalEvent
	scanner := bufio.NewScanner(&buf)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var kind struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &kind); err != nil {
			t.Fatalf("invalid NDJSON line %q: %v", string(line), err)
		}
		switch kind.Type {
		case "meta":
			if err := json.Unmarshal(line, &meta); err != nil {
				t.Fatalf("unmarshal meta: %v", err)
			}
		case "rows":
			var re query.StreamRowsEvent
			if err := json.Unmarshal(line, &re); err != nil {
				t.Fatalf("unmarshal rows: %v", err)
			}
			rows = append(rows, re.Rows...)
		case "terminal":
			if err := json.Unmarshal(line, &term); err != nil {
				t.Fatalf("unmarshal terminal: %v", err)
			}
		}
	}
	return meta, rows, term
}
