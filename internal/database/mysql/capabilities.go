package mysql

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/database"
)

// DetectCapabilities inspects the connected server version and sets explicit dialect flags.
func DetectCapabilities(ctx context.Context, db *sql.DB) (database.Capabilities, error) {
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var version string
	if err := db.QueryRowContext(qCtx, `SELECT VERSION()`).Scan(&version); err != nil {
		return database.Capabilities{}, ClassifyError(err)
	}

	return CapabilitiesFromVersion(version), nil
}

// CapabilitiesFromVersion derives dialect and feature flags from a MySQL/MariaDB VERSION() string.
func CapabilitiesFromVersion(version string) database.Capabilities {
	lower := strings.ToLower(version)
	if strings.Contains(lower, "mariadb") {
		return database.Capabilities{
			Dialect:                   database.DialectMariaDB,
			Version:                   version,
			SupportsMaxExecutionTime:  false, // MariaDB uses max_statement_time, not MySQL MAX_EXECUTION_TIME optimizer hint.
			SupportsKillQuery:         true,
			SupportsEstimatedRowCount: true,
			SupportsTransactionalDDL:  false,
		}
	}
	return database.Capabilities{
		Dialect:                   database.DialectMySQL,
		Version:                   version,
		SupportsMaxExecutionTime:  true,
		SupportsKillQuery:         true,
		SupportsEstimatedRowCount: true,
		SupportsTransactionalDDL:  false,
	}
}
