package audit

import (
	"context"
	"log/slog"
	"time"

	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

// EventInput represents a metadata-only operational audit record (no SQL text or cell payloads).
type EventInput struct {
	RequestID         string
	ActorUserID       string
	ConnectionID      string
	DatabaseName      string
	OperationCategory string
	Status            string
	DurationMS        int64
}

// Recorder persists audit metadata to internal SQLite and logs errors without breaking caller flows.
type Recorder struct {
	repo   *storage.Repository
	logger *slog.Logger
}

// NewRecorder creates an audit Recorder.
func NewRecorder(repo *storage.Repository, logger *slog.Logger) *Recorder {
	return &Recorder{repo: repo, logger: logger}
}

// Record stores an audit event with clamped non-negative duration.
func (r *Recorder) Record(ctx context.Context, input EventInput) {
	if r == nil || r.repo == nil {
		return
	}
	dur := input.DurationMS
	if dur < 0 {
		dur = 0
	}
	ev := storage.AuditEvent{
		ID:                uuid.NewString(),
		RequestID:         input.RequestID,
		ActorUserID:       input.ActorUserID,
		ConnectionID:      input.ConnectionID,
		DatabaseName:      input.DatabaseName,
		OperationCategory: input.OperationCategory,
		Status:            input.Status,
		DurationMS:        dur,
		CreatedAt:         time.Now().UTC(),
	}
	if err := r.repo.RecordAuditEvent(ctx, ev); err != nil && r.logger != nil {
		r.logger.WarnContext(ctx, "failed to persist audit event",
			"request_id", input.RequestID,
			"category", input.OperationCategory,
			"error", err,
		)
	}
}

// ListRecent returns up to limit recent audit events.
func (r *Recorder) ListRecent(ctx context.Context, limit int) ([]storage.AuditEvent, error) {
	return r.repo.ListAuditEvents(ctx, limit)
}
