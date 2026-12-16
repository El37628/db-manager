package jobs

import (
	"errors"
	"time"

	"github.com/db-manager/db-manager/internal/storage"
)

const (
	exportCSV   = "export_csv"
	exportJSONL = "export_jsonl"
	exportSQL   = "export_sql"
	importCSV   = "import_csv"

	maxColumns    = 256
	maxRecordSize = 4 << 20
	maxHistory    = 1024
	listLimit     = 100
	batchSize     = 100
	maxErrors     = 100
)

type problem struct {
	Code    string
	Message string
}

func (e *problem) Error() string { return e.Message }

var (
	ErrCapacity      = &problem{"job_capacity", "Transfer capacity is full. Try again later."}
	ErrQuota         = &problem{"spool_quota", "Transfer storage is full. Wait for older files to expire before retrying."}
	ErrUploadLimit   = &problem{"upload_limit", "The CSV exceeds the upload limit."}
	ErrCSV           = &problem{"invalid_csv", "Choose a UTF-8 CSV with a unique header row and valid CSV quoting."}
	ErrRecordLimit   = &problem{"record_limit", "A record exceeds the transfer size limit."}
	ErrScope         = &problem{"invalid_scope", "Choose an accessible table and supported transfer options."}
	ErrMapping       = &problem{"invalid_mapping", "Map at least one CSV field to a distinct, writable table column."}
	ErrEngine        = &problem{"unsupported_engine", "CSV import requires an InnoDB base table."}
	ErrNoRows        = &problem{"no_rows", "The CSV has a header but contains no data rows."}
	ErrChanged       = &problem{"connection_changed", "The connection changed after submission. Start a new job."}
	ErrRows          = &problem{"invalid_rows", "Some rows were rejected. Review the error report before retrying."}
	ErrRowLimit      = &problem{"row_limit", "The transfer exceeds the configured row limit."}
	ErrExpired       = &problem{"artifact_unavailable", "The job file is unavailable or has expired."}
	errCommitUnknown = &problem{"commit_unknown", "The last commit could not be confirmed. Verify the target before importing again."}
	errTimeout       = &problem{"job_timeout", "The transfer reached its time limit. Review its status before retrying."}
	errFailure       = &problem{"job_failed", "The transfer could not finish. Check the target and try again."}
)

func ProblemCode(err error) string {
	var p *problem
	if errors.As(err, &p) {
		return p.Code
	}
	return errFailure.Code
}

type Target struct {
	ConnectionID string `json:"connection_id"`
	Schema       string `json:"schema"`
	Table        string `json:"table"`
}

type ExportRequest struct {
	Target
	Format  string `json:"format"`
	CSVMode string `json:"csv_mode,omitempty"`
	Scope   string `json:"scope,omitempty"`
}

type ImportRequest struct {
	Target
	Mapping  map[string]string `json:"mapping,omitempty"`
	Encoding string            `json:"encoding"`
	Mode     string            `json:"mode,omitempty"`
}

type specification struct {
	Target
	CSVMode        string            `json:"csv_mode,omitempty"`
	Scope          string            `json:"scope"`
	Consistency    string            `json:"consistency"`
	Mapping        map[string]string `json:"mapping,omitempty"`
	ProfileVersion time.Time         `json:"profile_version"`
}

type Preview struct {
	Headers     []string          `json:"headers"`
	Columns     []string          `json:"columns"`
	Sample      [][]string        `json:"sample"`
	Mapping     map[string]string `json:"mapping"`
	UploadLimit int64             `json:"upload_limit"`
}

type View struct {
	ID string `json:"id"`
	Target
	Kind              string            `json:"kind"`
	Status            storage.JobStatus `json:"status"`
	Scope             string            `json:"scope"`
	Consistency       string            `json:"consistency"`
	CSVMode           string            `json:"csv_mode,omitempty"`
	ProcessedRows     int64             `json:"processed_rows"`
	ProcessedBytes    int64             `json:"processed_bytes"`
	CommittedRows     int64             `json:"committed_rows"`
	RejectedRows      int64             `json:"rejected_rows"`
	CancelRequested   bool              `json:"cancel_requested"`
	DownloadAvailable bool              `json:"download_available"`
	ErrorCode         string            `json:"error_code,omitempty"`
	ErrorMessage      string            `json:"error_message,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
	ExpiresAt         *time.Time        `json:"expires_at,omitempty"`
}

func (v View) Active() bool { return v.Status == storage.JobQueued || v.Status == storage.JobRunning }

type Limits struct {
	Workers         int
	Queue           int
	PerOwner        int
	Timeout         time.Duration
	ArtifactTTL     time.Duration
	SpoolBytes      int64
	UploadBytes     int64
	MaxRows         int64
	TransactionRows int64
}

func DefaultLimits() Limits {
	return Limits{Workers: 2, Queue: 24, PerOwner: 4, Timeout: 5 * time.Minute, ArtifactTTL: time.Hour,
		SpoolBytes: 512 << 20, UploadBytes: 32 << 20, MaxRows: 1_000_000, TransactionRows: 10_000}
}
