package storage

import "time"

// UserRole enumerates application RBAC roles.
type UserRole string

const (
	RoleAdmin    UserRole = "admin"
	RoleOperator UserRole = "operator"
	RoleViewer   UserRole = "viewer"
)

// User represents an application user stored in internal SQLite.
type User struct {
	ID           string
	Username     string
	DisplayName  string
	Role         UserRole
	PasswordHash string
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Session represents a server-side authenticated session.
type Session struct {
	ID            string
	UserID        string
	TokenHash     string
	CSRFTokenHash string
	IPAddress     string
	UserAgent     string
	ExpiresAt     time.Time
	LastSeenAt    time.Time
	CreatedAt     time.Time
	RevokedAt     *time.Time
}

// ConnectionProfile stores non-secret metadata and optional encrypted credential ciphertext.
type ConnectionProfile struct {
	ID              string
	Name            string
	Dialect         string
	Host            string
	Port            int
	DefaultDatabase string
	TLSMode         string
	SSLCA           string
	Username        string
	EncryptedSecret []byte
	SecretNonce     []byte
	KeyVersion      int
	ReadOnly        bool
	IsProduction    bool
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ConnectionGrant maps a user to an explicit connection profile with scoped permissions.
type ConnectionGrant struct {
	ID           string
	UserID       string
	ConnectionID string
	AccessLevel  string
	AllowWrite   bool
	CreatedAt    time.Time
}

// JobStatus tracks bounded import/export worker execution states.
type JobStatus string

const (
	JobQueued      JobStatus = "queued"
	JobRunning     JobStatus = "running"
	JobCompleted   JobStatus = "completed"
	JobFailed      JobStatus = "failed"
	JobCancelled   JobStatus = "cancelled"
	JobInterrupted JobStatus = "interrupted"
)

// Job tracks an internal background import/export task.
type Job struct {
	ID             string
	OwnerUserID    string
	ConnectionID   string
	Kind           string
	Status         JobStatus
	ProcessedRows  int64
	ProcessedBytes int64
	SpoolRelPath   string
	ErrorCode      string
	ErrorMessage   string
	CreatedAt      time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
	ExpiresAt      *time.Time
}

// AuditEvent captures metadata-only operational auditing without storing SQL or cell data by default.
type AuditEvent struct {
	ID                string
	RequestID         string
	ActorUserID       string
	ConnectionID      string
	DatabaseName      string
	OperationCategory string
	Status            string
	DurationMS        int64
	CreatedAt         time.Time
}

// AppSetting stores non-secret application key/value preferences.
type AppSetting struct {
	Key       string
	Value     string
	UpdatedAt time.Time
}
