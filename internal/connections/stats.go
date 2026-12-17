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
	current, err := r.svc.currentActor(ctx, actor)
	if err != nil {
		return time.Time{}, err
	}
	profile, err := r.svc.authorizeProfile(ctx, current, connectionID)
	if err != nil {
		return time.Time{}, err
	}
	if _, err := r.svc.validateTLSMode(profile.TLSMode); err != nil {
		return time.Time{}, err
	}
	return profile.UpdatedAt, nil
}

// WriteProfileVersion checks current authority before an existing pinned transaction can run or commit.
func (r *PoolRegistry) WriteProfileVersion(ctx context.Context, actor storage.User, connectionID string) (time.Time, error) {
	current, err := r.svc.currentActor(ctx, actor)
	if err != nil {
		return time.Time{}, err
	}
	profile, _, err := r.svc.authorizeWriteProfile(ctx, current, connectionID)
	if err != nil || profile.ReadOnly || profile.WriteUsername == "" {
		return time.Time{}, ErrWriteAccessDenied
	}
	if _, err := r.svc.validateTLSMode(profile.TLSMode); err != nil {
		return time.Time{}, err
	}
	return profile.UpdatedAt, nil
}

func (s *Service) currentActor(ctx context.Context, actor storage.User) (storage.User, error) {
	if s.DatabaseLoginEnabled() {
		if _, err := s.databaseSessionProfile(actor, actor.ID); err != nil {
			return storage.User{}, err
		}
		return actor, nil
	}
	current, err := s.repo.GetUserByID(ctx, actor.ID)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.User{}, ErrAccessDenied
	}
	if err != nil {
		return storage.User{}, err
	}
	if !current.IsActive || current.Role != actor.Role {
		return storage.User{}, ErrAccessDenied
	}
	return current, nil
}
