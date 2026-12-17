// Command benchseed populates disposable synthetic datasets (100k, 1M, optional 10M/100M,
// wide columns, large cells, and keyless tables) for Phase 3 benchmark verification.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/policy"
)

func main() {
	var (
		host          = flag.String("host", "127.0.0.1", "Target DB host")
		port          = flag.Int("port", 13306, "Target DB port")
		user          = flag.String("user", "root", "Target DB user")
		password      = flag.String("password", "", "Target DB password (or DB_ROOT_PASSWORD env)")
		database      = flag.String("database", "dbmanager_sandbox", "Target database schema")
		tiers         = flag.String("tiers", "100k,1m", "Comma-separated row tiers: 100k, 1m, 10m, 100m")
		wideCols      = flag.Int("wide-cols", 250, "Number of columns in bench_wide_cols")
		wideRows      = flag.Int("wide-rows", 500, "Number of rows in bench_wide_cols")
		largeRows     = flag.Int("large-rows", 120, "Number of rows in bench_large_cells")
		largeCellSize = flag.Int("large-cell-bytes", 65536, "Size in bytes for large text/binary cells")
		transfer      = flag.Bool("transfer-fixtures", false, "Create the disposable Phase 7 bulk export and import tables")
		keylessRows   = flag.Int("keyless-rows", 10000, "Number of rows in bench_keyless_10k")
	)
	flag.Parse()

	pw := *password
	if pw == "" {
		pw = os.Getenv("DB_ROOT_PASSWORD")
	}
	if pw == "" {
		pw = "dev-only-root-pass"
	}

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowLoopback: true,
		AllowedCIDRs:  []string{"127.0.0.1/32"},
		AllowedPorts:  []int{*port},
	})
	if err != nil {
		log.Fatalf("init policy: %v", err)
	}

	db, err := mysql.OpenDB(mysql.OpenConfig{
		Host:         *host,
		Port:         *port,
		Username:     *user,
		Password:     pw,
		Database:     *database,
		TLSMode:      "preferred",
		NetPolicy:    netPol,
		DialTimeout:  10 * time.Second,
		ReadTimeout:  120 * time.Second,
		WriteTimeout: 120 * time.Second,
	})
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("ping db: %v", err)
	}

	qDB, err := mysql.QuoteIdentifier(*database)
	if err != nil {
		log.Fatalf("quote database: %v", err)
	}

	for _, rawTier := range strings.Split(*tiers, ",") {
		tier := strings.ToLower(strings.TrimSpace(rawTier))
		if tier == "" {
			continue
		}
		targetRows, tableName, err := parseTier(tier)
		if err != nil {
			log.Fatalf("%v", err)
		}
		if err := seedEventTier(ctx, db, qDB, tableName, targetRows); err != nil {
			log.Fatalf("seed tier %s: %v", tier, err)
		}
	}

	if *wideCols > 0 && *wideRows > 0 {
		if err := seedWideTable(ctx, db, qDB, *wideCols, *wideRows); err != nil {
			log.Fatalf("seed wide table: %v", err)
		}
	}

	if *largeRows > 0 && *largeCellSize > 0 {
		if err := seedLargeCellTable(ctx, db, qDB, *largeRows, *largeCellSize); err != nil {
			log.Fatalf("seed large cell table: %v", err)
		}
	}

	if *keylessRows > 0 {
		if err := seedKeylessTable(ctx, db, qDB, *keylessRows); err != nil {
			log.Fatalf("seed keyless table: %v", err)
		}
	}

	if *transfer {
		if err := seedTransferTables(ctx, db, qDB); err != nil {
			log.Fatalf("seed transfer tables: %v", err)
		}
	}
	log.Printf("Synthetic dataset generation finished cleanly in %s", *database)
}

func parseTier(tier string) (int64, string, error) {
	switch tier {
	case "100k":
		return 100_000, "bench_events_100k", nil
	case "1m":
		return 1_000_000, "bench_events_1m", nil
	case "10m":
		return 10_000_000, "bench_events_10m", nil
	case "100m":
		return 100_000_000, "bench_events_100m", nil
	default:
		return 0, "", fmt.Errorf("unsupported tier %q (expected 100k, 1m, 10m, 100m)", tier)
	}
}

