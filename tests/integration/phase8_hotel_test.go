package integration

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/storage"
)

const hotelFixtureLabel = "dbmanager-phase8-synthetic-hotel-fixture-v1"

func TestPhase8SyntheticHotelAcceptance(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") != "1" || os.Getenv("DB_PHASE8_HOTEL") != "1" {
		t.Skip("set DB_INTEGRATION=1 and DB_PHASE8_HOTEL=1 with the isolated Phase 8 fixture")
	}
	targets := []struct {
		dialect string
		port    int
	}{
		{"mysql", envPort("TEST_MYSQL_PORT", 13306)},
		{"mariadb", envPort("TEST_MARIADB_PORT", 13307)},
	}
	for _, target := range targets {
		t.Run(target.dialect, func(t *testing.T) {
			server, _ := transferServer(t, t.TempDir(), target.port)
			admin := newTransferClient(t, server)
			admin.login("/setup", "hoteladmin")
			viewer := newTransferClient(t, server)
			viewerID := createHotelFixtureUser(t, admin, "hotelviewer", storage.RoleViewer)
			viewer.login("/auth/login", "hotelviewer")

			readProfile := createHotelReadProfile(t, admin, target.dialect, target.port)
			grantHotelFixtureAccess(admin, readProfile, viewerID, "viewer", false)
			marker := browseHotelFixture(viewer, readProfile, "phase8_fixture_identity", []string{"label"}, nil)
			if len(marker.Rows) != 1 || len(marker.Rows[0].Cells) != 1 || marker.Rows[0].Cells[0].Text != hotelFixtureLabel {
				t.Fatal("expected the seeded disposable hotel fixture before any target write")
			}

			verifyHotelFixtureRead(t, viewer, readProfile)

			const checkinCSV = "stay,room,booking,arrival,departure,checked_out\n" +
				"3001,2,2,2026-12-03 15:00:00.654321,2026-12-05 11:00:00.000001,0\n"
			fields := map[string]string{
				"stay": "id", "room": "room_id", "booking": "reservation_id",
				"arrival": "arrival", "departure": "departure", "checked_out": "is_checked_out",
			}
			viewer.importCSV("/imports/preview", readProfile, "phase8_checkin", "", "plain", checkinCSV, nil, http.StatusForbidden, nil)
			viewer.importCSV("/imports", readProfile, "phase8_checkin", "transactional", "plain", checkinCSV, fields, http.StatusForbidden, nil)

			writeProfile := admin.target(target.port, target.dialect)
			grantHotelFixtureAccess(admin, writeProfile, viewerID, "viewer", false)
			viewer.importCSV("/imports", writeProfile, "phase8_checkin", "transactional", "plain", checkinCSV, fields, http.StatusForbidden, nil)

			editor := newTransferClient(t, server)
			editorID := createHotelFixtureUser(t, admin, "hoteleditor", storage.RoleOperator)
			editor.login("/auth/login", "hoteleditor")
			grantHotelFixtureAccess(admin, writeProfile, editorID, "operator", true)
			var preview jobs.Preview
			editor.importCSV("/imports/preview", writeProfile, "phase8_checkin", "", "plain", checkinCSV, nil, http.StatusOK, &preview)
			if len(preview.Sample) != 1 || len(preview.Sample[0]) != 6 || preview.Sample[0][0] != "3001" ||
				len(preview.Headers) != 6 || preview.Headers[2] != "booking" {
				t.Fatalf("mapped check-in preview did not preserve CSV fields: %+v", preview)
			}

			var submitted jobs.View
			editor.importCSV("/imports", writeProfile, "phase8_checkin", "transactional", "plain", checkinCSV, fields, http.StatusAccepted, &submitted)
			finished := editor.finished(submitted.ID, storage.JobCompleted)
			if finished.ProcessedRows != 1 || finished.CommittedRows != 1 || finished.RejectedRows != 0 {
				t.Fatalf("unexpected mapped hotel write tallies: %+v", finished)
			}
			checkin := browseHotelFixture(viewer, readProfile, "phase8_checkin",
				[]string{"id", "room_id", "reservation_id", "arrival", "departure", "is_checked_out"},
				[]browse.FilterCondition{{Column: "id", Operator: "eq", Value: "3001"}})
			assertHotelFixtureRow(t, checkin, []string{"3001", "2", "2", "2026-12-03 15:00:00.654321", "2026-12-05 11:00:00.000001", "0"})
			verifyHotelImportAudit(t, admin, editorID, writeProfile)

			// A bad foreign key must abort the whole transaction, including the valid first row.
			const foreignKeyCSV = "stay,room,booking,arrival,departure,checked_out\n" +
				"3002,1,1,2026-12-01 14:00:00.000000,2026-12-02 11:00:00.000000,0\n" +
				"3003,99999,1,2026-12-01 14:00:00.000000,2026-12-02 11:00:00.000000,0\n"
			editor.importCSV("/imports", writeProfile, "phase8_checkin", "transactional", "plain", foreignKeyCSV, fields, http.StatusAccepted, &submitted)
			failed := editor.finished(submitted.ID, storage.JobFailed)
			if failed.CommittedRows != 0 || failed.RejectedRows != 1 || !failed.DownloadAvailable {
				t.Fatalf("expected foreign-key rejection, rollback and a report: %+v", failed)
			}
			report := editor.download(failed.ID)
			if !strings.Contains(string(report), "foreign_key") || strings.Contains(string(report), "99999") {
				t.Fatalf("expected a redacted foreign-key report: %s", report)
			}
			rolledBack := browseHotelFixture(viewer, readProfile, "phase8_checkin", []string{"id"},
				[]browse.FilterCondition{{Column: "id", Operator: "in", Values: []string{"3002", "3003"}}})
			if len(rolledBack.Rows) != 0 {
				t.Fatalf("invalid relationship left check-in rows: %+v", rolledBack.Rows)
			}
		})
	}
}

