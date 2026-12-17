package mysql

import (
	"strings"
	"testing"

	"github.com/db-manager/db-manager/internal/database"
	mysqldriver "github.com/go-sql-driver/mysql"
)

func TestClassifyErrorAuthVsPrivileges(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		err         error
		wantSubstr  string
		forbidWords []string
	}{
		{
			name:        "1045 without password",
			err:         &mysqldriver.MySQLError{Number: 1045, Message: "Access denied for user 'secret_user'@'10.0.0.5' (using password: NO)"},
			wantSubstr:  "no password was sent for this connection identity (code 1045)",
			forbidWords: []string{"secret_user", "10.0.0.5", "lacked required privileges"},
		},
		{
			name:        "1045 with wrong password or host",
			err:         &mysqldriver.MySQLError{Number: 1045, Message: "Access denied for user 'secret_user'@'10.0.0.5' (using password: YES)"},
			wantSubstr:  "check the configured username, password, and allowed client host (code 1045)",
			forbidWords: []string{"secret_user", "10.0.0.5", "lacked required privileges"},
		},
		{
			name:        "1698 plugin auth rejected",
			err:         &mysqldriver.MySQLError{Number: 1698, Message: "Access denied for user 'root'@'172.18.0.1'"},
			wantSubstr:  "database authentication failed",
			forbidWords: []string{"root", "172.18.0.1", "lacked required privileges"},
		},
		{
			name:        "1142 missing statement privilege",
			err:         &mysqldriver.MySQLError{Number: 1142, Message: "ALTER command denied to user 'secret_user'@'10.0.0.5' for table 'customers'"},
			wantSubstr:  "database account lacked required privileges for this operation (code 1142)",
			forbidWords: []string{"secret_user", "10.0.0.5", "customers", "authentication failed"},
		},
		{
			name:        "1044 schema privilege denied",
			err:         &mysqldriver.MySQLError{Number: 1044, Message: "Access denied for user 'secret_user'@'10.0.0.5' to database 'prod_db'"},
			wantSubstr:  "database account lacked required privileges for this operation (code 1044)",
			forbidWords: []string{"secret_user", "10.0.0.5", "prod_db", "authentication failed"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			domErr := ClassifyError(tc.err)
			if domErr == nil {
				t.Fatal("expected non-nil DomainError")
			}
			if domErr.Code != database.ErrPermissionDenied {
				t.Fatalf("Code = %q, want %q", domErr.Code, database.ErrPermissionDenied)
			}
			if !strings.Contains(domErr.Message, tc.wantSubstr) {
				t.Fatalf("Message = %q, want substring %q", domErr.Message, tc.wantSubstr)
			}
			for _, bad := range tc.forbidWords {
				if strings.Contains(domErr.Message, bad) {
					t.Fatalf("Message %q leaked sensitive or wrong detail %q", domErr.Message, bad)
				}
			}
		})
	}
}
