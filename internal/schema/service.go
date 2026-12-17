package schema

import (
	"container/list"
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/storage"
)

const (
	maxSchemaCacheEntries = 1000
	maxSchemaCacheBytes   = 16 << 20
)

var ErrInvalidIdentifier = errors.New("schema or table name is required")

type cacheKey struct {
	connectionID string
	actorUserID  string
	role         storage.UserRole
	kind         string
	schemaName   string
	tableName    string
}

type cacheEntry struct {
	key       cacheKey
	version   time.Time
	expiresAt time.Time
	value     any
	size      int
}

type readPool interface {
	ReadProfileVersion(context.Context, storage.User, string) (time.Time, error)
	GetOrOpen(context.Context, storage.User, string, connections.PoolMode) (*sql.DB, connections.DialTarget, error)
}

// Service exposes privileges-aware schema discovery with bounded per-actor TTL caching.
type Service struct {
	registry  readPool
	inspector mysql.Inspector
	ttl       time.Duration
	now       func() time.Time

	mu         sync.Mutex
	cache      map[cacheKey]*list.Element
	recency    list.List
	cacheBytes int
	generation uint64
}

// NewService constructs a schema Service.
func NewService(registry *connections.PoolRegistry, ttl time.Duration, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		registry: registry,
		ttl:      ttl,
		now:      now,
		cache:    make(map[cacheKey]*list.Element),
	}
}

// ListSchemas discovers accessible database schemas without scanning table contents.
func (s *Service) ListSchemas(ctx context.Context, actor storage.User, connectionID string, refresh bool) ([]mysql.SchemaInfo, bool, error) {
	return discover(ctx, s, actor, cacheKey{connectionID: connectionID, kind: "schemas"}, refresh, s.inspector.ListSchemas)
}

// ListTables discovers tables and views in schemaName using metadata only.
func (s *Service) ListTables(ctx context.Context, actor storage.User, connectionID, schemaName string, refresh bool) ([]mysql.TableSummary, bool, error) {
	cleanSchema := strings.TrimSpace(schemaName)
	if cleanSchema == "" {
		return nil, false, ErrInvalidIdentifier
	}
	key := cacheKey{connectionID: connectionID, kind: "tables", schemaName: cleanSchema}
	return discover(ctx, s, actor, key, refresh, func(ctx context.Context, db *sql.DB) ([]mysql.TableSummary, error) {
		return s.inspector.ListTables(ctx, db, cleanSchema)
	})
}

// GetTableMetadata inspects columns, indexes, and foreign keys for a table or view.
func (s *Service) GetTableMetadata(ctx context.Context, actor storage.User, connectionID, schemaName, tableName string, refresh bool) (mysql.TableMetadata, bool, error) {
	cleanSchema := strings.TrimSpace(schemaName)
	cleanTable := strings.TrimSpace(tableName)
	if cleanSchema == "" || cleanTable == "" {
		return mysql.TableMetadata{}, false, ErrInvalidIdentifier
	}
	key := cacheKey{connectionID: connectionID, kind: "table_meta", schemaName: cleanSchema, tableName: cleanTable}
	return discover(ctx, s, actor, key, refresh, func(ctx context.Context, db *sql.DB) (mysql.TableMetadata, error) {
		return s.inspector.GetTableMetadata(ctx, db, cleanSchema, cleanTable)
	})
}

func discover[T any](
	ctx context.Context, s *Service, actor storage.User, key cacheKey, refresh bool,
	load func(context.Context, *sql.DB) (T, error),
) (T, bool, error) {
	var zero T
	key.actorUserID, key.role = actor.ID, actor.Role
	version, err := s.registry.ReadProfileVersion(ctx, actor, key.connectionID)
	if err != nil {
		return zero, false, err
	}
	if err := ctx.Err(); err != nil {
		return zero, false, err
	}
	generation, value, found := s.getCached(key, version, refresh)
	if found {
		return value.(T), true, nil
	}
	db, target, err := s.registry.GetOrOpen(ctx, actor, key.connectionID, connections.PoolModeRead)
	if err != nil {
		return zero, false, err
	}
	result, err := load(ctx, db)
	if err != nil {
		return zero, false, err
	}

	// Revalidate after target I/O because a slow metadata query can overlap a grant or profile change.
	current, err := s.registry.ReadProfileVersion(ctx, actor, key.connectionID)
	if err != nil {
		return zero, false, err
	}
	if err := ctx.Err(); err != nil {
		return zero, false, err
	}
	if !current.Equal(target.Profile.UpdatedAt) {
		return zero, false, &database.DomainError{
			Code:    database.ErrConnectionUnavailable,
			Message: "Connection changed while loading metadata. Refresh the explorer.",
		}
	}
	s.putCached(key, current, generation, result)
	return result, false, nil
}