func createHotelFixtureUser(t *testing.T, admin *transferClient, username string, role storage.UserRole) string {
	t.Helper()
	var response struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	admin.jsonCall(http.MethodPost, "/users", map[string]any{
		"username": username, "display_name": username, "role": role, "password": phase6Password,
	}, http.StatusCreated, &response)
	if response.User.ID == "" {
		t.Fatal("hotel fixture user did not have an ID")
	}
	return response.User.ID
}

func createHotelReadProfile(t *testing.T, admin *transferClient, dialect string, port int) string {
	t.Helper()
	var response struct {
		Connection struct {
			ID       string `json:"id"`
			ReadOnly bool   `json:"read_only"`
		} `json:"connection"`
	}
	admin.jsonCall(http.MethodPost, "/connections", map[string]any{
		"name": "synthetic-hotel-read", "dialect": dialect, "host": "127.0.0.1", "port": port,
		"default_database": phase6Schema, "tls_mode": "preferred", "username": "dbm_viewer",
		"password": "dev-only-viewer-pass", "read_only": true,
	}, http.StatusCreated, &response)
	if response.Connection.ID == "" || !response.Connection.ReadOnly {
		t.Fatalf("expected a separate read-only profile: %+v", response.Connection)
	}
	return response.Connection.ID
}

func grantHotelFixtureAccess(admin *transferClient, connection, user, level string, write bool) {
	admin.jsonCall(http.MethodPost, "/connections/"+connection+"/grants", map[string]any{
		"user_id": user, "access_level": level, "allow_write": write,
	}, http.StatusOK, nil)
}

