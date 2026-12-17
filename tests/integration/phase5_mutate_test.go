package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/httpapi"
	"github.com/db-manager/db-manager/internal/mutate"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/query"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

func TestPhase5LiveMySQLAndMariaDBMutations(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") != "1" {
		t.Skip("set DB_INTEGRATION=1 to run live MySQL/MariaDB integration tests")
	}

	mysqlPort := envPort("TEST_MYSQL_PORT", 13306)
	mariaPort := envPort("TEST_MARIADB_PORT", 13307)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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

	createUser := func(id, username, display string, role storage.UserRole, pw string) storage.User {
		t.Helper()
		hash, err := auth.HashPassword(pw)
		if err != nil {
			t.Fatalf("HashPassword(%s): %v", username, err)
		}
		u := storage.User{
			ID:           id,
			Username:     username,
			DisplayName:  display,
			Role:         role,
			PasswordHash: hash,
			IsActive:     true,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if err := repo.CreateUser(ctx, u); err != nil {
			t.Fatalf("CreateUser(%s): %v", username, err)
		}
		return u
	}

	admin := createUser("admin-p5", "adminp5", "Admin P5", storage.RoleAdmin, "phase5-admin-pass-99")
	operator := createUser("op-p5", "opp5", "Operator P5", storage.RoleOperator, "phase5-oper-pass-99")
	viewer := createUser("view-p5", "viewp5", "Viewer P5", storage.RoleViewer, "phase5-view-pass-99")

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
		MaxGlobal:     12,
		IdleTTL:       2 * time.Minute,
	})
	defer poolReg.CloseAll()

	schemaSvc := schema.NewService(poolReg, time.Minute, nil)
	cursorSigner, err := browse.NewCursorSigner(masterKey, nil)
	if err != nil {
		t.Fatalf("browse.NewCursorSigner: %v", err)
	}
	browseSvc := browse.NewService(schemaSvc, poolReg, cursorSigner, browse.ServiceConfig{})
	qSvc := query.NewService(connSvc, poolReg, schemaSvc, auditRec, query.ServiceConfig{})
	defer qSvc.Close()

	mutateSvc, err := mutate.NewService(connSvc, poolReg, schemaSvc, auditRec, masterKey, mutate.ServiceConfig{
		MaxSQLBytes:        65536,
		WriteTimeout:       20 * time.Second,
		TxMaxActiveGlobal:  8,
		TxMaxActivePerUser: 2,
		TxIdleTimeout:      2 * time.Minute,
		TxMaxLifetime:      5 * time.Minute,
		ConfirmTokenTTL:    5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("mutate.NewService: %v", err)
	}
	defer mutateSvc.Close()

	authSvc, err := auth.NewService(auth.ServiceOptions{
		Repo:            repo,
		BootstrapSecret: "phase5-bootstrap-secret",
		SessionTTL:      time.Hour,
		SessionIdleTTL:  30 * time.Minute,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	logger := observability.NewLogger("error", "json", os.Stderr)
	router, err := httpapi.NewRouter(httpapi.RouterOptions{
		Logger:             logger,
		ReadyChecker:       store,
		Version:            "0.5.0-test",
		MaxBodyBytes:       1 << 20,
		AuthService:        authSvc,
		ConnectionsService: connSvc,
		PoolRegistry:       poolReg,
		SchemaService:      schemaSvc,
		BrowseService:      browseSvc,
		QueryService:       qSvc,
		MutateService:      mutateSvc,
		AuditRecorder:      auditRec,
		CookiePolicy:       httpapi.CookiePolicy{Secure: false, MaxAgeSecs: 3600},
	})
	if err != nil {
		t.Fatalf("httpapi.NewRouter: %v", err)
	}

	login := func(username, password string) auth.AuthResult {
		t.Helper()
		res, err := authSvc.Login(ctx, username, password, "127.0.0.1", "phase5-integration")
		if err != nil {
			t.Fatalf("Login(%s): %v", username, err)
		}
		return res
	}

	adminSess := login(admin.Username, "phase5-admin-pass-99")
	opSess := login(operator.Username, "phase5-oper-pass-99")
	viewSess := login(viewer.Username, "phase5-view-pass-99")

	targets := []struct {
		name    string
		dialect string
		port    int
		suffix  string
	}{
		{"MySQL 8.4", "mysql", mysqlPort, "mysql"},
		{"MariaDB 11.4", "mariadb", mariaPort, "maria"},
	}

	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			roProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
				Name:            "p5-ro-" + tg.suffix,
				Dialect:         tg.dialect,
				Host:            "127.0.0.1",
				Port:            tg.port,
				DefaultDatabase: "dbmanager_sandbox",
				TLSMode:         "preferred",
				Username:        "dbm_viewer",
				Password:        "dev-only-viewer-pass",
				ReadOnly:        true,
			})
			if err != nil {
				t.Fatalf("create roProf: %v", err)
			}

			dmlProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
				Name:            "p5-dml-" + tg.suffix,
				Dialect:         tg.dialect,
				Host:            "127.0.0.1",
				Port:            tg.port,
				DefaultDatabase: "dbmanager_sandbox",
				TLSMode:         "preferred",
				Username:        "dbm_viewer",
				Password:        "dev-only-viewer-pass",
				WriteUsername:   "dbm_operator",
				WritePassword:   "dev-only-operator-pass",
				ReadOnly:        false,
				IsProduction:    true,
			})
			if err != nil {
				t.Fatalf("create dmlProf: %v", err)
			}

			ddlProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
				Name:            "p5-ddl-" + tg.suffix,
				Dialect:         tg.dialect,
				Host:            "127.0.0.1",
				Port:            tg.port,
				DefaultDatabase: "dbmanager_sandbox",
				TLSMode:         "preferred",
				Username:        "dbm_viewer",
				Password:        "dev-only-viewer-pass",
				WriteUsername:   "dbm_ddl_admin",
				WritePassword:   "dev-only-ddl-pass",
				ReadOnly:        false,
			})
			if err != nil {
				t.Fatalf("create ddlProf: %v", err)
			}

			// 1. Separate read/write identity health check (?mode=write).
			recChkWrite := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/check?mode=write", nil)
			if recChkWrite.Code != http.StatusOK {
				t.Fatalf("write check expected 200, got %d: %s", recChkWrite.Code, recChkWrite.Body.String())
			}
			recChkRO := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+roProf.ID+"/check?mode=write", nil)
			if recChkRO.Code != http.StatusForbidden {
				t.Fatalf("read-only profile write check expected 403, got %d: %s", recChkRO.Code, recChkRO.Body.String())
			}

			// 2. Role & grant isolation: viewer, operator without allow_write, operator with allow_write, read_only override.
			recViewGrant := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/grants", map[string]any{
				"user_id":      viewer.ID,
				"access_level": "viewer",
				"allow_write":  false,
			})
			if recViewGrant.Code != http.StatusOK {
				t.Fatalf("grant viewer expected 200, got %d: %s", recViewGrant.Code, recViewGrant.Body.String())
			}
			recOpROGrant := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/grants", map[string]any{
				"user_id":      operator.ID,
				"access_level": "operator",
				"allow_write":  false,
			})
			if recOpROGrant.Code != http.StatusOK {
				t.Fatalf("grant operator ro expected 200, got %d: %s", recOpROGrant.Code, recOpROGrant.Body.String())
			}

			acctCode := "P5-" + strings.ToUpper(tg.suffix) + "-01"
			insertBody := mutate.RowInsertRequest{
				Schema: "dbmanager_sandbox",
				Table:  "customers",
				Values: map[string]mutate.CellInput{
					"id":            {Mode: "default"},
					"account_code":  {Mode: "value", Value: acctCode},
					"display_name":  {Mode: "value", Value: ""},
					"tier":          {Mode: "default"},
					"balance_cents": {Mode: "value", Value: "42.75"},
					"created_at":    {Mode: "default"},
				},
			}
			if rec := p5DoRequest(router, viewSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/insert", insertBody); rec.Code != http.StatusForbidden {
				t.Fatalf("viewer insert expected 403, got %d: %s", rec.Code, rec.Body.String())
			}
			if rec := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/insert", insertBody); rec.Code != http.StatusForbidden {
				t.Fatalf("operator without allow_write expected 403, got %d: %s", rec.Code, rec.Body.String())
			}
			if rec := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+roProf.ID+"/rows/insert", insertBody); rec.Code != http.StatusForbidden {
				t.Fatalf("read-only connection insert expected 403, got %d: %s", rec.Code, rec.Body.String())
			}

			// Elevate operator grant to allow_write=true.
			recOpWriteGrant := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/grants", map[string]any{
				"user_id":      operator.ID,
				"access_level": "operator",
				"allow_write":  true,
			})
			if recOpWriteGrant.Code != http.StatusOK {
				t.Fatalf("grant operator write expected 200, got %d: %s", recOpWriteGrant.Code, recOpWriteGrant.Body.String())
			}

			// 3. Preview + Insert (explicit empty string & DEFAULT semantics) as operator.
			recPrevIns := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/mutations/preview", mutate.RowMutationPreviewRequest{
				Schema:    "dbmanager_sandbox",
				Table:     "customers",
				Operation: "insert",
				Values:    insertBody.Values,
			})
			if recPrevIns.Code != http.StatusOK {
				t.Fatalf("preview insert expected 200, got %d: %s", recPrevIns.Code, recPrevIns.Body.String())
			}
			var prevInsResp mutate.RowMutationPreviewResponse
			_ = json.Unmarshal(recPrevIns.Body.Bytes(), &prevInsResp)
			if !strings.Contains(prevInsResp.SQLPreview, "INSERT INTO `dbmanager_sandbox`.`customers`") || len(prevInsResp.Warnings) == 0 {
				t.Fatalf("unexpected insert preview: %+v", prevInsResp)
			}

			recIns := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/insert", insertBody)
			if recIns.Code != http.StatusCreated {
				t.Fatalf("operator row insert expected 201, got %d: %s", recIns.Code, recIns.Body.String())
			}
			var insResult mutate.RowMutationResult
			_ = json.Unmarshal(recIns.Body.Bytes(), &insResult)
			if insResult.AffectedRows != 1 || insResult.LastInsertID == nil || *insResult.LastInsertID <= 0 {
				t.Fatalf("unexpected insert result: %+v", insResult)
			}

			// Verify '' vs SQL NULL distinct on edge_data_types.
			edgeInsert := mutate.RowInsertRequest{
				Schema: "dbmanager_sandbox",
				Table:  "edge_data_types",
				Values: map[string]mutate.CellInput{
					"id":            {Mode: "value", Value: "9001"},
					"u64_val":       {Mode: "value", Value: "42"},
					"amount":        {Mode: "value", Value: "1.50000000"},
					"nullable_note": {Mode: "null"},
					"empty_text":    {Mode: "value", Value: ""},
					"json_doc":      {Mode: "null"},
					"bin_payload":   {Mode: "null"},
					"large_text":    {Mode: "null"},
					"café label":    {Mode: "value", Value: "p5-edge"},
				},
			}
			if recEdge := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/insert", edgeInsert); recEdge.Code != http.StatusCreated {
				t.Fatalf("edge insert expected 201, got %d: %s", recEdge.Code, recEdge.Body.String())
			}
			edgeId, edgeOrig := p5BrowseSingleRow(t, router, opSess, dmlProf.ID, "dbmanager_sandbox", "edge_data_types", "id", "9001")
			if !edgeOrig["nullable_note"].IsNull || edgeOrig["empty_text"].IsNull || edgeOrig["empty_text"].Text != "" {
				t.Fatalf("expected SQL NULL nullable_note and non-NULL empty_text='', got nullable=%+v empty=%+v", edgeOrig["nullable_note"], edgeOrig["empty_text"])
			}
			edgeDelPrev := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/mutations/preview", mutate.RowMutationPreviewRequest{
				Schema:         "dbmanager_sandbox",
				Table:          "edge_data_types",
				Operation:      "delete",
				Identity:       edgeId,
				OriginalValues: p5OriginalInputs(edgeOrig),
			})
			var edgeDelPrevResp mutate.RowMutationPreviewResponse
			_ = json.Unmarshal(edgeDelPrev.Body.Bytes(), &edgeDelPrevResp)
			if recEdgeDel := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/delete", mutate.RowDeleteRequest{
				Schema:            "dbmanager_sandbox",
				Table:             "edge_data_types",
				Identity:          edgeId,
				OriginalValues:    p5OriginalInputs(edgeOrig),
				ConfirmationToken: edgeDelPrevResp.ConfirmationToken,
				ConfirmationText:  edgeDelPrevResp.RequiredConfirmationText,
			}); recEdgeDel.Code != http.StatusOK {
				t.Fatalf("cleanup edge row 9001 expected 200, got %d: %s", recEdgeDel.Code, recEdgeDel.Body.String())
			}

			// 4. Optimistic Concurrency Check (409 + conflict_columns + zero silent overwrite).
			custIDStr := strconv.FormatInt(*insResult.LastInsertID, 10)
			custIdentity, custCells := p5BrowseSingleRow(t, router, opSess, dmlProf.ID, "dbmanager_sandbox", "customers", "id", custIDStr)
			if custCells["display_name"].IsNull || custCells["display_name"].Text != "" {
				t.Fatalf("expected empty string display_name on customers row, got %+v", custCells["display_name"])
			}

			// Simulate concurrent out-of-band edit in database.
			dbWriteDirect, _, err := poolReg.GetOrOpen(ctx, admin, dmlProf.ID, connections.PoolModeWrite)
			if err != nil {
				t.Fatalf("GetOrOpen PoolModeWrite: %v", err)
			}
			if _, err := dbWriteDirect.ExecContext(ctx, "UPDATE dbmanager_sandbox.customers SET display_name = 'OutOfBand Edit' WHERE id = ?", *insResult.LastInsertID); err != nil {
				t.Fatalf("out-of-band update failed: %v", err)
			}

			staleUpdate := mutate.RowUpdateRequest{
				Schema:         "dbmanager_sandbox",
				Table:          "customers",
				Identity:       custIdentity,
				OriginalValues: p5OriginalInputs(custCells),
				Values: map[string]mutate.CellInput{
					"tier": {Mode: "value", Value: "priority"},
				},
			}
			recConflict := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/update", staleUpdate)
			if recConflict.Code != http.StatusConflict {
				t.Fatalf("stale update expected 409 Conflict, got %d: %s", recConflict.Code, recConflict.Body.String())
			}
			var conflictBody struct {
				ConflictColumns []string `json:"conflict_columns"`
			}
			_ = json.Unmarshal(recConflict.Body.Bytes(), &conflictBody)
			if len(conflictBody.ConflictColumns) != 1 || conflictBody.ConflictColumns[0] != "display_name" {
				t.Fatalf("expected conflict_columns=[display_name], got %+v (raw=%s)", conflictBody, recConflict.Body.String())
			}

			// Confirm DB still retains 'OutOfBand Edit' and 'standard' tier.
			_, freshCells := p5BrowseSingleRow(t, router, opSess, dmlProf.ID, "dbmanager_sandbox", "customers", "id", custIDStr)
			if freshCells["display_name"].Text != "OutOfBand Edit" || freshCells["tier"].Text != "standard" {
				t.Fatalf("stale update mutated live DB! fresh=%+v", freshCells)
			}

			// Valid update with fresh OriginalValues succeeds.
			recUpdOK := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/update", mutate.RowUpdateRequest{
				Schema:         "dbmanager_sandbox",
				Table:          "customers",
				Identity:       custIdentity,
				OriginalValues: p5OriginalInputs(freshCells),
				Values: map[string]mutate.CellInput{
					"tier": {Mode: "value", Value: "priority"},
				},
			})
			if recUpdOK.Code != http.StatusOK {
				t.Fatalf("valid update expected 200, got %d: %s", recUpdOK.Code, recUpdOK.Body.String())
			}

			// Delete confirmation tampering (403), valid delete (200), replay protection (409).
			_, cellsBeforeDel := p5BrowseSingleRow(t, router, opSess, dmlProf.ID, "dbmanager_sandbox", "customers", "id", custIDStr)
			origBeforeDel := p5OriginalInputs(cellsBeforeDel)
			recDelPrev := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/mutations/preview", mutate.RowMutationPreviewRequest{
				Schema:         "dbmanager_sandbox",
				Table:          "customers",
				Operation:      "delete",
				Identity:       custIdentity,
				OriginalValues: origBeforeDel,
			})
			if recDelPrev.Code != http.StatusOK {
				t.Fatalf("preview delete expected 200, got %d: %s", recDelPrev.Code, recDelPrev.Body.String())
			}
			var delPrev mutate.RowMutationPreviewResponse
			_ = json.Unmarshal(recDelPrev.Body.Bytes(), &delPrev)
			if recBadDel := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/delete", mutate.RowDeleteRequest{
				Schema:            "dbmanager_sandbox",
				Table:             "customers",
				Identity:          custIdentity,
				OriginalValues:    origBeforeDel,
				ConfirmationToken: delPrev.ConfirmationToken,
				ConfirmationText:  "wrong-target",
			}); recBadDel.Code != http.StatusForbidden {
				t.Fatalf("tampered confirmation_text expected 403, got %d: %s", recBadDel.Code, recBadDel.Body.String())
			}
			if recGoodDel := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/delete", mutate.RowDeleteRequest{
				Schema:            "dbmanager_sandbox",
				Table:             "customers",
				Identity:          custIdentity,
				OriginalValues:    origBeforeDel,
				ConfirmationToken: delPrev.ConfirmationToken,
				ConfirmationText:  delPrev.RequiredConfirmationText,
			}); recGoodDel.Code != http.StatusOK {
				t.Fatalf("valid delete expected 200, got %d: %s", recGoodDel.Code, recGoodDel.Body.String())
			}
			if recReplayDel := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/delete", mutate.RowDeleteRequest{
				Schema:            "dbmanager_sandbox",
				Table:             "customers",
				Identity:          custIdentity,
				OriginalValues:    origBeforeDel,
				ConfirmationToken: delPrev.ConfirmationToken,
				ConfirmationText:  delPrev.RequiredConfirmationText,
			}); recReplayDel.Code != http.StatusConflict {
				t.Fatalf("replayed delete token expected 409, got %d: %s", recReplayDel.Code, recReplayDel.Body.String())
			}

			// 5. Keyless table & View rejection (422).
			recKeyless := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/update", mutate.RowUpdateRequest{
				Schema:         "dbmanager_sandbox",
				Table:          "keyless_events",
				Identity:       map[string]mutate.CellInput{"event_code": {Mode: "value", Value: "EVT-01"}},
				OriginalValues: map[string]mutate.CellInput{"event_code": {Mode: "value", Value: "EVT-01"}},
				Values:         map[string]mutate.CellInput{"status": {Mode: "value", Value: "bad"}},
			})
			if recKeyless.Code != http.StatusUnprocessableEntity {
				t.Fatalf("keyless update expected 422, got %d: %s", recKeyless.Code, recKeyless.Body.String())
			}
			recView := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/rows/insert", mutate.RowInsertRequest{
				Schema: "dbmanager_sandbox",
				Table:  "active_customer_orders",
				Values: map[string]mutate.CellInput{"order_id": {Mode: "value", Value: "99"}},
			})
			if recView.Code != http.StatusUnprocessableEntity {
				t.Fatalf("view insert expected 422, got %d: %s", recView.Code, recView.Body.String())
			}

			// 6. Least-privilege DB boundary (dbm_operator cannot CREATE TABLE) + Structured DDL on ddlProf + cache invalidation.
			ddlTableName := "phase5_ddl_smoke_" + tg.suffix
			createTableReq := mutate.SchemaOpRequest{
				Schema:    "dbmanager_sandbox",
				Table:     ddlTableName,
				Operation: mutate.SchemaOpCreateTable,
				Engine:    "InnoDB",
				Columns: []mutate.ColumnSpec{
					{Name: "id", DataType: "BIGINT", Unsigned: true, Nullable: false, AutoIncrement: true, PrimaryKey: true},
					{Name: "title", DataType: "VARCHAR", Length: 64, Nullable: false},
				},
			}
			recOpDDLPrev := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/schema/preview", createTableReq)
			var opDDLPrev mutate.SchemaPreviewResponse
			_ = json.Unmarshal(recOpDDLPrev.Body.Bytes(), &opDDLPrev)
			recOpDDLApply := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/schema/apply", mutate.SchemaApplyRequest{
				SchemaOpRequest:   createTableReq,
				ConfirmationToken: opDDLPrev.ConfirmationToken,
				ConfirmationText:  opDDLPrev.RequiredConfirmationText,
			})
			if recOpDDLApply.Code != http.StatusForbidden {
				t.Fatalf("expected DB privilege rejection (403) when dbm_operator creates table, got %d: %s", recOpDDLApply.Code, recOpDDLApply.Body.String())
			}

			// Warm explorer table cache BEFORE creating table on ddlProf.
			recTablesBefore := p5DoRequest(router, adminSess, http.MethodGet, "/api/v1/connections/"+ddlProf.ID+"/tables?schema=dbmanager_sandbox", nil)
			if recTablesBefore.Code != http.StatusOK || strings.Contains(recTablesBefore.Body.String(), ddlTableName) {
				t.Fatalf("unexpected pre-DDL tables response (%d): %s", recTablesBefore.Code, recTablesBefore.Body.String())
			}

			applyStructuredDDL := func(opReq mutate.SchemaOpRequest) mutate.SchemaApplyResponse {
				t.Helper()
				prevRec := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+ddlProf.ID+"/schema/preview", opReq)
				if prevRec.Code != http.StatusOK {
					t.Fatalf("schema preview %s expected 200, got %d: %s", opReq.Operation, prevRec.Code, prevRec.Body.String())
				}
				var prev mutate.SchemaPreviewResponse
				_ = json.Unmarshal(prevRec.Body.Bytes(), &prev)
				appRec := p5DoRequest(router, adminSess, http.MethodPost, "/api/v1/connections/"+ddlProf.ID+"/schema/apply", mutate.SchemaApplyRequest{
					SchemaOpRequest:   opReq,
					ConfirmationToken: prev.ConfirmationToken,
					ConfirmationText:  prev.RequiredConfirmationText,
				})
				if appRec.Code != http.StatusOK {
					t.Fatalf("schema apply %s expected 200, got %d: %s", opReq.Operation, appRec.Code, appRec.Body.String())
				}
				var app mutate.SchemaApplyResponse
				_ = json.Unmarshal(appRec.Body.Bytes(), &app)
				if !app.CacheInvalidated {
					t.Fatalf("expected CacheInvalidated=true for %s", opReq.Operation)
				}
				return app
			}

			applyStructuredDDL(createTableReq)
			// Fetch WITHOUT ?refresh=true to verify schemaSvc cache invalidation worked immediately.
			recTablesAfter := p5DoRequest(router, adminSess, http.MethodGet, "/api/v1/connections/"+ddlProf.ID+"/tables?schema=dbmanager_sandbox", nil)
			if recTablesAfter.Code != http.StatusOK || !strings.Contains(recTablesAfter.Body.String(), ddlTableName) {
				t.Fatalf("expected invalidated tables cache to contain %s, got (%d): %s", ddlTableName, recTablesAfter.Code, recTablesAfter.Body.String())
			}

			applyStructuredDDL(mutate.SchemaOpRequest{
				Schema:    "dbmanager_sandbox",
				Table:     ddlTableName,
				Operation: mutate.SchemaOpAddColumn,
				Column:    &mutate.ColumnSpec{Name: "note", DataType: "VARCHAR", Length: 80, Nullable: true},
			})
			applyStructuredDDL(mutate.SchemaOpRequest{
				Schema:    "dbmanager_sandbox",
				Table:     ddlTableName,
				Operation: mutate.SchemaOpModifyColumn,
				Column:    &mutate.ColumnSpec{Name: "note", DataType: "VARCHAR", Length: 160, Nullable: true, Comment: "updated"},
			})
			applyStructuredDDL(mutate.SchemaOpRequest{
				Schema:       "dbmanager_sandbox",
				Table:        ddlTableName,
				Operation:    mutate.SchemaOpCreateIndex,
				IndexName:    "idx_p5_smoke_title",
				IndexColumns: []string{"title"},
			})
			metaRec := p5DoRequest(router, adminSess, http.MethodGet, "/api/v1/connections/"+ddlProf.ID+"/table-metadata?schema=dbmanager_sandbox&table="+ddlTableName, nil)
			if metaRec.Code != http.StatusOK || !strings.Contains(metaRec.Body.String(), "idx_p5_smoke_title") || !strings.Contains(metaRec.Body.String(), `"varchar(160)"`) {
				t.Fatalf("expected updated metadata post-DDL without refresh, got (%d): %s", metaRec.Code, metaRec.Body.String())
			}
			applyStructuredDDL(mutate.SchemaOpRequest{
				Schema:    "dbmanager_sandbox",
				Table:     ddlTableName,
				Operation: mutate.SchemaOpDropIndex,
				IndexName: "idx_p5_smoke_title",
			})
			applyStructuredDDL(mutate.SchemaOpRequest{
				Schema:     "dbmanager_sandbox",
				Table:      ddlTableName,
				Operation:  mutate.SchemaOpDropColumn,
				ColumnName: "note",
			})
			applyStructuredDDL(mutate.SchemaOpRequest{
				Schema:    "dbmanager_sandbox",
				Table:     ddlTableName,
				Operation: mutate.SchemaOpDropTable,
			})
			recTablesDropped := p5DoRequest(router, adminSess, http.MethodGet, "/api/v1/connections/"+ddlProf.ID+"/tables?schema=dbmanager_sandbox", nil)
			if strings.Contains(recTablesDropped.Body.String(), ddlTableName) {
				t.Fatalf("expected %s to disappear after drop_table, got: %s", ddlTableName, recTablesDropped.Body.String())
			}

			// 7. Write SQL safeguards & Pinned Transaction Begin -> Insert -> Rollback vs Commit.
			for _, badSQL := range []string{
				"INSERT INTO customers (account_code, display_name) VALUES ('A', 'B'); DELETE FROM customers;",
				"GRANT ALL PRIVILEGES ON dbmanager_sandbox.* TO 'dbm_viewer'@'%'",
				"SET GLOBAL read_only = 0",
				"BEGIN",
				"SELECT * FROM customers INTO OUTFILE '/tmp/evil.txt'",
			} {
				recBad := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", mutate.WriteSQLPreviewRequest{
					Schema: "dbmanager_sandbox",
					SQL:    badSQL,
				})
				if recBad.Code != http.StatusUnprocessableEntity {
					t.Fatalf("write SQL %q expected 422, got %d: %s", badSQL, recBad.Code, recBad.Body.String())
				}
			}

			// Missing-WHERE warning flag.
			recNoWhere := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", mutate.WriteSQLPreviewRequest{
				Schema: "dbmanager_sandbox",
				SQL:    "UPDATE customers SET display_name = 'NoWhereTest'",
			})
			var noWhereResp mutate.WriteSQLPreviewResponse
			_ = json.Unmarshal(recNoWhere.Body.Bytes(), &noWhereResp)
			if recNoWhere.Code != http.StatusOK || !noWhereResp.MissingWhereWarning {
				t.Fatalf("expected missing_where_warning=true, got code=%d resp=%+v", recNoWhere.Code, noWhereResp)
			}

			// Pinned Transaction -> Insert -> Rollback leaves 0 rows.
			recTxBegin := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/transactions", mutate.BeginTxRequest{
				Schema: "dbmanager_sandbox",
			})
			if recTxBegin.Code != http.StatusCreated {
				t.Fatalf("begin tx expected 201, got %d: %s", recTxBegin.Code, recTxBegin.Body.String())
			}
			var txSnap mutate.TxSessionSnapshot
			_ = json.Unmarshal(recTxBegin.Body.Bytes(), &txSnap)
			for _, req := range []mutate.WriteSQLPreviewRequest{
				{Schema: "other_fixture", SQL: "INSERT INTO customers (account_code) VALUES ('SCOPE')", TxID: txSnap.TxID},
				{Schema: "dbmanager_sandbox", SQL: "CREATE TABLE pinned_ddl_fixture (id INT)", TxID: txSnap.TxID},
			} {
				rec := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", req)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("invalid pinned preview = %d %s", rec.Code, rec.Body.String())
				}
			}

			rbAcct := "P5-TX-RB-" + tg.suffix
			rbSQL := fmt.Sprintf("INSERT INTO customers (account_code, display_name) VALUES ('%s', 'Tx Rollback Row')", rbAcct)
			recWPrev := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", mutate.WriteSQLPreviewRequest{
				Schema: "dbmanager_sandbox",
				SQL:    rbSQL,
				TxID:   txSnap.TxID,
			})
			var wPrev mutate.WriteSQLPreviewResponse
			_ = json.Unmarshal(recWPrev.Body.Bytes(), &wPrev)

			// Tampered SQL must fail confirmation (403).
			if recTamper := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/execute", mutate.WriteSQLExecuteRequest{
				Schema:            "dbmanager_sandbox",
				SQL:               rbSQL + " /* tampered */",
				TxID:              txSnap.TxID,
				ConfirmationToken: wPrev.ConfirmationToken,
			}); recTamper.Code != http.StatusForbidden {
				t.Fatalf("tampered SQL confirmation expected 403, got %d: %s", recTamper.Code, recTamper.Body.String())
			}

			recWExec := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/execute", mutate.WriteSQLExecuteRequest{
				Schema:            "dbmanager_sandbox",
				SQL:               rbSQL,
				TxID:              txSnap.TxID,
				ConfirmationToken: wPrev.ConfirmationToken,
			})
			if recWExec.Code != http.StatusOK {
				t.Fatalf("tx write execute expected 200, got %d: %s", recWExec.Code, recWExec.Body.String())
			}
			var wExec mutate.WriteSQLExecuteResponse
			_ = json.Unmarshal(recWExec.Body.Bytes(), &wExec)
			if wExec.TxState != "open" || wExec.AffectedRows != 1 {
				t.Fatalf("unexpected tx execute result: %+v", wExec)
			}

			// Replay of same token must return 409 Conflict.
			if recWReplay := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/execute", mutate.WriteSQLExecuteRequest{
				Schema:            "dbmanager_sandbox",
				SQL:               rbSQL,
				TxID:              txSnap.TxID,
				ConfirmationToken: wPrev.ConfirmationToken,
			}); recWReplay.Code != http.StatusConflict {
				t.Fatalf("write SQL token replay expected 409, got %d: %s", recWReplay.Code, recWReplay.Body.String())
			}

			recTxRB := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/transactions/"+txSnap.TxID+"/rollback", nil)
			if recTxRB.Code != http.StatusOK {
				t.Fatalf("tx rollback expected 200, got %d: %s", recTxRB.Code, recTxRB.Body.String())
			}
			var rbCnt int
			if err := dbWriteDirect.QueryRowContext(ctx, "SELECT COUNT(*) FROM dbmanager_sandbox.customers WHERE account_code = ?", rbAcct).Scan(&rbCnt); err != nil || rbCnt != 0 {
				t.Fatalf("expected 0 rows after rollback for %s, got cnt=%d err=%v", rbAcct, rbCnt, err)
			}

			// Pinned Transaction -> Insert -> Commit persists row, then clean up cleanly.
			recTx2 := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/transactions", mutate.BeginTxRequest{Schema: "dbmanager_sandbox"})
			var tx2 mutate.TxSessionSnapshot
			_ = json.Unmarshal(recTx2.Body.Bytes(), &tx2)
			cmAcct := "P5-TX-CM-" + tg.suffix
			cmSQL := fmt.Sprintf("INSERT INTO customers (account_code, display_name) VALUES ('%s', 'Tx Commit Row')", cmAcct)
			recPrev2 := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", mutate.WriteSQLPreviewRequest{
				Schema: "dbmanager_sandbox",
				SQL:    cmSQL,
				TxID:   tx2.TxID,
			})
			var prev2 mutate.WriteSQLPreviewResponse
			_ = json.Unmarshal(recPrev2.Body.Bytes(), &prev2)
			_ = p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/execute", mutate.WriteSQLExecuteRequest{
				Schema:            "dbmanager_sandbox",
				SQL:               cmSQL,
				TxID:              tx2.TxID,
				ConfirmationToken: prev2.ConfirmationToken,
			})
			recCommit := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/transactions/"+tx2.TxID+"/commit", nil)
			if recCommit.Code != http.StatusOK {
				t.Fatalf("tx commit expected 200, got %d: %s", recCommit.Code, recCommit.Body.String())
			}
			var cmCnt int
			if err := dbWriteDirect.QueryRowContext(ctx, "SELECT COUNT(*) FROM dbmanager_sandbox.customers WHERE account_code = ?", cmAcct).Scan(&cmCnt); err != nil || cmCnt != 1 {
				t.Fatalf("expected 1 row after commit for %s, got cnt=%d err=%v", cmAcct, cmCnt, err)
			}
			if _, err := dbWriteDirect.ExecContext(ctx, "DELETE FROM dbmanager_sandbox.customers WHERE account_code = ?", cmAcct); err != nil {
				t.Fatalf("cleanup committed row %s: %v", cmAcct, err)
			}

			staleStatement := "INSERT INTO customers (account_code, display_name) VALUES ('STALE-APPROVAL', 'Approval Fixture')"
			var stalePreview mutate.WriteSQLPreviewResponse
			staleRec := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", mutate.WriteSQLPreviewRequest{
				Schema: "dbmanager_sandbox", SQL: staleStatement,
			})
			if json.Unmarshal(staleRec.Body.Bytes(), &stalePreview) != nil || stalePreview.ConfirmationToken == "" {
				t.Fatalf("preview before profile revision = %d %s", staleRec.Code, staleRec.Body.String())
			}
			newName := dmlProf.Name + "-revised"
			if _, err := connSvc.Update(ctx, admin, dmlProf.ID, connections.UpdateInput{Name: &newName}); err != nil {
				t.Fatal(err)
			}
			staleExec := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/execute", mutate.WriteSQLExecuteRequest{
				Schema: "dbmanager_sandbox", SQL: staleStatement, ConfirmationToken: stalePreview.ConfirmationToken,
			})
			if staleExec.Code != http.StatusForbidden {
				t.Fatalf("stale profile confirmation = %d %s", staleExec.Code, staleExec.Body.String())
			}
			dbWriteDirect, _, err = poolReg.GetOrOpen(ctx, admin, dmlProf.ID, connections.PoolModeWrite)
			if err != nil {
				t.Fatal(err)
			}
			var staleCount int
			if err := dbWriteDirect.QueryRowContext(ctx, "SELECT COUNT(*) FROM dbmanager_sandbox.customers WHERE account_code = ?", "STALE-APPROVAL").Scan(&staleCount); err != nil || staleCount != 0 {
				t.Fatalf("stale approval left %d rows, query error %v", staleCount, err)
			}

			tx3, err := mutateSvc.BeginTx(ctx, operator, dmlProf.ID, "revoke-begin", mutate.BeginTxRequest{Schema: "dbmanager_sandbox"})
			if err != nil {
				t.Fatal(err)
			}
			revokedAccount := "P5-TX-RV-" + tg.suffix
			stmt := fmt.Sprintf("INSERT INTO customers (account_code, display_name) VALUES ('%s', 'Revoked Row')", revokedAccount)
			var confirmed mutate.WriteSQLPreviewResponse
			previewRecorder := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/preview", mutate.WriteSQLPreviewRequest{
				Schema: "dbmanager_sandbox", SQL: stmt, TxID: tx3.TxID,
			})
			if json.Unmarshal(previewRecorder.Body.Bytes(), &confirmed) != nil || confirmed.ConfirmationToken == "" {
				t.Fatalf("preview before revocation = %d %s", previewRecorder.Code, previewRecorder.Body.String())
			}
			execRecorder := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/sql/write/execute", mutate.WriteSQLExecuteRequest{
				Schema: "dbmanager_sandbox", SQL: stmt, TxID: tx3.TxID, ConfirmationToken: confirmed.ConfirmationToken,
			})
			if execRecorder.Code != http.StatusOK {
				t.Fatalf("execute before revocation = %d %s", execRecorder.Code, execRecorder.Body.String())
			}
			if err := connSvc.RevokeGrant(ctx, admin, dmlProf.ID, operator.ID); err != nil {
				t.Fatal(err)
			}
			commitRecorder := p5DoRequest(router, opSess, http.MethodPost, "/api/v1/connections/"+dmlProf.ID+"/transactions/"+tx3.TxID+"/commit", nil)
			if commitRecorder.Code != http.StatusForbidden {
				t.Fatalf("commit after revocation = %d %s", commitRecorder.Code, commitRecorder.Body.String())
			}
			var revokedCount int
			if err := dbWriteDirect.QueryRowContext(ctx, "SELECT COUNT(*) FROM dbmanager_sandbox.customers WHERE account_code = ?", revokedAccount).Scan(&revokedCount); err != nil || revokedCount != 0 {
				t.Fatalf("revoked transaction left %d rows, query error %v", revokedCount, err)
			}
		})
	}

	// 8. Metadata-only auditing (admin only, zero raw SQL or cell values exposed).
	if recViewAudit := p5DoRequest(router, viewSess, http.MethodGet, "/api/v1/audit?limit=100", nil); recViewAudit.Code != http.StatusForbidden {
		t.Fatalf("viewer /audit expected 403, got %d", recViewAudit.Code)
	}
	recAudit := p5DoRequest(router, adminSess, http.MethodGet, "/api/v1/audit?limit=100", nil)
	if recAudit.Code != http.StatusOK {
		t.Fatalf("admin /audit expected 200, got %d: %s", recAudit.Code, recAudit.Body.String())
	}
	auditBody := recAudit.Body.String()
	for _, wantCat := range []string{"mutate.row_insert", "mutate.row_update", "mutate.row_delete", "schema.create_table", "sql.tx_begin", "sql.tx_rollback", "sql.tx_commit", "sql.write_dml"} {
		if !strings.Contains(auditBody, wantCat) {
			t.Fatalf("expected audit category %q in audit trail", wantCat)
		}
	}
	for _, forbiddenSecret := range []string{"OutOfBand Edit", "Tx Rollback Row", "Tx Commit Row", "UPDATE customers", "INSERT INTO customers"} {
		if strings.Contains(auditBody, forbiddenSecret) {
			t.Fatalf("audit response leaked sensitive SQL/row payload %q: %s", forbiddenSecret, auditBody)
		}
	}
}

