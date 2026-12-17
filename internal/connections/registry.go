package connections

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/storage"
)

// PoolMode distinguishes read-only browsing pools from dedicated write pools.
type PoolMode string

const (
	PoolModeRead      PoolMode = "read"
	PoolModeQueryRead PoolMode = "query_read"
	PoolModeWrite     PoolMode = "write"
)

var ErrPoolCapacityReached = errors.New("global connection pool capacity reached")

type poolKey struct {
	connectionID string
	actorKey     string
	mode         PoolMode
}

type managedPool struct {
	db         *sql.DB
	updatedAt  time.Time
	lastUsedAt time.Time
}

// DiagnosticResult holds live connectivity and dialect detection output.
type DiagnosticResult struct {
	Status       string                `json:"status"`
	Dialect      database.Dialect      `json:"dialect"`
	Version      string                `json:"version"`
	LatencyMS    int64                 `json:"latency_ms"`
	Capabilities database.Capabilities `json:"capabilities"`
}

// PoolRegistry manages bounded per-profile/identity *sql.DB pools with idle eviction.
type PoolRegistry struct {
	svc           *Service
	netPolicy     *policy.NetworkPolicy
	maxPerProfile int
	maxGlobal     int
	idleTTL       time.Duration
	now           func() time.Time

	mu     sync.Mutex
	pools  map[poolKey]*managedPool
	closed bool
	stopCh chan struct{}
	doneCh chan struct{}
}

// PoolRegistryOptions configures PoolRegistry bounds and eviction timing.
type PoolRegistryOptions struct {
	Service       *Service
	NetPolicy     *policy.NetworkPolicy
	MaxPerProfile int
	MaxGlobal     int
	IdleTTL       time.Duration
	SweepInterval time.Duration
	Now           func() time.Time
}

