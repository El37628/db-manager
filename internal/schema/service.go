package schema

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/storage"
)

const maxSchemaCacheEntries = 1000

var ErrInvalidIdentifier = errors.New("schema or table name is required")

type cacheKey struct {
	connectionID string
	actorUserID  string
	kind         string
	schemaName   string
	tableName    string
}

type cacheEntry struct {
	expiresAt time.Time
	value     any
}

// Service exposes privileges-aware schema discovery with bounded per-actor TTL caching.
type Service struct {
	registry  *connections.PoolRegistry
	inspector mysql.Inspector
	ttl       time.Duration
	now       func() time.Time

	mu    sync.Mutex
	cache map[cacheKey]cacheEntry
}

// NewService constructs a schema Service.
func NewService(registry *connections.PoolRegistry, ttl time.Duration, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		registry:  registry,
		inspector: mysql.Inspector{},
		ttl:       ttl,
		now:       now,
		cache:     make(map[cacheKey]cacheEntry),
	}
}

// ListSchemas discovers accessible database schemas without scanning table contents.
func (s *Service) ListSchemas(ctx context.Context, actor storage.User, connectionID string, refresh bool) ([]mysql.SchemaInfo, bool, error) {
	key := cacheKey{
		connectionID: connectionID,
		actorUserID:  actor.ID,
		kind:         "schemas",
	}
	if !refresh {
		if v, ok := s.getCached(key); ok {
			return v.([]mysql.SchemaInfo), true, nil
		}
	}

	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return nil, false, err
	}
	schemas, err := s.inspector.ListSchemas(ctx, db)
	if err != nil {
		return nil, false, err
	}
	s.putCached(key, schemas)
	return schemas, false, nil
}

// ListTables discovers tables and views in schemaName using metadata only.
func (s *Service) ListTables(ctx context.Context, actor storage.User, connectionID, schemaName string, refresh bool) ([]mysql.TableSummary, bool, error) {
	cleanSchema := strings.TrimSpace(schemaName)
	if cleanSchema == "" {
		return nil, false, ErrInvalidIdentifier
	}
	key := cacheKey{
		connectionID: connectionID,
		actorUserID:  actor.ID,
		kind:         "tables",
		schemaName:   cleanSchema,
	}
	if !refresh {
		if v, ok := s.getCached(key); ok {
			return v.([]mysql.TableSummary), true, nil
		}
	}

	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return nil, false, err
	}
	tables, err := s.inspector.ListTables(ctx, db, cleanSchema)
	if err != nil {
		return nil, false, err
	}
	s.putCached(key, tables)
	return tables, false, nil
}

// GetTableMetadata inspects columns, indexes, and foreign keys for a table or view.
func (s *Service) GetTableMetadata(ctx context.Context, actor storage.User, connectionID, schemaName, tableName string, refresh bool) (mysql.TableMetadata, bool, error) {
	cleanSchema := strings.TrimSpace(schemaName)
	cleanTable := strings.TrimSpace(tableName)
	if cleanSchema == "" || cleanTable == "" {
		return mysql.TableMetadata{}, false, ErrInvalidIdentifier
	}
	key := cacheKey{
		connectionID: connectionID,
		actorUserID:  actor.ID,
		kind:         "table_meta",
		schemaName:   cleanSchema,
		tableName:    cleanTable,
	}
	if !refresh {
		if v, ok := s.getCached(key); ok {
			return v.(mysql.TableMetadata), true, nil
		}
	}

	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return mysql.TableMetadata{}, false, err
	}
	meta, err := s.inspector.GetTableMetadata(ctx, db, cleanSchema, cleanTable)
	if err != nil {
		return mysql.TableMetadata{}, false, err
	}
	s.putCached(key, meta)
	return meta, false, nil
}

// InvalidateConnection removes all cached schema entries for connectionID.
func (s *Service) InvalidateConnection(connectionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.cache {
		if k.connectionID == connectionID {
			delete(s.cache, k)
		}
	}
}

func (s *Service) getCached(key cacheKey) (any, bool) {
	if s.ttl <= 0 {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.cache[key]
	if !ok {
		return nil, false
	}
	if s.now().After(entry.expiresAt) {
		delete(s.cache, key)
		return nil, false
	}
	return entry.value, true
}

func (s *Service) putCached(key cacheKey, val any) {
	if s.ttl <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.cache) >= maxSchemaCacheEntries {
		for k, e := range s.cache {
			if now.After(e.expiresAt) {
				delete(s.cache, k)
			}
		}
	}
	if len(s.cache) >= maxSchemaCacheEntries {
		for k := range s.cache {
			delete(s.cache, k)
			break
		}
	}
	s.cache[key] = cacheEntry{
		expiresAt: now.Add(s.ttl),
		value:     val,
	}
}
