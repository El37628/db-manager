package integration

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

func envPort(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func TestPhase2LiveMySQLAndMariaDBIntegration(t *testing.T) {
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

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowLoopback: true,
		AllowedPorts:  []int{mysqlPort, mariaPort},
	})
	if err != nil {
		t.Fatalf("NewNetworkPolicy failed: %v", err)
	}

	masterKey := []byte("0123456789abcdef0123456789abcdef")
	repo := storage.NewRepository(store)
	now := time.Now().UTC()
	admin := storage.User{
		ID:           "admin-int",
		Username:     "admin",
		DisplayName:  "Admin",
		Role:         storage.RoleAdmin,
		PasswordHash: "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.CreateUser(ctx, admin); err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	connSvc, err := connections.NewService(connections.ServiceOptions{
		Repo:      repo,
		NetPolicy: netPol,
		MasterKey: masterKey,
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("connections.NewService failed: %v", err)
	}

	var clockOffsetNanos atomic.Int64
	baseNow := time.Now().UTC()
	nowFn := func() time.Time {
		return baseNow.Add(time.Duration(clockOffsetNanos.Load()))
	}

	poolReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPol,
		MaxPerProfile: 2,
		MaxGlobal:     4,
		IdleTTL:       2 * time.Minute,
		SweepInterval: time.Hour,
		Now:           nowFn,
	})
	defer poolReg.CloseAll()

	mysqlProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "mysql-sandbox",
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
		Name:            "mariadb-sandbox",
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

	// 1. Dialect & capability detection across MySQL 8.4 and MariaDB 11.4.
	mysqlDiag, err := poolReg.Diagnose(ctx, admin, mysqlProf.ID)
	if err != nil {
		t.Fatalf("mysql Diagnose failed: %v", err)
	}
	if mysqlDiag.Dialect != database.DialectMySQL || mysqlDiag.Version == "" || !mysqlDiag.Capabilities.SupportsMaxExecutionTime {
		t.Fatalf("unexpected MySQL diagnostic result: %+v", mysqlDiag)
	}

	mariaDiag, err := poolReg.Diagnose(ctx, admin, mariaProf.ID)
	if err != nil {
		t.Fatalf("mariadb Diagnose failed: %v", err)
	}
	if mariaDiag.Dialect != database.DialectMariaDB || mariaDiag.Version == "" || mysqlDiag.Version == mariaDiag.Version {
		t.Fatalf("unexpected MariaDB diagnostic result: %+v", mariaDiag)
	}

	// 2. Bad password returns sanitized DomainError without secret disclosure.
	badSecret := "wrong-db-pass-do-not-leak-999"
	badProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:     "bad-creds",
		Dialect:  "mysql",
		Host:     "127.0.0.1",
		Port:     mysqlPort,
		TLSMode:  "preferred",
		Username: "dbm_viewer",
		Password: badSecret,
		ReadOnly: true,
	})
	if err != nil {
		t.Fatalf("create badCreds profile failed: %v", err)
	}
	_, err = poolReg.Diagnose(ctx, admin, badProf.ID)
	domErr, ok := database.AsDomainError(err)
	if !ok || domErr.Code != database.ErrPermissionDenied {
		t.Fatalf("bad password got err=%v, want DomainError(%s)", err, database.ErrPermissionDenied)
	}
	if strings.Contains(domErr.Message, badSecret) {
		t.Fatalf("DomainError.Message leaked credential: %q", domErr.Message)
	}

	// 3. Strict verify_full TLS rejects disposable non-TLS MariaDB endpoint.
	strictTLSProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:     "mariadb-strict-tls",
		Dialect:  "mariadb",
		Host:     "127.0.0.1",
		Port:     mariaPort,
		TLSMode:  "verify_full",
		Username: "dbm_viewer",
		Password: "dev-only-viewer-pass",
		ReadOnly: true,
	})
	if err != nil {
		t.Fatalf("create strictTLS profile failed: %v", err)
	}
	_, tlsErr := poolReg.Diagnose(ctx, admin, strictTLSProf.ID)
	domTLSErr, ok := database.AsDomainError(tlsErr)
	if !ok || domTLSErr.Code != database.ErrConnectionUnavailable {
		t.Fatalf("verify_full against non-TLS MariaDB got err=%v, want DomainError(%s)", tlsErr, database.ErrConnectionUnavailable)
	}

	// 4. Schema discovery, TTL cache, lazy metadata, unusual identifiers, composite PKs/FKs, views.
	schemaSvc := schema.NewService(poolReg, 5*time.Minute, nowFn)

	for _, tc := range []struct {
		label     string
		profileID string
	}{
		{"mysql", mysqlProf.ID},
		{"mariadb", mariaProf.ID},
	} {
		schemas, cached, err := schemaSvc.ListSchemas(ctx, admin, tc.profileID, false)
		if err != nil {
			t.Fatalf("%s ListSchemas failed: %v", tc.label, err)
		}
		if cached {
			t.Fatalf("%s first ListSchemas unexpectedly reported cached=true", tc.label)
		}
		foundSandbox := false
		for _, s := range schemas {
			if s.Name == "dbmanager_sandbox" {
				foundSandbox = true
				break
			}
		}
		if !foundSandbox {
			t.Fatalf("%s schemas did not include dbmanager_sandbox: %+v", tc.label, schemas)
		}

		_, cached2, err := schemaSvc.ListSchemas(ctx, admin, tc.profileID, false)
		if err != nil || !cached2 {
			t.Fatalf("%s second ListSchemas expected cached=true err=nil, got cached=%v err=%v", tc.label, cached2, err)
		}
		_, cachedRefresh, err := schemaSvc.ListSchemas(ctx, admin, tc.profileID, true)
		if err != nil || cachedRefresh {
			t.Fatalf("%s forced refresh ListSchemas expected cached=false err=nil, got cached=%v err=%v", tc.label, cachedRefresh, err)
		}

		tables, _, err := schemaSvc.ListTables(ctx, admin, tc.profileID, "dbmanager_sandbox", true)
		if err != nil {
			t.Fatalf("%s ListTables failed: %v", tc.label, err)
		}
		tableMap := make(map[string]bool, len(tables))
		for _, tbl := range tables {
			tableMap[tbl.Name] = true
			if tbl.RowCountExact {
				t.Fatalf("%s table %q reported RowCountExact=true; only metadata estimates are permitted", tc.label, tbl.Name)
			}
		}
		for _, expected := range []string{"customers", "orders", "order_items", "audit log 2026", "active_customer_orders"} {
			if !tableMap[expected] {
				t.Fatalf("%s ListTables missing %q in %+v", tc.label, expected, tables)
			}
		}

		// Inspect composite PK & FK on order_items.
		meta, _, err := schemaSvc.GetTableMetadata(ctx, admin, tc.profileID, "dbmanager_sandbox", "order_items", true)
		if err != nil {
			t.Fatalf("%s GetTableMetadata(order_items) failed: %v", tc.label, err)
		}
		if len(meta.Columns) < 5 {
			t.Fatalf("%s order_items unexpected columns: %+v", tc.label, meta.Columns)
		}
		hasCompositePK := false
		for _, idx := range meta.Indexes {
			if idx.IsPrimary && len(idx.Columns) == 2 && idx.Columns[0] == "order_id" && idx.Columns[1] == "line_no" {
				hasCompositePK = true
				break
			}
		}
		if !hasCompositePK {
			t.Fatalf("%s order_items missing composite PK (order_id, line_no): %+v", tc.label, meta.Indexes)
		}
		if len(meta.ForeignKeys) == 0 || meta.ForeignKeys[0].ReferencedTable != "orders" {
			t.Fatalf("%s order_items missing FK to orders: %+v", tc.label, meta.ForeignKeys)
		}

		// Inspect spaced identifier table & view metadata.
		if oddMeta, _, err := schemaSvc.GetTableMetadata(ctx, admin, tc.profileID, "dbmanager_sandbox", "audit log 2026", true); err != nil || len(oddMeta.Columns) == 0 {
			t.Fatalf("%s GetTableMetadata(audit log 2026) failed: meta=%+v err=%v", tc.label, oddMeta, err)
		}
		if viewMeta, _, err := schemaSvc.GetTableMetadata(ctx, admin, tc.profileID, "dbmanager_sandbox", "active_customer_orders", true); err != nil || viewMeta.Table.Type != "VIEW" {
			t.Fatalf("%s GetTableMetadata(active_customer_orders) failed: meta=%+v err=%v", tc.label, viewMeta, err)
		}
	}

	// 5. Privileges-aware schema filtering using dbm_restricted (SELECT on customers only).
	restrictedProf, err := connSvc.Create(ctx, admin, connections.CreateInput{
		Name:            "mysql-restricted",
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
	restrictedTables, _, err := schemaSvc.ListTables(ctx, admin, restrictedProf.ID, "dbmanager_sandbox", true)
	if err != nil {
		t.Fatalf("restricted ListTables failed: %v", err)
	}
	if len(restrictedTables) != 1 || restrictedTables[0].Name != "customers" {
		t.Fatalf("expected dbm_restricted to see ONLY [customers], got %+v", restrictedTables)
	}

	// 6. PoolRegistry MaxGlobal capacity enforcement, EvictIdle, and CloseAll.
	capReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPol,
		MaxPerProfile: 1,
		MaxGlobal:     1,
		IdleTTL:       1 * time.Minute,
		SweepInterval: time.Hour,
		Now:           nowFn,
	})
	defer capReg.CloseAll()

	db1, _, err := capReg.GetOrOpen(ctx, admin, mysqlProf.ID, connections.PoolModeRead)
	if err != nil {
		t.Fatalf("capReg GetOrOpen #1 failed: %v", err)
	}
	checkedOut, err := db1.Conn(ctx)
	if err != nil {
		t.Fatalf("db1.Conn failed: %v", err)
	}
	if _, _, err := capReg.GetOrOpen(ctx, admin, mariaProf.ID, connections.PoolModeRead); !errors.Is(err, connections.ErrPoolCapacityReached) {
		_ = checkedOut.Close()
		t.Fatalf("capReg GetOrOpen #2 with active conn got err=%v, want ErrPoolCapacityReached", err)
	}
	if err := checkedOut.Close(); err != nil {
		t.Fatalf("checkedOut.Close failed: %v", err)
	}

	clockOffsetNanos.Store(int64(2 * time.Minute))
	evicted := capReg.EvictIdle()
	if evicted != 1 || capReg.PoolCount() != 0 {
		t.Fatalf("EvictIdle expected 1 evicted & 0 remaining, got evicted=%d count=%d", evicted, capReg.PoolCount())
	}
	capReg.CloseAll()
	if capReg.PoolCount() != 0 {
		t.Fatalf("CloseAll left %d pools open", capReg.PoolCount())
	}
}
