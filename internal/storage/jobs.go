package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const jobColumns = `id, owner_user_id, connection_id, kind, status, processed_rows, processed_bytes,
	spool_rel_path, error_code, error_message, created_at, started_at, finished_at, expires_at,
	specification, request_id, committed_rows, rejected_rows, cancel_requested`

// CreateJob inserts a queued job and its immutable specification.
func (r *Repository) CreateJob(ctx context.Context, j Job) error {
	var connection any
	if j.ConnectionID != "" {
		connection = j.ConnectionID
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO jobs(`+jobColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.OwnerUserID, connection, j.Kind, j.Status, j.ProcessedRows, j.ProcessedBytes,
		j.SpoolRelPath, j.ErrorCode, j.ErrorMessage, formatTS(j.CreatedAt), nullableTime(j.StartedAt),
		nullableTime(j.FinishedAt), nullableTime(j.ExpiresAt), j.Specification, j.RequestID,
		j.CommittedRows, j.RejectedRows, j.CancelRequested)
	return err
}

func (r *Repository) GetJob(ctx context.Context, id string) (Job, error) {
	return scanJob(r.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id))
}

func (r *Repository) ListOwnerJobs(ctx context.Context, owner string, limit int) ([]Job, error) {
	return r.listJobs(ctx, `SELECT `+jobColumns+` FROM jobs WHERE owner_user_id = ?
		ORDER BY rowid DESC LIMIT ?`, owner, limit)
}

func (r *Repository) ListQueuedJobs(ctx context.Context, limit int) ([]Job, error) {
	return r.listJobs(ctx, `SELECT `+jobColumns+` FROM jobs WHERE status = 'queued'
		ORDER BY rowid LIMIT ?`, limit)
}

func (r *Repository) ListRunningJobs(ctx context.Context) ([]Job, error) {
	return r.listJobs(ctx, `SELECT `+jobColumns+` FROM jobs WHERE status = 'running'`)
}

func (r *Repository) ListJobArtifacts(ctx context.Context) ([]Job, error) {
	return r.listJobs(ctx, `SELECT `+jobColumns+` FROM jobs WHERE spool_rel_path <> ''`)
}

func (r *Repository) listJobs(ctx context.Context, query string, args ...any) ([]Job, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]Job, 0)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (r *Repository) JobCounts(ctx context.Context, owner string) (total, queued, activeOwned int, err error) {
	err = r.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COUNT(CASE WHEN status = 'queued' THEN 1 END),
		COUNT(CASE WHEN status IN ('queued', 'running') AND owner_user_id = ? THEN 1 END)
		FROM jobs`, owner).Scan(&total, &queued, &activeOwned)
	return
}

// SaveJobState compares the previous status so a cancelled queued job cannot start.
func (r *Repository) SaveJobState(ctx context.Context, j Job, previous JobStatus) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE jobs
		SET status = ?, processed_rows = ?, processed_bytes = ?, committed_rows = ?, rejected_rows = ?,
		    spool_rel_path = ?, error_code = ?, error_message = ?, started_at = ?, finished_at = ?,
		    expires_at = ?, cancel_requested = ?
		WHERE id = ? AND status = ?`, j.Status, j.ProcessedRows, j.ProcessedBytes, j.CommittedRows,
		j.RejectedRows, j.SpoolRelPath, j.ErrorCode, j.ErrorMessage, nullableTime(j.StartedAt),
		nullableTime(j.FinishedAt), nullableTime(j.ExpiresAt), j.CancelRequested, j.ID, previous)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (r *Repository) InterruptJobs(ctx context.Context, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE jobs SET status = 'interrupted', finished_at = ?, expires_at = NULL,
		spool_rel_path = '', error_code = 'interrupted',
		error_message = CASE WHEN kind = 'import_csv' AND status = 'running'
			THEN 'The server stopped during this import. Verify the target before importing again.'
			ELSE 'The server stopped before this job finished. Start a new job to try again.' END
		WHERE status IN ('queued', 'running')`, formatTS(now))
	return err
}

func (r *Repository) PruneJobHistory(ctx context.Context, before time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM jobs WHERE spool_rel_path = '' AND finished_at IS NOT NULL
		AND julianday(finished_at) <= julianday(?)`, formatTS(before))
	return err
}

func (r *Repository) EvictOldestJob(ctx context.Context) (bool, error) {
	result, err := r.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = (
		SELECT id FROM jobs WHERE spool_rel_path = '' AND finished_at IS NOT NULL ORDER BY rowid LIMIT 1
	)`)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var connection, started, finished, expires sql.NullString
	var created string
	err := row.Scan(&j.ID, &j.OwnerUserID, &connection, &j.Kind, &j.Status, &j.ProcessedRows,
		&j.ProcessedBytes, &j.SpoolRelPath, &j.ErrorCode, &j.ErrorMessage, &created, &started,
		&finished, &expires, &j.Specification, &j.RequestID, &j.CommittedRows, &j.RejectedRows,
		&j.CancelRequested)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	j.ConnectionID = connection.String
	if j.CreatedAt, err = parseTS(created); err != nil {
		return Job{}, err
	}
	for _, field := range []struct {
		source sql.NullString
		target **time.Time
	}{{started, &j.StartedAt}, {finished, &j.FinishedAt}, {expires, &j.ExpiresAt}} {
		if field.source.Valid {
			t, err := parseTS(field.source.String)
			if err != nil {
				return Job{}, err
			}
			*field.target = &t
		}
	}
	return j, nil
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTS(*t)
}