// InvalidateConnection removes all cached schema entries for connectionID.
func (s *Service) InvalidateConnection(connectionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A discovery started before this invalidation must not repopulate the cache.
	s.generation++
	for key, entry := range s.cache {
		if key.connectionID == connectionID {
			s.remove(entry)
		}
	}
}

func (s *Service) getCached(key cacheKey, version time.Time, refresh bool) (uint64, any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	node := s.cache[key]
	if node == nil {
		return s.generation, nil, false
	}
	entry := node.Value.(cacheEntry)
	if !s.now().Before(entry.expiresAt) || !version.Equal(entry.version) {
		s.remove(node)
		return s.generation, nil, false
	}
	if refresh {
		return s.generation, nil, false
	}
	s.recency.MoveToFront(node)
	return s.generation, entry.value, true
}

func (s *Service) putCached(key cacheKey, version time.Time, generation uint64, value any) {
	if s.ttl <= 0 {
		return
	}
	size := 320 + len(key.connectionID) + len(key.actorUserID) + len(key.schemaName) + len(key.tableName) + metadataSize(value)
	if size > maxSchemaCacheBytes {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return
	}
	if existing := s.cache[key]; existing != nil {
		s.remove(existing)
	}
	now := s.now()
	for len(s.cache) >= maxSchemaCacheEntries || s.cacheBytes+size > maxSchemaCacheBytes {
		s.remove(s.recency.Back())
	}
	node := s.recency.PushFront(cacheEntry{key: key, version: version, expiresAt: now.Add(s.ttl), value: value, size: size})
	s.cache[key] = node
	s.cacheBytes += size
}

// remove drops an entry while the cache mutex is held.
func (s *Service) remove(node *list.Element) {
	entry := node.Value.(cacheEntry)
	delete(s.cache, entry.key)
	s.recency.Remove(node)
	s.cacheBytes -= entry.size
}

func metadataSize(value any) int {
	size := 128
	switch v := value.(type) {
	case []mysql.SchemaInfo:
		size += 64 * cap(v)
		for _, schema := range v {
			size += len(schema.Name) + len(schema.DefaultCharset) + len(schema.DefaultCollation)
		}
	case []mysql.TableSummary:
		size += 160 * cap(v)
		for _, table := range v {
			size += tableStringBytes(table)
		}
	case mysql.TableMetadata:
		size += tableStringBytes(v.Table) + len(v.Schema)
		size += 192*cap(v.Columns) + 96*cap(v.Indexes) + 192*cap(v.ForeignKeys)
		for _, col := range v.Columns {
			size += len(col.Name) + len(col.ColumnType) + len(col.DataType) + len(col.Key) +
				len(col.Extra) + len(col.Collation) + len(col.Comment)
			if col.DefaultValue != nil {
				size += len(*col.DefaultValue)
			}
		}
		for _, idx := range v.Indexes {
			size += len(idx.Name) + len(idx.IndexType) + namesSize(idx.Columns)
		}
		for _, fk := range v.ForeignKeys {
			size += len(fk.Name) + len(fk.ReferencedSchema) + len(fk.ReferencedTable) +
				len(fk.UpdateRule) + len(fk.DeleteRule) + namesSize(fk.Columns) + namesSize(fk.ReferencedColumns)
		}
	}
	return size
}

func tableStringBytes(t mysql.TableSummary) int {
	return len(t.Name) + len(t.Type) + len(t.Engine) + len(t.Collation) + len(t.Comment)
}

func namesSize(names []string) int {
	size := 16 * cap(names)
	for _, name := range names {
		size += len(name)
	}
	return size
}