func browseHotelFixture(c *transferClient, connection, table string, columns []string, filters []browse.FilterCondition) browse.PageResponse {
	var response browse.PageResponse
	c.jsonCall(http.MethodPost, "/connections/"+connection+"/browse", browse.PageRequest{
		Schema: phase6Schema, Table: table, PageSize: 10, Columns: columns, Filters: filters,
	}, http.StatusOK, &response)
	if response.RowCountExact {
		c.t.Fatalf("browse unexpectedly counted hotel table %s", table)
	}
	return response
}

func assertHotelFixtureRow(t *testing.T, response browse.PageResponse, expected []string) {
	t.Helper()
	if len(response.Rows) != 1 || len(response.Rows[0].Cells) != len(expected) {
		t.Fatalf("unexpected hotel fixture rows: %+v", response.Rows)
	}
	for index, value := range expected {
		cell := response.Rows[0].Cells[index]
		if cell.IsNull || cell.Truncated || cell.Text != value {
			t.Fatalf("unexpected hotel fixture column %s: %+v, want %q", response.Columns[index].Name, cell, value)
		}
	}
}

func verifyHotelFixtureRead(t *testing.T, viewer *transferClient, connection string) {
	t.Helper()
	room := browseHotelFixture(viewer, connection, "phase8_room", []string{"number", "size"},
		[]browse.FilterCondition{{Column: "hotel_id", Operator: "eq", Value: "1"}, {Column: "number", Operator: "eq", Value: "A-01"}})
	assertHotelFixtureRow(t, room, []string{"A-01", "18.50"})

	reservations := browseHotelFixture(viewer, connection, "phase8_reservation",
		[]string{"reservation_number", "arrival", "departure", "rate_overrides", "rate_amount", "deposit_paid", "comments"}, nil)
	if len(reservations.Rows) != 2 {
		t.Fatalf("expected both synthetic reservations: %+v", reservations.Rows)
	}
	first, second := reservations.Rows[0].Cells, reservations.Rows[1].Cells
	if len(first) != 7 || len(second) != 7 {
		t.Fatalf("expected all reservation columns: %+v", reservations.Rows)
	}
	var rateJSON struct {
		ByRoom map[string]struct {
			RateAmount string `json:"rate_amount"`
		} `json:"by_room"`
	}
	err := json.Unmarshal([]byte(first[3].Text), &rateJSON)
	if first[0].Text != "SYNTHETIC-0001" || first[1].Text != "2026-12-01" || first[2].Text != "2026-12-02" ||
		first[4].Text != "115.50" || first[5].Text != "9.99" || err != nil ||
		rateJSON.ByRoom["1"].RateAmount != "115.50" || !second[4].IsNull || !second[6].IsNull {
		t.Fatalf("reservation values did not preserve dates, money, mapped JSON rates and SQL nulls: %+v", reservations.Rows)
	}

	checkin := browseHotelFixture(viewer, connection, "phase8_checkin", []string{"room_id", "reservation_id", "arrival"}, nil)
	assertHotelFixtureRow(t, checkin, []string{"1", "1", "2026-12-01 14:00:00.123456"})
	export := viewer.finished(viewer.export(connection, "phase8_reservation", "csv", "raw", "").ID, storage.JobCompleted)
	records, err := csv.NewReader(strings.NewReader(string(viewer.download(export.ID)))).ReadAll()
	if err != nil || len(records) != 3 || export.ProcessedRows != 2 {
		t.Fatalf("read-only reservation export did not contain both rows and a header: %d, %v", len(records), err)
	}
}

func verifyHotelImportAudit(t *testing.T, admin *transferClient, actorID, connection string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var log struct {
			Events []storage.AuditEvent `json:"events"`
		}
		admin.jsonCall(http.MethodGet, "/audit", nil, http.StatusOK, &log)
		for _, event := range log.Events {
			if event.ActorUserID == actorID && event.ConnectionID == connection && event.DatabaseName == phase6Schema &&
				event.OperationCategory == "job_import" && event.Status == "completed" && event.RequestID != "" {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("completed synthetic hotel import did not leave its actor, target and request ID in audit")
}