// NewPoolRegistry creates a PoolRegistry and starts its background idle sweeper.
func NewPoolRegistry(opts PoolRegistryOptions) *PoolRegistry {
	maxPer := opts.MaxPerProfile
	if maxPer <= 0 {
		maxPer = 4
	}
	maxGlobal := opts.MaxGlobal
	if maxGlobal <= 0 {
		maxGlobal = 32
	}
	idleTTL := opts.IdleTTL
	if idleTTL <= 0 {
		idleTTL = 5 * time.Minute
	}
	sweep := opts.SweepInterval
	if sweep <= 0 {
		sweep = 30 * time.Second
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	r := &PoolRegistry{
		svc:           opts.Service,
		netPolicy:     opts.NetPolicy,
		maxPerProfile: maxPer,
		maxGlobal:     maxGlobal,
		idleTTL:       idleTTL,
		now:           nowFn,
		pools:         make(map[poolKey]*managedPool),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
	}
	go r.sweepLoop(sweep)
	return r
}

// GetOrOpen returns an authorized bounded *sql.DB pool for the requested connection profile.
func (r *PoolRegistry) GetOrOpen(ctx context.Context, actor storage.User, connectionID string, mode PoolMode) (*sql.DB, DialTarget, error) {
	var (
		target DialTarget
		err    error
	)
	if mode == PoolModeWrite {
		target, err = r.svc.ResolveWriteDialTarget(ctx, actor, connectionID)
	} else {
		target, err = r.svc.ResolveDialTarget(ctx, actor, connectionID)
	}
	if err != nil {
		return nil, DialTarget{}, err
	}

	key := poolKey{
		connectionID: connectionID,
		actorKey:     target.Profile.Username + "|" + string(actor.Role),
		mode:         mode,
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, DialTarget{}, errors.New("pool registry is closed")
	}
	if r.svc.DatabaseLoginEnabled() {
		if _, active := r.svc.DatabaseSessionContext(actor.ID); !active {
			return nil, DialTarget{}, ErrAccessDenied
		}
	}

	now := r.now()
	if existing, ok := r.pools[key]; ok {
		if existing.updatedAt.Equal(target.Profile.UpdatedAt) {
			existing.lastUsedAt = now
			return existing.db, target, nil
		}
		_ = existing.db.Close()
		delete(r.pools, key)
	}

	if len(r.pools) >= r.maxGlobal {
		r.evictOldestIdleLocked()
		if len(r.pools) >= r.maxGlobal {
			return nil, DialTarget{}, ErrPoolCapacityReached
		}
	}

	readTimeout := 10 * time.Second
	writeTimeout := 10 * time.Second
	if mode == PoolModeQueryRead {
		readTimeout = 130 * time.Second
		writeTimeout = 30 * time.Second
	} else if mode == PoolModeWrite {
		readTimeout = 30 * time.Second
		writeTimeout = 30 * time.Second
	}

	db, err := mysql.OpenDB(mysql.OpenConfig{
		Host:         target.Profile.Host,
		Port:         target.Profile.Port,
		Username:     target.Profile.Username,
		Password:     target.Password,
		Database:     target.Profile.DefaultDatabase,
		TLSMode:      target.Profile.TLSMode,
		SSLCAAbs:     target.SSLCAAbs,
		NetPolicy:    r.netPolicy,
		ReadTimeout:  readTimeout,
		WriteTimeout: writeTimeout,
	})
	if err != nil {
		return nil, DialTarget{}, err
	}

	db.SetMaxOpenConns(r.maxPerProfile)
	maxIdle := 2
	if r.maxPerProfile < maxIdle {
		maxIdle = r.maxPerProfile
	}
	db.SetMaxIdleConns(maxIdle)
	db.SetConnMaxIdleTime(r.idleTTL)
	db.SetConnMaxLifetime(30 * time.Minute)

	r.pools[key] = &managedPool{
		db:         db,
		updatedAt:  target.Profile.UpdatedAt,
		lastUsedAt: now,
	}
	return db, target, nil
}

// Diagnose pings the target connection using the read-only pool and inspects dialect capabilities.
func (r *PoolRegistry) Diagnose(ctx context.Context, actor storage.User, connectionID string) (DiagnosticResult, error) {
	return r.DiagnoseMode(ctx, actor, connectionID, PoolModeRead)
}

// DiagnoseMode pings the target connection in read or write mode and inspects dialect capabilities.
func (r *PoolRegistry) DiagnoseMode(ctx context.Context, actor storage.User, connectionID string, mode PoolMode) (DiagnosticResult, error) {
	if mode != PoolModeWrite {
		mode = PoolModeRead
	}
	db, _, err := r.GetOrOpen(ctx, actor, connectionID, mode)
	if err != nil {
		return DiagnosticResult{}, err
	}
	start := time.Now()
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := db.PingContext(pCtx); err != nil {
		return DiagnosticResult{}, mysql.ClassifyError(err)
	}
	caps, err := mysql.DetectCapabilities(pCtx, db)
	if err != nil {
		return DiagnosticResult{}, err
	}
	return DiagnosticResult{
		Status:       "ok",
		Dialect:      caps.Dialect,
		Version:      caps.Version,
		LatencyMS:    time.Since(start).Milliseconds(),
		Capabilities: caps,
	}, nil
}

// Evict closes all open pools associated with connectionID.
func (r *PoolRegistry) Evict(connectionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, mp := range r.pools {
		if k.connectionID == connectionID {
			_ = mp.db.Close()
			delete(r.pools, k)
		}
	}
}

// EvictIdle closes pools unused for longer than idleTTL.
func (r *PoolRegistry) EvictIdle() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	closed := 0
	for k, mp := range r.pools {
		if mp.db.Stats().InUse > 0 {
			continue
		}
		if now.Sub(mp.lastUsedAt) >= r.idleTTL {
			_ = mp.db.Close()
			delete(r.pools, k)
			closed++
		}
	}
	return closed
}

// PoolCount returns the current number of active managed pools.
func (r *PoolRegistry) PoolCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pools)
}

// CloseAll stops the background sweeper and closes every managed SQL pool.
func (r *PoolRegistry) CloseAll() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	close(r.stopCh)
	for k, mp := range r.pools {
		_ = mp.db.Close()
		delete(r.pools, k)
	}
	r.mu.Unlock()
	<-r.doneCh
}

func (r *PoolRegistry) evictOldestIdleLocked() {
	var oldestKey *poolKey
	var oldestTime time.Time
	for k, mp := range r.pools {
		if mp.db.Stats().InUse > 0 {
			continue
		}
		if oldestKey == nil || mp.lastUsedAt.Before(oldestTime) {
			kc := k
			oldestKey = &kc
			oldestTime = mp.lastUsedAt
		}
	}
	if oldestKey != nil {
		_ = r.pools[*oldestKey].db.Close()
		delete(r.pools, *oldestKey)
	}
}

func (r *PoolRegistry) sweepLoop(interval time.Duration) {
	defer close(r.doneCh)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.stopCh:
			return
		case <-ticker.C:
			r.EvictIdle()
		}
	}
}