func p5DoRequest(router http.Handler, sess auth.AuthResult, method, path string, body any) *httptest.ResponseRecorder {
	var reader bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = *bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, &reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-CSRF-Token", sess.CSRFToken)
	req.AddCookie(&http.Cookie{Name: "dbm_session", Value: sess.SessionToken})
	req.AddCookie(&http.Cookie{Name: "dbm_csrf", Value: sess.CSRFToken})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func p5BrowseSingleRow(t *testing.T, router http.Handler, sess auth.AuthResult, connID, schemaName, tableName, col, val string) (map[string]mutate.CellInput, map[string]browse.CellPayload) {
	t.Helper()
	rec := p5DoRequest(router, sess, http.MethodPost, "/api/v1/connections/"+connID+"/browse", browse.PageRequest{
		Schema:   schemaName,
		Table:    tableName,
		PageSize: 50,
		Filters: []browse.FilterCondition{
			{Column: col, Operator: "eq", Value: val},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("browse %s.%s expected 200, got %d: %s", schemaName, tableName, rec.Code, rec.Body.String())
	}
	var page browse.PageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("unmarshal browse page: %v", err)
	}
	if len(page.Rows) != 1 {
		t.Fatalf("expected exactly 1 row matching %s=%s in %s.%s, got %d", col, val, schemaName, tableName, len(page.Rows))
	}
	row := page.Rows[0]
	identity := make(map[string]mutate.CellInput, len(row.RowKey))
	colBin := make(map[string]bool, len(page.Columns))
	for _, c := range page.Columns {
		colBin[c.Name] = c.IsBinary
	}
	for k, v := range row.RowKey {
		enc := "text"
		if colBin[k] {
			enc = "base64"
		}
		identity[k] = mutate.CellInput{Mode: "value", Value: v, Encoding: enc}
	}
	cellMap := make(map[string]browse.CellPayload, len(page.Columns))
	for idx, c := range page.Columns {
		cellMap[c.Name] = row.Cells[idx]
	}
	return identity, cellMap
}

func p5OriginalInputs(cellMap map[string]browse.CellPayload) map[string]mutate.CellInput {
	out := make(map[string]mutate.CellInput, len(cellMap))
	for name, c := range cellMap {
		if c.Truncated {
			continue
		}
		if c.IsNull {
			out[name] = mutate.CellInput{Mode: "null", Encoding: "text"}
		} else if c.IsBinary {
			out[name] = mutate.CellInput{Mode: "value", Value: c.BinaryBase64, Encoding: "base64"}
		} else {
			out[name] = mutate.CellInput{Mode: "value", Value: c.Text, Encoding: "text"}
		}
	}
	return out
}
