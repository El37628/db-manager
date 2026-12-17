package connections

import (
	"context"
	"errors"
	"time"

	"github.com/db-manager/db-manager/internal/storage"
)

type PoolStats struct {
	Pools            int   `json:"pools"`
	PoolLimit        int   `json:"pool_limit"`
	PerPoolOpenLimit int   `json:"per_pool_open_limit"`
	Open             int   `json:"open"`
	InUse            int   `json:"in_use"`
	Idle             int   `json:"idle"`
	WaitCount        int64 `json:"wait_count_current_pools"`
	WaitMillis       int64 `json:"wait_millis_current_pools"`
}

// Stats aggregates current pools. Eviction removes that pool's wait history.
func (r *PoolRegistry) Stats() PoolStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := PoolStats{Pools: len(r.pools), PoolLimit: r.maxGlobal, PerPoolOpenLimit: r.maxPerProfile}
	for _, p := range r.pools {
		stats := p.db.Stats()
		out.Open += stats.OpenConnections
		out.InUse += stats.InUse
		out.Idle += stats.Idle
		out.WaitCount += stats.WaitCount
		out.WaitMillis += stats.WaitDuration.Milliseconds()
	}
	return out
}

// ReadProfileVersion checks authorization for an already-authenticated metadata request without dialing.
func (r *PoolRegistry) ReadProfileVersion(ctx context.Context, actor storage.User, connectionID string) (time.Time, error) {
	current, err := r.svc.repo.GetUserByID(ctx, actor.ID)
	if errors.Is(err, storage.ErrNotFound) {
		return time.Time{}, ErrAccessDenied
	}
	if err != nil {
		return time.Time{}, err
	}
	if !current.IsActive || current.Role != actor.Role {
		return time.Time{}, ErrAccessDenied
	}
	profile, err := r.svc.authorizeProfile(ctx, current, connectionID)
	if err != nil {
		return time.Time{}, err
	}
	return profile.UpdatedAt, nil
}
