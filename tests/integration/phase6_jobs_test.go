package integration

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/app"
	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/go-sql-driver/mysql"
)

const phase6Schema = "dbmanager_sandbox"
const phase6Password = "phase6-integration-password"
const phase6Bootstrap = "phase6-integration-bootstrap-secret"

type transferClient struct {
	t    *testing.T
	http *http.Client
	base string
	csrf string
}

func newTransferClient(t *testing.T, server *httptest.Server) *transferClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 12 * time.Second}
	return &transferClient{t: t, http: client, base: server.URL + "/api/v1"}
}

func (c *transferClient) request(method, path, contentType string, body io.Reader) *http.Response {
	c.t.Helper()
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

func (c *transferClient) jsonCall(method, path string, input any, status int, output any) {
	c.t.Helper()
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			c.t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	expectTransferResponse(c.t, c.request(method, path, "application/json", body), status, output)
}

func expectTransferResponse(t *testing.T, resp *http.Response, status int, output any) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != status {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		t.Fatalf("%s %s: got %d, want %d: %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, status, raw)
	}
	if output != nil {
		if err := json.NewDecoder(resp.Body).Decode(output); err != nil {
			t.Fatalf("decode %s: %v", resp.Request.URL.Path, err)
		}
	}
}

func (c *transferClient) login(path, username string) {
	c.t.Helper()
	var auth struct {
		CSRF string `json:"csrf_token"`
	}
	c.jsonCall(http.MethodGet, "/auth/csrf", nil, 200, &auth)
	c.csrf = auth.CSRF
	in := map[string]string{"username": username, "display_name": username, "password": phase6Password}
	status := 200
	if path == "/setup" {
		in["bootstrap_secret"] = phase6Bootstrap
		status = 201
	}
	c.jsonCall(http.MethodPost, path, in, status, &auth)
	c.csrf = auth.CSRF
}

func (c *transferClient) target(port int, dialect string) string {
	c.t.Helper()
	var response struct {
		Connection struct {
			ID string `json:"id"`
		} `json:"connection"`
	}
	c.jsonCall(http.MethodPost, "/connections", map[string]any{
		"name": "phase6-" + dialect, "dialect": dialect, "host": "127.0.0.1", "port": port, "default_database": phase6Schema,
		"tls_mode": "preferred", "username": "dbm_viewer", "password": "dev-only-viewer-pass", "read_only": false,
		"write_username": "dbm_operator", "write_password": "dev-only-operator-pass",
	}, 201, &response)
	if response.Connection.ID == "" {
		c.t.Fatal("create connection did not return an ID")
	}
	return response.Connection.ID
}

func (c *transferClient) export(conn, table, format, mode, scope string) jobs.View {
	c.t.Helper()
	var job jobs.View
	c.jsonCall(http.MethodPost, "/exports", jobs.ExportRequest{
		Target: jobs.Target{ConnectionID: conn, Schema: phase6Schema, Table: table},
		Format: format, CSVMode: mode, Scope: scope,
	}, 202, &job)
	if job.ID == "" {
		c.t.Fatal("export did not return an ID")
	}
	return job
}

func (c *transferClient) importCSV(path, conn, table, mode, encoding, content string, mapping map[string]string, status int, output any) {
	c.t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	options, err := json.Marshal(jobs.ImportRequest{
		Target: jobs.Target{ConnectionID: conn, Schema: phase6Schema, Table: table},
		Mode:   mode, Encoding: encoding, Mapping: mapping,
	})
	if err != nil {
		c.t.Fatal(err)
	}
	if err = writer.WriteField("options", string(options)); err != nil {
		c.t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", "transfer.csv")
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err = io.WriteString(part, content); err != nil {
		c.t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		c.t.Fatal(err)
	}
	expectTransferResponse(c.t, c.request(http.MethodPost, path, writer.FormDataContentType(), &body), status, output)
}

func (c *transferClient) wait(id string, done func(jobs.View) bool) jobs.View {
	c.t.Helper()
	end := time.Now().Add(15 * time.Second)
	var job jobs.View
	for time.Now().Before(end) {
		c.jsonCall(http.MethodGet, "/jobs/"+id, nil, 200, &job)
		if done(job) {
			return job
		}
		time.Sleep(100 * time.Millisecond)
	}
	c.t.Fatalf("timed out waiting for job %s: %+v", id, job)
	return job
}

func (c *transferClient) finished(id string, status storage.JobStatus) jobs.View {
	c.t.Helper()
	result := c.wait(id, func(view jobs.View) bool { return !view.Active() })
	if result.Status != status {
		c.t.Fatalf("job %s: got %+v, expected status %s", id, result, status)
	}
	return result
}

func (c *transferClient) download(id string) []byte {
	c.t.Helper()
	resp := c.request(http.MethodGet, "/jobs/"+id+"/download", "", nil)
	if resp.StatusCode != 200 {
		expectTransferResponse(c.t, resp, 200, nil)
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		resp.Header.Get("Cache-Control") != "no-store" {
		c.t.Fatalf("unsafe artifact headers: %v", resp.Header)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		c.t.Fatal(err)
	}
	return raw
}

func (c *transferClient) event(id string) jobs.View {
	c.t.Helper()
	resp := c.request(http.MethodGet, "/jobs/"+id+"/events", "", nil)
	if resp.StatusCode != 200 {
		expectTransferResponse(c.t, resp, 200, nil)
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		c.t.Fatalf("SSE content-type: %v", resp.Header)
	}
	scanner := bufio.NewScanner(resp.Body)
	var kind string
	for scanner.Scan() {
		line := scanner.Text()
		if value, ok := strings.CutPrefix(line, "event: "); ok {
			kind = value
		}
		if raw, ok := strings.CutPrefix(line, "data: "); ok && kind == "job" {
			var view jobs.View
			if err := json.Unmarshal([]byte(raw), &view); err != nil || view.ID != id {
				c.t.Fatalf("invalid job event %q: %v", raw, err)
			}
			return view
		}
	}
	c.t.Fatalf("stream ended without a current snapshot: %v", scanner.Err())
	return jobs.View{}
}

func transferFixture(t *testing.T, port int, replay bool) *sql.DB {
	t.Helper()
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.DBName = "dbm_transfer_fixture", "dev-only-transfer-fixture-pass", "tcp", "127.0.0.1:"+strconv.Itoa(port), phase6Schema
	cfg.Timeout = 5 * time.Second
	cfg.MultiStatements = replay
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func transferExec(t *testing.T, db *sql.DB, statement string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, statement, args...); err != nil {
		t.Fatalf("synthetic fixture step failed: %v", err)
	}
}

func transferServer(t *testing.T, dataDir string, port int) (*httptest.Server, func()) {
	t.Helper()
	env := map[string]string{
		"APP_DATA_DIR": dataDir, "APP_BOOTSTRAP_SECRET": phase6Bootstrap,
		"APP_MASTER_KEY":     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"APP_SECURE_COOKIES": "false", "APP_ALLOW_LOOPBACK_DB": "true",
		"APP_ALLOWED_DB_PORTS": strconv.Itoa(port), "APP_JOB_ARTIFACT_TTL": "10s",
		"APP_JOB_SPOOL_BYTES": strconv.Itoa(48 << 20), "APP_JOB_UPLOAD_BYTES": strconv.Itoa(1 << 20),
		"APP_RATE_LIMIT_RPS": "100", "APP_RATE_LIMIT_BURST": "200",
	}
	cfg, err := config.LoadFromLookup(func(key string) (string, bool) { v, ok := env[key]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	application, err := app.New(context.Background(), cfg, observability.NewLogger("error", "json", os.Stderr), nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(application.Handler())
	closed := false
	close := func() {
		if closed {
			return
		}
		closed = true
		server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := application.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(close)
	return server, close
}

func TestPhase6LiveTransferMatrix(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") != "1" {
		t.Skip("set DB_INTEGRATION=1 to use disposable MySQL and MariaDB")
	}
	for _, target := range []struct {
		dialect string
		port    int
	}{
		{"mysql", envPort("TEST_MYSQL_PORT", 13306)},
		{"mariadb", envPort("TEST_MARIADB_PORT", 13307)},
	} {
		t.Run(target.dialect, func(t *testing.T) {
			dataDir := t.TempDir()
			server, close := transferServer(t, dataDir, target.port)
			admin := newTransferClient(t, server)
			admin.login("/setup", "phase6admin")
			conn := admin.target(target.port, target.dialect)
			db := transferFixture(t, target.port, false)
			var version string
			if err := db.QueryRow("SELECT VERSION()").Scan(&version); err != nil {
				t.Fatal(err)
			}
			t.Logf("disposable %s target version: %s", target.dialect, version)
			transferFormats(t, admin, conn, db, target.port)
			transferImportFailures(t, admin, conn, db)
			if target.dialect == "mysql" {
				transferResourceBounds(t, admin, conn, db, dataDir)
				transferLifecycle(t, admin, conn, db, dataDir, target.port, close)
			}
		})
	}
}

func transferFormats(t *testing.T, c *transferClient, conn string, db *sql.DB, port int) {
	t.Helper()
	transferExec(t, db, "DROP TABLE IF EXISTS phase6_source,phase6_copy")
	transferExec(t, db, "CREATE TABLE phase6_source (id BIGINT UNSIGNED NOT NULL PRIMARY KEY, note TEXT NULL, payload BLOB, amount DECIMAL(28,8), mask BIT(8)) ENGINE=InnoDB")
	transferExec(t, db, "CREATE TABLE phase6_copy LIKE phase6_source")
	transferExec(t, db, "INSERT INTO phase6_source VALUES (?,?,?,?,CAST(? AS UNSIGNED)),(?,?,?,?,CAST(? AS UNSIGNED)),(?,?,?,?,CAST(? AS UNSIGNED))",
		"18446744073709551613", "=1+1", []byte{0, 255, 128}, "9876543210987654321.12345678", 165,
		"18446744073709551614", "café, \"quoted\"\r\nsecond\nthird", []byte{}, "0.00000001", 0,
		"18446744073709551615", nil, nil, "-1.00000001", nil)

	raw := c.finished(c.export(conn, "phase6_source", "csv", "raw", "").ID, storage.JobCompleted)
	file := c.download(raw.ID)
	rows, err := csv.NewReader(bytes.NewReader(file)).ReadAll()
	if err != nil || len(rows) != 4 || raw.ProcessedRows != 3 {
		t.Fatalf("raw CSV: rows=%v, job=%+v, err=%v", rows, raw, err)
	}
	var preview jobs.Preview
	c.importCSV("/imports/preview", conn, "phase6_copy", "", "raw", string(file), nil, 200, &preview)
	if len(preview.Headers) != 5 || len(preview.Sample) != 3 || preview.Mapping["note"] != "note" {
		t.Fatalf("preview did not map and sample exported fields: %+v", preview)
	}
	var importing jobs.View
	c.importCSV("/imports", conn, "phase6_copy", "transactional", "raw", string(file), preview.Mapping, 202, &importing)
	imported := c.finished(importing.ID, storage.JobCompleted)
	if imported.CommittedRows != 3 || imported.RejectedRows != 0 {
		t.Fatalf("round trip tallies: %+v", imported)
	}
	var count int
	err = db.QueryRow(`SELECT COUNT(*) FROM phase6_source AS s INNER JOIN phase6_copy AS c
		ON s.id=c.id WHERE CAST(s.note AS BINARY) <=> CAST(c.note AS BINARY)
		AND s.payload <=> c.payload AND s.amount <=> c.amount AND s.mask <=> c.mask`).Scan(&count)
	if err != nil || count != 3 {
		t.Fatalf("round trip changed Unicode/CRLF/binary/null/numeric values: %d, %v", count, err)
	}

	safe := c.finished(c.export(conn, "phase6_source", "csv", "spreadsheet", "").ID, storage.JobCompleted)
	safeRows, err := csv.NewReader(bytes.NewReader(c.download(safe.ID))).ReadAll()
	if err != nil || len(safeRows) != 4 {
		t.Fatalf("spreadsheet CSV: %v, %v", safeRows, err)
	}
	mitigated := false
	for _, row := range safeRows[1:] {
		if strings.HasSuffix(row[1], "=1+1") && row[1] != "=1+1" {
			mitigated = true
		}
	}
	if !mitigated {
		t.Fatal("spreadsheet mode left a formula cell unprotected")
	}

	jsonl := c.finished(c.export(conn, "phase6_source", "jsonl", "", "").ID, storage.JobCompleted)
	lines := bytes.Split(bytes.TrimSpace(c.download(jsonl.ID)), []byte("\n"))
	if len(lines) != 4 {
		t.Fatalf("expected metadata + 3 JSON Lines records, got %d lines", len(lines))
	}
	for _, line := range lines {
		if !json.Valid(line) {
			t.Fatalf("invalid JSON Lines record: %s", line)
		}
	}
	joined := bytes.Join(lines, nil)
	if !bytes.Contains(joined, []byte(`"18446744073709551615"`)) ||
		!bytes.Contains(joined, []byte("AP+A")) {
		t.Fatalf("JSON Lines lost uint64 or binary representation: %s", joined)
	}

	ddl := c.finished(c.export(conn, "phase6_source", "sql", "", "schema").ID, storage.JobCompleted)
	definition := c.download(ddl.ID)
	if !bytes.Contains(definition, []byte("CREATE TABLE")) || bytes.Contains(definition, []byte("INSERT INTO")) {
		t.Fatalf("schema-only SQL file: %s", definition)
	}
	dump := c.finished(c.export(conn, "phase6_source", "sql", "", "schema_and_data").ID, storage.JobCompleted)
	withData := c.download(dump.ID)
	if !bytes.Contains(withData, []byte("CREATE TABLE")) ||
		bytes.Count(withData, []byte("INSERT INTO")) < 1 ||
		bytes.Contains(withData, []byte("18446744073709551615.000")) {
		t.Fatalf("limited SQL file: %s", withData)
	}
	replaySQLFixture(t, port, withData)
}

func replaySQLFixture(t *testing.T, port int, dump []byte) {
	t.Helper()
	// The script comes exclusively from the synthetic table above and replays
	// into a separate table on the same disposable engine.
	const source = "`phase6_source`"
	if bytes.Count(dump, []byte(source)) != 4 {
		t.Fatalf("expected one CREATE and three INSERTs for the fixture: %s", dump)
	}
	db := transferFixture(t, port, true)
	transferExec(t, db, "DROP TABLE IF EXISTS phase6_replayed")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var before, after string
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.sql_mode").Scan(&before); err != nil {
		t.Fatal(err)
	}
	statement := strings.ReplaceAll(string(dump), source, "`phase6_replayed`")
	if _, err := conn.ExecContext(ctx, statement); err != nil {
		t.Fatalf("generated SQL could not replay on its source dialect: %v", err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.sql_mode").Scan(&after); err != nil || before != after {
		t.Fatalf("SQL replay changed the session SQL mode: %q -> %q (%v)", before, after, err)
	}
	var count, identical int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(
		(CAST(s.note AS BINARY) <=> CAST(r.note AS BINARY))
		AND (s.payload <=> r.payload) AND (s.amount <=> r.amount) AND (s.mask <=> r.mask)
	), 0) FROM phase6_replayed AS r LEFT JOIN phase6_source AS s ON s.id=r.id`).Scan(&count, &identical); err != nil ||
		count != 3 || identical != 3 {
		t.Fatalf("SQL replay changed uint64, Unicode, CRLF, BLOB, DECIMAL, BIT, or NULL: total=%d identical=%d err=%v", count, identical, err)
	}
}

func transferImportFailures(t *testing.T, c *transferClient, conn string, db *sql.DB) {
	t.Helper()
	transferExec(t, db, "DROP TABLE IF EXISTS phase6_import")
	transferExec(t, db, "CREATE TABLE phase6_import (id INT NOT NULL PRIMARY KEY, note VARCHAR(32) NOT NULL) ENGINE=InnoDB")

	mapping := map[string]string{"key": "id", "text": "note"}
	c.importCSV("/imports/preview", conn, "phase6_import", "", "plain", "key,key\n1,x\n", nil, 400, nil)
	c.importCSV("/imports/preview", conn, "phase6_import", "", "plain", "key,text\n1,"+strings.Repeat("x", 1<<20), nil, 413, nil)
	var transactional jobs.View
	c.importCSV("/imports", conn, "phase6_import", "transactional", "plain", "key,text\n1,sensitive-fixture\n1,phase6-sensitive-duplicate-value\n", mapping, 202, &transactional)
	rolledBack := c.finished(transactional.ID, storage.JobFailed)
	if rolledBack.CommittedRows != 0 || rolledBack.RejectedRows != 1 || !rolledBack.DownloadAvailable {
		t.Fatalf("expected a rejected row, rollback and report: %+v", rolledBack)
	}
	report := c.download(rolledBack.ID)
	if len(report) == 0 || bytes.Contains(report, []byte("sensitive-fixture")) ||
		bytes.Contains(report, []byte("phase6-sensitive-duplicate-value")) {
		t.Fatalf("row-level report leaked row data or was empty: %s", report)
	}
	var rowCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM phase6_import").Scan(&rowCount); err != nil || rowCount != 0 {
		t.Fatalf("transactional import left %d target rows: %v", rowCount, err)
	}

	var content strings.Builder
	content.WriteString("key,text\n")
	for row := 1; row <= 101; row++ {
		fmt.Fprintf(&content, "%d,fixture\n", row)
	}
	content.WriteString("102,\"unterminated")
	var partial jobs.View
	c.importCSV("/imports", conn, "phase6_import", "partial", "plain", content.String(), mapping, 202, &partial)
	result := c.finished(partial.ID, storage.JobFailed)
	if result.CommittedRows != 100 {
		t.Fatalf("partial failure did not preserve exactly the first committed batch: %+v", result)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM phase6_import").Scan(&rowCount); err != nil || rowCount != 100 {
		t.Fatalf("partial mode left %d target rows: %v", rowCount, err)
	}
	cancelTransactionalImport(t, c, conn, db, mapping)
}

func cancelTransactionalImport(t *testing.T, c *transferClient, conn string, db *sql.DB, mapping map[string]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	blocker, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback()
	if _, err := blocker.ExecContext(ctx, "INSERT INTO phase6_import (id,note) VALUES (?,?)", 1100, "locked fixture row"); err != nil {
		t.Fatal(err)
	}
	var content strings.Builder
	content.WriteString("key,text\n")
	for id := 1000; id <= 1100; id++ {
		fmt.Fprintf(&content, "%d,transactional cancellation\n", id)
	}
	var job jobs.View
	c.importCSV("/imports", conn, "phase6_import", "transactional", "plain", content.String(), mapping, 202, &job)
	c.wait(job.ID, func(view jobs.View) bool {
		return view.Status == storage.JobRunning && view.ProcessedRows == 100
	})
	c.jsonCall(http.MethodPost, "/jobs/"+job.ID+"/cancel", nil, 200, nil)
	result := c.finished(job.ID, storage.JobCancelled)
	var rows int
	err = db.QueryRow("SELECT COUNT(*) FROM phase6_import WHERE id BETWEEN ? AND ?", 1000, 1099).Scan(&rows)
	if err != nil || rows != 0 || result.CommittedRows != 0 {
		t.Fatalf("cancelled transactional import left rows: count=%d job=%+v err=%v", rows, result, err)
	}
}

func transferResourceBounds(t *testing.T, c *transferClient, conn string, db *sql.DB, dataDir string) {
	t.Helper()
	transferExec(t, db, "DROP TABLE IF EXISTS phase6_large")
	transferExec(t, db, "CREATE TABLE phase6_large (id INT NOT NULL AUTO_INCREMENT PRIMARY KEY, content TEXT NOT NULL) ENGINE=InnoDB")
	transferExec(t, db, `INSERT INTO phase6_large(content)
		SELECT REPEAT('s',3200) FROM
		(SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
		  UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) AS a
		CROSS JOIN (SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
		  UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) AS b
		CROSS JOIN (SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
		  UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) AS c
		CROSS JOIN (SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4
		  UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) AS d`)

	runtime.GC()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	peak := baseline.HeapAlloc
	done := make(chan uint64, 1)
	stop := make(chan struct{})
	go func(sampleStop <-chan struct{}) {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		localPeak := baseline.HeapAlloc
		for {
			select {
			case <-sampleStop:
				done <- localPeak
				return
			case <-ticker.C:
				var mem runtime.MemStats
				runtime.ReadMemStats(&mem)
				localPeak = max(localPeak, mem.HeapAlloc)
			}
		}
	}(stop)
	defer func() {
		if stop != nil {
			close(stop)
			<-done
		}
	}()
	large := c.finished(c.export(conn, "phase6_large", "csv", "raw", "").ID, storage.JobCompleted)
	close(stop)
	stop = nil
	peak = max(peak, <-done)
	if large.ProcessedRows != 10000 || large.ProcessedBytes < 32_000_000 || peak-baseline.HeapAlloc > 24<<20 {
		t.Fatalf("large streaming export exceeded its live heap budget or lost data: job=%+v peak delta=%d", large, peak-baseline.HeapAlloc)
	}
	t.Logf("large CSV: %d rows, %d bytes, peak sampled heap delta %d bytes", large.ProcessedRows, large.ProcessedBytes, peak-baseline.HeapAlloc)

	for name, want := range map[string]os.FileMode{
		filepath.Join(dataDir, "spool"):                  0o700,
		filepath.Join(dataDir, "spool", large.ID+".out"): 0o600,
	} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("spool permissions for %s: got %o, want %o", filepath.Base(name), info.Mode().Perm(), want)
		}
	}

	respond := c.request(http.MethodGet, "/jobs/"+large.ID+"/download", "", nil)
	if respond.StatusCode != 200 {
		expectTransferResponse(t, respond, 200, nil)
	}
	defer respond.Body.Close()
	chunk := make([]byte, 32)
	if _, err := io.ReadFull(respond.Body, chunk); err != nil {
		t.Fatal(err)
	}
	// Keep the download unread while exercising real interactive browsing and a competing export.
	start := time.Now()
	c.jsonCall(http.MethodPost, "/connections/"+conn+"/browse",
		map[string]any{"schema": phase6Schema, "table": "phase6_source", "page_size": 2}, 200, nil)
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("interactive browse stalled during a download for %s", elapsed)
	}
	t.Logf("interactive browse while a download was paused: %s", elapsed)
	quota := c.finished(c.export(conn, "phase6_large", "jsonl", "", "").ID, storage.JobFailed)
	if quota.ErrorCode != "spool_quota" || quota.DownloadAvailable {
		t.Fatalf("quota should fail with no partial artifact: %+v", quota)
	}
	respond.Body.Close()

	remaining := c.wait(large.ID, func(view jobs.View) bool { return !view.DownloadAvailable })
	if remaining.Status != storage.JobCompleted {
		t.Fatalf("artifact expiry altered the terminal outcome: %+v", remaining)
	}
	expired := c.request(http.MethodGet, "/jobs/"+large.ID+"/download", "", nil)
	if expired.StatusCode != 404 && expired.StatusCode != 410 {
		expectTransferResponse(t, expired, 410, nil)
	}
	expired.Body.Close()
	end := time.Now().Add(12 * time.Second)
	for time.Now().Before(end) {
		files, err := filepath.Glob(filepath.Join(dataDir, "spool", large.ID+"*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("expired artifact remained on disk after the cleanup window")
}

func transferLifecycle(t *testing.T, c *transferClient, conn string, db *sql.DB, dataDir string, port int, stopServer func()) {
	t.Helper()
	var user struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	c.jsonCall(http.MethodPost, "/users",
		map[string]string{"username": "phase6viewer", "display_name": "Transfer viewer", "role": "viewer", "password": phase6Password}, 201, &user)
	if user.User.ID == "" {
		t.Fatal("create viewer did not return an ID")
	}
	path := "/connections/" + conn + "/grants"
	c.jsonCall(http.MethodPost, path, map[string]any{
		"user_id": user.User.ID, "access_level": "viewer", "allow_write": false,
	}, 200, nil)
	viewer := newTransferClient(t, &httptest.Server{URL: strings.TrimSuffix(c.base, "/api/v1")})
	viewer.login("/auth/login", "phase6viewer")
	anonymous := newTransferClient(t, &httptest.Server{URL: strings.TrimSuffix(c.base, "/api/v1")})
	anonymous.jsonCall(http.MethodGet, "/jobs", nil, 401, nil)
	token := viewer.csrf
	viewer.csrf = ""
	viewer.jsonCall(http.MethodPost, "/exports", jobs.ExportRequest{
		Target: jobs.Target{ConnectionID: conn, Schema: phase6Schema, Table: "phase6_source"},
		Format: "csv", CSVMode: "raw",
	}, 403, nil)
	viewer.csrf = token
	ownerJob := c.finished(c.export(conn, "phase6_source", "csv", "raw", "").ID, storage.JobCompleted)
	ranged, err := http.NewRequest(http.MethodGet, c.base+"/jobs/"+ownerJob.ID+"/download", nil)
	if err != nil {
		t.Fatal(err)
	}
	ranged.Header.Set("Range", "bytes=999999999-")
	invalidRange, err := c.http.Do(ranged)
	if err != nil {
		t.Fatal(err)
	}
	invalidRange.Body.Close()
	if invalidRange.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("an unsatisfiable download range removed no-store: status=%d", invalidRange.StatusCode)
	}
	var viewerJobs struct {
		Jobs []jobs.View `json:"jobs"`
	}
	viewer.jsonCall(http.MethodGet, "/jobs", nil, 200, &viewerJobs)
	if len(viewerJobs.Jobs) != 0 {
		t.Fatalf("viewer could list another owner's jobs: %+v", viewerJobs.Jobs)
	}
	for _, suffix := range []string{"", "/download", "/events"} {
		viewer.jsonCall(http.MethodGet, "/jobs/"+ownerJob.ID+suffix, nil, 404, nil)
	}
	viewer.jsonCall(http.MethodPost, "/jobs/"+ownerJob.ID+"/cancel", nil, 404, nil)
	viewer.importCSV("/imports/preview", conn, "phase6_import", "", "plain", "id,note\n200,x\n", nil, 403, nil)

	viewJob := viewer.finished(viewer.export(conn, "phase6_source", "csv", "raw", "").ID, storage.JobCompleted)
	viewer.download(viewJob.ID)
	c.jsonCall(http.MethodDelete, path+"/"+user.User.ID, nil, 200, nil)
	denied := viewer.request(http.MethodGet, "/jobs/"+viewJob.ID+"/download", "", nil)
	if denied.StatusCode != 403 && denied.StatusCode != 404 {
		expectTransferResponse(t, denied, 404, nil)
	}
	denied.Body.Close()

	transferExec(t, db, "DROP TABLE IF EXISTS phase6_block")
	transferExec(t, db, "CREATE TABLE phase6_block (id INT PRIMARY KEY) ENGINE=InnoDB")
	transferExec(t, db, "INSERT INTO phase6_block VALUES (?)", 1)
	lockCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lock, err := db.Conn(lockCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = lock.ExecContext(lockCtx, "LOCK TABLES phase6_block WRITE"); err != nil {
		t.Fatal(err)
	}
	defer lock.ExecContext(context.Background(), "UNLOCK TABLES")

	running := c.export(conn, "phase6_block", "csv", "raw", "")
	c.wait(running.ID, func(view jobs.View) bool { return view.Status == storage.JobRunning })
	first, reconnected := c.event(running.ID), c.event(running.ID)
	if !first.Active() || !reconnected.Active() {
		t.Fatalf("SSE reconnect did not return the running job: %s and %s", first.Status, reconnected.Status)
	}
	waiting := c.export(conn, "phase6_block", "csv", "raw", "")
	c.wait(waiting.ID, func(view jobs.View) bool { return view.Status == storage.JobQueued })
	c.jsonCall(http.MethodPost, "/jobs/"+waiting.ID+"/cancel", nil, 200, nil)
	c.finished(waiting.ID, storage.JobCancelled)
	c.jsonCall(http.MethodPost, "/jobs/"+running.ID+"/cancel", nil, 200, nil)
	c.finished(running.ID, storage.JobCancelled)
	if snapshot := c.event(running.ID); snapshot.Status != storage.JobCancelled || snapshot.DownloadAvailable {
		t.Fatalf("SSE reconnect returned incorrect terminal snapshot: %+v", snapshot)
	}

	interrupted := c.export(conn, "phase6_block", "csv", "raw", "")
	c.wait(interrupted.ID, func(view jobs.View) bool { return view.Status == storage.JobRunning })
	stopServer()
	restarted, _ := transferServer(t, dataDir, port)
	after := newTransferClient(t, restarted)
	after.login("/auth/login", "phase6admin")
	job := after.finished(interrupted.ID, storage.JobInterrupted)
	if job.DownloadAvailable {
		t.Fatalf("interrupted transfer exposed a partial file: %+v", job)
	}
}