func seedEventTier(ctx context.Context, db *sql.DB, qDB, tableName string, total int64) error {
	start := time.Now()
	qTbl, err := mysql.QuoteIdentifier(tableName)
	if err != nil {
		return err
	}
	fq := qDB + "." + qTbl

	ddlDrop := fmt.Sprintf("DROP TABLE IF EXISTS %s", fq)
	if _, err := db.ExecContext(ctx, ddlDrop); err != nil {
		return err
	}
	ddlCreate := fmt.Sprintf(`
CREATE TABLE %s (
	id BIGINT UNSIGNED NOT NULL,
	tenant_id INT UNSIGNED NOT NULL,
	status VARCHAR(16) NOT NULL,
	amount_cents BIGINT NOT NULL,
	note VARCHAR(64) NOT NULL,
	PRIMARY KEY (id),
	KEY idx_status_id (status, id),
	KEY idx_tenant_id (tenant_id, id)
) ENGINE=InnoDB`, fq)
	if _, err := db.ExecContext(ctx, ddlCreate); err != nil {
		return err
	}

	const batchSize = 5000
	statuses := []string{"paid", "pending", "cancelled"}
	stmtPrefix := fmt.Sprintf("INSERT INTO %s (id, tenant_id, status, amount_cents, note) VALUES ", fq)

	var inserted int64
	for inserted < total {
		count := int64(batchSize)
		if total-inserted < count {
			count = total - inserted
		}
		var sb strings.Builder
		sb.WriteString(stmtPrefix)
		args := make([]any, 0, int(count)*5)
		for i := int64(0); i < count; i++ {
			id := inserted + i + 1
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?,?,?,?,?)")
			status := statuses[id%3]
			tenant := uint32((id % 50) + 1)
			amount := (id%10000)*15 + 100
			note := "synth-" + strconv.FormatInt(id, 10)
			args = append(args, id, tenant, status, amount, note)
		}
		if _, err := db.ExecContext(ctx, sb.String(), args...); err != nil {
			return err
		}
		inserted += count
	}
	_, _ = db.ExecContext(ctx, fmt.Sprintf("ANALYZE TABLE %s", fq))
	log.Printf("Seeded %s (%d rows) in %s", tableName, total, time.Since(start).Round(time.Millisecond))
	return nil
}

func seedWideTable(ctx context.Context, db *sql.DB, qDB string, cols, rows int) error {
	start := time.Now()
	fq := qDB + ".`bench_wide_cols`"
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+fq); err != nil {
		return err
	}
	var createSB strings.Builder
	createSB.WriteString("CREATE TABLE " + fq + " (id BIGINT UNSIGNED NOT NULL")
	colNames := make([]string, 0, cols+1)
	colNames = append(colNames, "id")
	for c := 1; c <= cols; c++ {
		name := fmt.Sprintf("col_%03d", c)
		colNames = append(colNames, name)
		switch c % 3 {
		case 0:
			createSB.WriteString(", `" + name + "` INT NOT NULL")
		case 1:
			createSB.WriteString(", `" + name + "` TEXT NOT NULL")
		default:
			createSB.WriteString(", `" + name + "` VARCHAR(16) CHARACTER SET ascii NOT NULL")
		}
	}
	createSB.WriteString(", PRIMARY KEY (id)) ENGINE=InnoDB")
	if _, err := db.ExecContext(ctx, createSB.String()); err != nil {
		return err
	}

	batchSize := 50
	if cols > 200 {
		batchSize = 25
	}
	prefix := "INSERT INTO " + fq + " (`" + strings.Join(colNames, "`,`") + "`) VALUES "
	for base := 0; base < rows; base += batchSize {
		n := batchSize
		if rows-base < n {
			n = rows - base
		}
		var sb strings.Builder
		sb.WriteString(prefix)
		args := make([]any, 0, n*(cols+1))
		singleRowPH := "(" + strings.TrimSuffix(strings.Repeat("?,", cols+1), ",") + ")"
		for r := 0; r < n; r++ {
			id := int64(base + r + 1)
			if r > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(singleRowPH)
			args = append(args, id)
			for c := 1; c <= cols; c++ {
				if c%3 == 0 {
					args = append(args, int(id*1000+int64(c)))
				} else {
					args = append(args, fmt.Sprintf("r%d_c%d", id, c))
				}
			}
		}
		if _, err := db.ExecContext(ctx, sb.String(), args...); err != nil {
			return err
		}
	}
	_, _ = db.ExecContext(ctx, "ANALYZE TABLE "+fq)
	log.Printf("Seeded bench_wide_cols (%d cols x %d rows) in %s", cols, rows, time.Since(start).Round(time.Millisecond))
	return nil
}

