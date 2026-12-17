package app

import (
	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/httpapi"
	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/query"
)

type diagnostics struct {
	UptimeSeconds    int64                             `json:"uptime_seconds"`
	HTTP             observability.HTTPStats           `json:"http"`
	Admission        map[string]httpapi.AdmissionStats `json:"admission"`
	InteractivePools connections.PoolStats             `json:"interactive_pools"`
	TransferPools    connections.PoolStats             `json:"transfer_pools"`
	Queries          query.Stats                       `json:"queries"`
	Jobs             jobs.Stats                        `json:"jobs"`
	Limits           map[string]int64                  `json:"limits"`
}

func effectiveLimits(cfg config.Config) map[string]int64 {
	return map[string]int64{
		"request_body_bytes": cfg.MaxBodyBytes,
		"browse_max_rows":    int64(cfg.BrowseMaxPageSize),
		"browse_max_bytes":   cfg.BrowseMaxPayloadBytes,
		"browse_max_offset":  cfg.BrowseMaxOffset,
		"browse_timeout_ms":  cfg.BrowseTimeout.Milliseconds(),
		"query_max_rows":     int64(cfg.QueryMaxRows),
		"query_max_bytes":    cfg.QueryMaxBytes,
		"query_max_columns":  int64(cfg.QueryMaxColumns),
		"query_timeout_ms":   cfg.QueryTimeout.Milliseconds(),
		"query_active_limit": int64(cfg.QueryMaxActiveGlobal),
		"query_queue_limit":  int64(cfg.QueryMaxQueued),
		"job_workers":        int64(cfg.JobLimits.Workers),
		"job_queue_limit":    int64(cfg.JobLimits.Queue),
		"job_spool_bytes":    cfg.JobLimits.SpoolBytes,
		"job_upload_bytes":   cfg.JobLimits.UploadBytes,
		"job_timeout_ms":     cfg.JobLimits.Timeout.Milliseconds(),
	}
}