func seedLargeCellTable(ctx context.Context, db *sql.DB, qDB string, rows, sizeBytes int) error {
	start := time.Now()
	fq := qDB + ".`bench_large_cells`"
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+fq); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`
CREATE TABLE %s (
	id BIGINT UNSIGNED NOT NULL,
	label VARCHAR(64) NOT NULL,
	big_text MEDIUMTEXT NOT NULL,
	big_bin MEDIUMBLOB NOT NULL,
	PRIMARY KEY (id)
) ENGINE=InnoDB`, fq)); err != nil {
		return err
	}

	bigText := strings.Repeat("X", sizeBytes)
	bigBin := make([]byte, sizeBytes)
	for i := range bigBin {
		bigBin[i] = byte(i & 0xFF)
	}

	const batchSize = 20
	prefix := "INSERT INTO " + fq + " (id, label, big_text, big_bin) VALUES "
	for base := 0; base < rows; base += batchSize {
		n := batchSize
		if rows-base < n {
			n = rows - base
		}
		var sb strings.Builder
		sb.WriteString(prefix)
		args := make([]any, 0, n*4)
		for r := 0; r < n; r++ {
			id := int64(base + r + 1)
			if r > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?,?,?,?)")
			args = append(args, id, fmt.Sprintf("large-row-%d", id), bigText, bigBin)
		}
		if _, err := db.ExecContext(ctx, sb.String(), args...); err != nil {
			return err
		}
	}
	_, _ = db.ExecContext(ctx, "ANALYZE TABLE "+fq)
	log.Printf("Seeded bench_large_cells (%d rows x %d B text+bin) in %s", rows, sizeBytes, time.Since(start).Round(time.Millisecond))
	return nil
}

func seedKeylessTable(ctx context.Context, db *sql.DB, qDB string, total int) error {
	start := time.Now()
	fq := qDB + ".`bench_keyless_10k`"
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+fq); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`
CREATE TABLE %s (
	category VARCHAR(32) NOT NULL,
	val INT NOT NULL,
	note VARCHAR(64) NOT NULL
) ENGINE=InnoDB`, fq)); err != nil {
		return err
	}

	const batchSize = 2000
	prefix := "INSERT INTO " + fq + " (category, val, note) VALUES "
	for base := 0; base < total; base += batchSize {
		n := batchSize
		if total-base < n {
			n = total - base
		}
		var sb strings.Builder
		sb.WriteString(prefix)
		args := make([]any, 0, n*3)
		for i := 0; i < n; i++ {
			idx := base + i + 1
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?,?,?)")
			args = append(args, fmt.Sprintf("cat-%d", idx%25), idx%500, fmt.Sprintf("keyless-%d", idx))
		}
		if _, err := db.ExecContext(ctx, sb.String(), args...); err != nil {
			return err
		}
	}
	_, _ = db.ExecContext(ctx, "ANALYZE TABLE "+fq)
	log.Printf("Seeded bench_keyless_10k (%d rows) in %s", total, time.Since(start).Round(time.Millisecond))
	return nil
}

func seedTransferTables(ctx context.Context, db *sql.DB, qDB string) error {
	exportTable := qDB + ".`bench_export`"
	importTable := qDB + ".`bench_import`"
	statements := []string{
		"DROP TABLE IF EXISTS " + exportTable + ", " + importTable,
		"CREATE TABLE " + exportTable + " (id INT UNSIGNED NOT NULL PRIMARY KEY, payload TEXT NOT NULL) ENGINE=InnoDB",
		"CREATE TABLE " + importTable + " (id INT UNSIGNED NOT NULL PRIMARY KEY, payload VARCHAR(120) NOT NULL) ENGINE=InnoDB",
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	const batchSize = 1000
	placeholders := strings.TrimSuffix(strings.Repeat("(?,REPEAT(?,?)),", batchSize), ",")
	statement := "INSERT INTO " + exportTable + " (id,payload) VALUES " + placeholders
	args := make([]any, batchSize*3)
	for batch := range 10 {
		for i := range batchSize {
			args[i*3] = batch*batchSize + i + 1
			args[i*3+1] = "x"
			args[i*3+2] = 3200
		}
		if _, err := db.ExecContext(ctx, statement, args...); err != nil {
			return err
		}
	}
	log.Printf("Seeded bench_export (10000 rows x 3200 bytes) and empty bench_import")
	return nil
}
