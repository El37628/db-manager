package browse

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

// ServiceConfig bounds page sizes, cell previews, wire payloads, offset limits, and timeouts.
type ServiceConfig struct {
	DefaultPageSize    int
	MaxPageSize        int
	MaxPayloadBytes    int64
	CellPreviewBytes   int
	MaxCellDetailBytes int
	MaxOffset          int64
	BrowseTimeout      time.Duration
	CountTimeout       time.Duration
}

// Service implements lossless, bounded, authorization-checked target database table browsing.
type Service struct {
	schemaSvc *schema.Service
	registry  *connections.PoolRegistry
	signer    *CursorSigner
	cfg       ServiceConfig
}

// NewService constructs a browse Service with bounded configuration defaults.
func NewService(schemaSvc *schema.Service, registry *connections.PoolRegistry, signer *CursorSigner, cfg ServiceConfig) *Service {
	if cfg.DefaultPageSize <= 0 {
		cfg.DefaultPageSize = 100
	}
	if cfg.MaxPageSize <= 0 {
		cfg.MaxPageSize = 1000
	}
	if cfg.DefaultPageSize > cfg.MaxPageSize {
		cfg.DefaultPageSize = cfg.MaxPageSize
	}
	if cfg.MaxPayloadBytes <= 0 {
		cfg.MaxPayloadBytes = 4 << 20
	}
	if cfg.CellPreviewBytes <= 0 {
		cfg.CellPreviewBytes = 4096
	}
	if cfg.MaxCellDetailBytes <= 0 {
		cfg.MaxCellDetailBytes = 1 << 20
	}
	if cfg.MaxOffset <= 0 {
		cfg.MaxOffset = 10000
	}
	if cfg.BrowseTimeout <= 0 {
		cfg.BrowseTimeout = 10 * time.Second
	}
	if cfg.CountTimeout <= 0 {
		cfg.CountTimeout = 5 * time.Second
	}
	return &Service{
		schemaSvc: schemaSvc,
		registry:  registry,
		signer:    signer,
		cfg:       cfg,
	}
}

type projectedCol struct {
	info         mysql.ColumnInfo
	isPK         bool
	isBinary     bool
	isNumeric    bool
	needsLenCol  bool
	inKeyOrOrder bool
	visible      bool
}

// BrowsePage retrieves a bounded paginated slice of table or view rows without running COUNT(*).
func (s *Service) BrowsePage(ctx context.Context, actor storage.User, connectionID string, req PageRequest) (PageResponse, error) {
	start := time.Now()
	cleanSchema := strings.TrimSpace(req.Schema)
	cleanTable := strings.TrimSpace(req.Table)
	if cleanSchema == "" || cleanTable == "" {
		return PageResponse{}, fmt.Errorf("%w: schema and table are required", ErrInvalidBrowseRequest)
	}

	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = s.cfg.DefaultPageSize
	}
	if pageSize > s.cfg.MaxPageSize {
		return PageResponse{}, fmt.Errorf("%w: page_size exceeds maximum (%d)", ErrInvalidBrowseRequest, s.cfg.MaxPageSize)
	}

	dir := strings.ToLower(strings.TrimSpace(req.Direction))
	if dir == "" {
		dir = DirectionNext
	}
	if dir != DirectionNext && dir != DirectionPrev {
		return PageResponse{}, fmt.Errorf("%w: direction must be next or prev", ErrInvalidBrowseRequest)
	}

	meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, false)
	if err != nil {
		return PageResponse{}, err
	}
	if len(meta.Columns) == 0 {
		return PageResponse{}, fmt.Errorf("%w: object %s.%s exposes no columns", ErrInvalidBrowseRequest, cleanSchema, cleanTable)
	}

	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return PageResponse{}, err
	}
	qCtx, cancel := context.WithTimeout(ctx, s.cfg.BrowseTimeout)
	defer cancel()

	caps, err := mysql.DetectCapabilities(qCtx, db)
	if err != nil {
		return PageResponse{}, err
	}

	plan, err := BuildBrowsePlan(meta, req.Sort)
	if err != nil {
		return PageResponse{}, err
	}

	filterSQL, filterArgs, filterHash, err := BuildWhereClause(meta, req.Filters)
	if err != nil {
		return PageResponse{}, err
	}

	backward := false
	var currentOffset int64
	var keysetSQL string
	var keysetArgs []any

	if strings.TrimSpace(req.Cursor) != "" {
		tok, err := s.signer.DecodeAndVerify(
			req.Cursor, actor.ID, connectionID, cleanSchema, cleanTable, plan.SortHash, filterHash,
		)
		if err != nil {
			return PageResponse{}, err
		}
		if tok.Strategy != plan.Strategy {
			return PageResponse{}, ErrInvalidCursor
		}
		if plan.Strategy == StrategyKeyset {
			backward = dir == DirectionPrev
			keysetSQL, keysetArgs, err = BuildKeysetCondition(plan.OrderCols, tok.Values, tok.BinaryMask, backward)
			if err != nil {
				return PageResponse{}, err
			}
			if dir == DirectionNext {
				currentOffset = tok.Offset
			} else {
				currentOffset = tok.Offset - int64(pageSize)
				if currentOffset < 0 {
					currentOffset = 0
				}
			}
		} else {
			if dir == DirectionNext {
				currentOffset = tok.Offset
			} else {
				currentOffset = tok.Offset - int64(pageSize)
				if currentOffset < 0 {
					currentOffset = 0
				}
			}
		}
	} else if dir == DirectionPrev {
		return PageResponse{}, fmt.Errorf("%w: prev navigation requires a cursor", ErrInvalidBrowseRequest)
	}

	if plan.Strategy == StrategyOffset && currentOffset > s.cfg.MaxOffset {
		return PageResponse{}, &database.DomainError{
			Code:    database.ErrResultLimit,
			Message: fmt.Sprintf("requested offset %d exceeds bounded limit (%d); add a filter or browse an indexed table", currentOffset, s.cfg.MaxOffset),
		}
	}

	projCols, colDescriptors, err := buildProjectionColumns(meta, req.Columns, plan.KeyCols, plan.OrderCols)
	if err != nil {
		return PageResponse{}, err
	}

	selectClause, selectArgs, err := buildSelectClause(projCols, s.cfg.CellPreviewBytes)
	if err != nil {
		return PageResponse{}, err
	}

	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return PageResponse{}, err
	}

	var whereParts []string
	allArgs := make([]any, 0, len(selectArgs)+len(filterArgs)+len(keysetArgs)+2)
	allArgs = append(allArgs, selectArgs...)
	if filterSQL != "" {
		whereParts = append(whereParts, "("+filterSQL+")")
		allArgs = append(allArgs, filterArgs...)
	}
	if keysetSQL != "" {
		whereParts = append(whereParts, "("+keysetSQL+")")
		allArgs = append(allArgs, keysetArgs...)
	}

	orderByClause, err := BuildOrderByClause(plan.OrderCols, backward)
	if err != nil {
		return PageResponse{}, err
	}

	hint := ""
	if caps.SupportsMaxExecutionTime {
		hint = fmt.Sprintf("/*+ MAX_EXECUTION_TIME(%d) */ ", s.cfg.BrowseTimeout.Milliseconds())
	}

	var sqlBuf strings.Builder
	sqlBuf.WriteString("SELECT ")
	sqlBuf.WriteString(hint)
	sqlBuf.WriteString(selectClause)
	sqlBuf.WriteString(" FROM ")
	sqlBuf.WriteString(qTable)
	if len(whereParts) > 0 {
		sqlBuf.WriteString(" WHERE ")
		sqlBuf.WriteString(strings.Join(whereParts, " AND "))
	}
	if orderByClause != "" {
		sqlBuf.WriteByte(' ')
		sqlBuf.WriteString(orderByClause)
	}
	sqlBuf.WriteString(" LIMIT ?")
	allArgs = append(allArgs, pageSize+1)
	if plan.Strategy == StrategyOffset && currentOffset > 0 {
		sqlBuf.WriteString(" OFFSET ?")
		allArgs = append(allArgs, currentOffset)
	}

	sqlRows, err := db.QueryContext(qCtx, sqlBuf.String(), allArgs...)
	if err != nil {
		return PageResponse{}, mysql.ClassifyError(err)
	}
	defer sqlRows.Close()

	colIndex := make(map[string]int, len(projCols))
	for i, pc := range projCols {
		colIndex[pc.info.Name] = i
	}

	type scannedRow struct {
		cells   []CellPayload
		rowKey  map[string]string
		orderV  []string
		orderBM []bool
		bytes   int64
	}

	fetched := make([]scannedRow, 0, pageSize+1)
	var payloadBytes int64
	payloadTruncated := false
	hasExtraRow := false

	for sqlRows.Next() {
		if len(fetched) >= pageSize {
			hasExtraRow = true
			break
		}

		cells, allRaw, rowBytes, err := scanProjectionRow(sqlRows, projCols, s.cfg.CellPreviewBytes)
		if err != nil {
			return PageResponse{}, mysql.ClassifyError(err)
		}

		if len(fetched) > 0 && payloadBytes+rowBytes > s.cfg.MaxPayloadBytes {
			payloadTruncated = true
			hasExtraRow = true
			break
		}

		payloadBytes += rowBytes

		var rowKey map[string]string
		if len(plan.KeyCols) > 0 {
			rowKey = make(map[string]string, len(plan.KeyCols))
			for _, kc := range plan.KeyCols {
				idx := colIndex[kc]
				rowKey[kc] = encodeRawForKey(allRaw[idx], projCols[idx].isBinary)
			}
		}

		orderV := make([]string, len(plan.OrderCols))
		orderBM := make([]bool, len(plan.OrderCols))
		for i, oc := range plan.OrderCols {
			idx := colIndex[oc.Column]
			orderBM[i] = projCols[idx].isBinary
			orderV[i] = encodeRawForKey(allRaw[idx], projCols[idx].isBinary)
		}

		fetched = append(fetched, scannedRow{
			cells:   cells,
			rowKey:  rowKey,
			orderV:  orderV,
			orderBM: orderBM,
			bytes:   rowBytes,
		})
	}
	if err := sqlRows.Err(); err != nil {
		return PageResponse{}, mysql.ClassifyError(err)
	}

	if backward && len(fetched) > 1 {
		for l, r := 0, len(fetched)-1; l < r; l, r = l+1, r-1 {
			fetched[l], fetched[r] = fetched[r], fetched[l]
		}
	}

	rowsOut := make([]RowPayload, len(fetched))
	for i, r := range fetched {
		rowsOut[i] = RowPayload{
			Cells:  r.cells,
			RowKey: r.rowKey,
		}
	}

	var hasNext, hasPrev bool
	if plan.Strategy == StrategyKeyset {
		if strings.TrimSpace(req.Cursor) == "" {
			hasPrev = false
			hasNext = hasExtraRow
		} else if dir == DirectionNext {
			hasPrev = len(fetched) > 0
			hasNext = hasExtraRow
		} else {
			hasPrev = hasExtraRow
			hasNext = len(fetched) > 0
		}
	} else {
		hasPrev = currentOffset > 0
		hasNext = hasExtraRow && (currentOffset+int64(len(fetched)) <= s.cfg.MaxOffset)
	}

	var nextCursor, prevCursor string
	if hasNext && len(fetched) > 0 {
		last := fetched[len(fetched)-1]
		nextOffset := currentOffset + int64(len(fetched))
		nextCursor, err = s.signer.Encode(CursorToken{
			ActorID:      actor.ID,
			ConnectionID: connectionID,
			Schema:       cleanSchema,
			Table:        cleanTable,
			Strategy:     plan.Strategy,
			Direction:    DirectionNext,
			SortHash:     plan.SortHash,
			FilterHash:   filterHash,
			Values:       last.orderV,
			BinaryMask:   last.orderBM,
			Offset:       nextOffset,
		})
		if err != nil {
			return PageResponse{}, err
		}
	}
	if hasPrev && len(fetched) > 0 {
		first := fetched[0]
		prevOffset := currentOffset
		if plan.Strategy == StrategyKeyset {
			prevOffset = currentOffset
		}
		prevCursor, err = s.signer.Encode(CursorToken{
			ActorID:      actor.ID,
			ConnectionID: connectionID,
			Schema:       cleanSchema,
			Table:        cleanTable,
			Strategy:     plan.Strategy,
			Direction:    DirectionPrev,
			SortHash:     plan.SortHash,
			FilterHash:   filterHash,
			Values:       first.orderV,
			BinaryMask:   first.orderBM,
			Offset:       prevOffset,
		})
		if err != nil {
			return PageResponse{}, err
		}
	}

	return PageResponse{
		Schema:  cleanSchema,
		Table:   cleanTable,
		Columns: colDescriptors,
		Rows:    rowsOut,
		Pagination: PaginationInfo{
			Strategy:        plan.Strategy,
			NextCursor:      nextCursor,
			PrevCursor:      prevCursor,
			HasNext:         hasNext,
			HasPrev:         hasPrev,
			PageSize:        pageSize,
			Offset:          currentOffset,
			MaxOffset:       s.cfg.MaxOffset,
			KeysetSupported: plan.KeysetOK,
			SortIndexed:     plan.SortIndexed,
			KeyColumns:      nonNilStrings(plan.KeyCols),
			Warning:         plan.Warning,
		},
		EstimatedRows:    meta.Table.EstimatedRows,
		RowCountExact:    false,
		PayloadTruncated: payloadTruncated,
		PayloadBytes:     payloadBytes,
		DurationMS:       time.Since(start).Milliseconds(),
		Capabilities:     caps,
	}, nil
}

// FetchCell lazily reads a single full (bounded up to MaxCellDetailBytes) cell by deterministic row_key.
func (s *Service) FetchCell(ctx context.Context, actor storage.User, connectionID string, req CellRequest) (CellResponse, error) {
	cleanSchema := strings.TrimSpace(req.Schema)
	cleanTable := strings.TrimSpace(req.Table)
	cleanCol := strings.TrimSpace(req.Column)
	if cleanSchema == "" || cleanTable == "" || cleanCol == "" {
		return CellResponse{}, fmt.Errorf("%w: schema, table, and column are required", ErrInvalidBrowseRequest)
	}

	meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, false)
	if err != nil {
		return CellResponse{}, err
	}
	keyCols, hasKey := SelectDeterministicKey(meta)
	if !hasKey {
		return CellResponse{}, ErrCellLookupUnsupported
	}

	colByName := make(map[string]mysql.ColumnInfo, len(meta.Columns))
	for _, c := range meta.Columns {
		colByName[c.Name] = c
	}
	targetCol, ok := colByName[cleanCol]
	if !ok {
		return CellResponse{}, fmt.Errorf("%w: unknown column %q", ErrInvalidBrowseRequest, cleanCol)
	}

	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return CellResponse{}, err
	}
	qCtx, cancel := context.WithTimeout(ctx, s.cfg.BrowseTimeout)
	defer cancel()

	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return CellResponse{}, err
	}

	pc := projectedCol{
		info:        targetCol,
		isBinary:    mysql.IsBinaryDataType(targetCol.DataType),
		isNumeric:   mysql.IsNumericDataType(targetCol.DataType),
		needsLenCol: needsPreviewLen(targetCol.DataType),
		visible:     true,
	}
	selectSQL, selectArgs, err := buildSelectClause([]projectedCol{pc}, s.cfg.MaxCellDetailBytes)
	if err != nil {
		return CellResponse{}, err
	}

	whereParts := make([]string, 0, len(keyCols))
	whereArgs := make([]any, 0, len(keyCols))
	for _, kc := range keyCols {
		rawVal, exists := req.RowKey[kc]
		if !exists {
			return CellResponse{}, fmt.Errorf("%w: missing row_key value for %q", ErrInvalidBrowseRequest, kc)
		}
		qKey, err := mysql.QuoteIdentifier(kc)
		if err != nil {
			return CellResponse{}, err
		}
		whereParts = append(whereParts, qKey+" = ?")
		kcInfo := colByName[kc]
		if mysql.IsBinaryDataType(kcInfo.DataType) {
			b, err := base64.StdEncoding.DecodeString(rawVal)
			if err != nil {
				return CellResponse{}, fmt.Errorf("%w: invalid binary row_key value for %q", ErrInvalidBrowseRequest, kc)
			}
			whereArgs = append(whereArgs, b)
		} else {
			whereArgs = append(whereArgs, rawVal)
		}
	}

	allArgs := append(selectArgs, whereArgs...)
	query := fmt.Sprintf("SELECT %s FROM %s WHERE %s LIMIT 1", selectSQL, qTable, strings.Join(whereParts, " AND "))
	sqlRows, err := db.QueryContext(qCtx, query, allArgs...)
	if err != nil {
		return CellResponse{}, mysql.ClassifyError(err)
	}
	defer sqlRows.Close()

	if !sqlRows.Next() {
		if err := sqlRows.Err(); err != nil {
			return CellResponse{}, mysql.ClassifyError(err)
		}
		return CellResponse{}, storage.ErrNotFound
	}
	cells, _, _, err := scanProjectionRow(sqlRows, []projectedCol{pc}, s.cfg.MaxCellDetailBytes)
	if err != nil {
		return CellResponse{}, mysql.ClassifyError(err)
	}
	return CellResponse{
		Column:   targetCol.Name,
		Cell:     cells[0],
		MaxBytes: int64(s.cfg.MaxCellDetailBytes),
	}, nil
}

// CountRows returns an estimated count (no scan) or explicit exact count under a dedicated short timeout.
func (s *Service) CountRows(ctx context.Context, actor storage.User, connectionID string, req CountRequest) (CountResponse, error) {
	start := time.Now()
	cleanSchema := strings.TrimSpace(req.Schema)
	cleanTable := strings.TrimSpace(req.Table)
	if cleanSchema == "" || cleanTable == "" {
		return CountResponse{}, fmt.Errorf("%w: schema and table are required", ErrInvalidBrowseRequest)
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "estimated"
	}
	if mode != "estimated" && mode != "exact" {
		return CountResponse{}, fmt.Errorf("%w: mode must be estimated or exact", ErrInvalidBrowseRequest)
	}

	meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, false)
	if err != nil {
		return CountResponse{}, err
	}

	filterSQL, filterArgs, _, err := BuildWhereClause(meta, req.Filters)
	if err != nil {
		return CountResponse{}, err
	}

	if mode == "estimated" {
		var est *int64
		if len(req.Filters) == 0 {
			est = meta.Table.EstimatedRows
		}
		return CountResponse{
			Schema:     cleanSchema,
			Table:      cleanTable,
			Mode:       "estimated",
			Count:      est,
			Exact:      false,
			DurationMS: time.Since(start).Milliseconds(),
		}, nil
	}

	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return CountResponse{}, err
	}
	qCtx, cancel := context.WithTimeout(ctx, s.cfg.CountTimeout)
	defer cancel()

	caps, err := mysql.DetectCapabilities(qCtx, db)
	if err != nil {
		return CountResponse{}, err
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return CountResponse{}, err
	}

	hint := ""
	if caps.SupportsMaxExecutionTime {
		hint = fmt.Sprintf("/*+ MAX_EXECUTION_TIME(%d) */ ", s.cfg.CountTimeout.Milliseconds())
	}
	var sqlBuf strings.Builder
	sqlBuf.WriteString("SELECT ")
	sqlBuf.WriteString(hint)
	sqlBuf.WriteString("COUNT(*) FROM ")
	sqlBuf.WriteString(qTable)
	if filterSQL != "" {
		sqlBuf.WriteString(" WHERE ")
		sqlBuf.WriteString(filterSQL)
	}

	var exactCount int64
	if err := db.QueryRowContext(qCtx, sqlBuf.String(), filterArgs...).Scan(&exactCount); err != nil {
		return CountResponse{}, mysql.ClassifyError(err)
	}
	return CountResponse{
		Schema:     cleanSchema,
		Table:      cleanTable,
		Mode:       "exact",
		Count:      &exactCount,
		Exact:      true,
		DurationMS: time.Since(start).Milliseconds(),
	}, nil
}

// ExplainPage runs EXPLAIN on the exact generated browse query for reproducible benchmark inspection.
func (s *Service) ExplainPage(ctx context.Context, actor storage.User, connectionID string, req PageRequest) ([]ExplainRow, error) {
	cleanSchema := strings.TrimSpace(req.Schema)
	cleanTable := strings.TrimSpace(req.Table)
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = s.cfg.DefaultPageSize
	}
	meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, false)
	if err != nil {
		return nil, err
	}
	db, _, err := s.registry.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return nil, err
	}
	qCtx, cancel := context.WithTimeout(ctx, s.cfg.BrowseTimeout)
	defer cancel()

	plan, err := BuildBrowsePlan(meta, req.Sort)
	if err != nil {
		return nil, err
	}
	filterSQL, filterArgs, filterHash, err := BuildWhereClause(meta, req.Filters)
	if err != nil {
		return nil, err
	}

	backward := false
	var currentOffset int64
	var keysetSQL string
	var keysetArgs []any
	if strings.TrimSpace(req.Cursor) != "" {
		tok, err := s.signer.DecodeAndVerify(
			req.Cursor, actor.ID, connectionID, cleanSchema, cleanTable, plan.SortHash, filterHash,
		)
		if err != nil {
			return nil, err
		}
		if tok.Strategy == StrategyKeyset {
			backward = req.Direction == DirectionPrev
			keysetSQL, keysetArgs, err = BuildKeysetCondition(plan.OrderCols, tok.Values, tok.BinaryMask, backward)
			if err != nil {
				return nil, err
			}
		} else {
			currentOffset = tok.Offset
		}
	}

	projCols, _, err := buildProjectionColumns(meta, req.Columns, plan.KeyCols, plan.OrderCols)
	if err != nil {
		return nil, err
	}
	selectClause, selectArgs, err := buildSelectClause(projCols, s.cfg.CellPreviewBytes)
	if err != nil {
		return nil, err
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return nil, err
	}
	var whereParts []string
	allArgs := append([]any(nil), selectArgs...)
	if filterSQL != "" {
		whereParts = append(whereParts, "("+filterSQL+")")
		allArgs = append(allArgs, filterArgs...)
	}
	if keysetSQL != "" {
		whereParts = append(whereParts, "("+keysetSQL+")")
		allArgs = append(allArgs, keysetArgs...)
	}
	orderByClause, err := BuildOrderByClause(plan.OrderCols, backward)
	if err != nil {
		return nil, err
	}
	var sb strings.Builder
	sb.WriteString("EXPLAIN SELECT ")
	sb.WriteString(selectClause)
	sb.WriteString(" FROM ")
	sb.WriteString(qTable)
	if len(whereParts) > 0 {
		sb.WriteString(" WHERE ")
		sb.WriteString(strings.Join(whereParts, " AND "))
	}
	if orderByClause != "" {
		sb.WriteByte(' ')
		sb.WriteString(orderByClause)
	}
	sb.WriteString(" LIMIT ?")
	allArgs = append(allArgs, pageSize+1)
	if plan.Strategy == StrategyOffset && currentOffset > 0 {
		sb.WriteString(" OFFSET ?")
		allArgs = append(allArgs, currentOffset)
	}

	rows, err := db.QueryContext(qCtx, sb.String(), allArgs...)
	if err != nil {
		return nil, mysql.ClassifyError(err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, mysql.ClassifyError(err)
	}

	out := make([]ExplainRow, 0, 2)
	for rows.Next() {
		raws := make([]sql.RawBytes, len(cols))
		dests := make([]any, len(cols))
		for i := range raws {
			dests[i] = &raws[i]
		}
		if err := rows.Scan(dests...); err != nil {
			return nil, mysql.ClassifyError(err)
		}
		var er ExplainRow
		for i, name := range cols {
			val := string(raws[i])
			switch strings.ToLower(name) {
			case "select_type":
				er.SelectType = val
			case "table":
				er.Table = val
			case "type":
				er.Type = val
			case "possible_keys":
				er.PossibleKeys = val
			case "key":
				er.Key = val
			case "rows":
				_, _ = fmt.Sscan(val, &er.Rows)
			case "extra":
				er.Extra = val
			}
		}
		out = append(out, er)
	}
	return out, rows.Err()
}

func buildProjectionColumns(meta mysql.TableMetadata, requestedCols, keyCols []string, orderCols []SortSpec) ([]projectedCol, []ColumnDescriptor, error) {
	colByName := make(map[string]mysql.ColumnInfo, len(meta.Columns))
	for _, c := range meta.Columns {
		colByName[c.Name] = c
	}

	pkSet := make(map[string]bool, len(keyCols))
	for _, idx := range meta.Indexes {
		if idx.IsPrimary {
			for _, colName := range idx.Columns {
				pkSet[colName] = true
			}
			break
		}
	}

	visibleInfos := meta.Columns
	if len(requestedCols) > 0 {
		visibleInfos = make([]mysql.ColumnInfo, 0, len(requestedCols))
		seenReq := make(map[string]bool, len(requestedCols))
		for _, name := range requestedCols {
			clean := strings.TrimSpace(name)
			info, ok := colByName[clean]
			if !ok {
				return nil, nil, fmt.Errorf("%w: unknown column %q in projection", ErrInvalidBrowseRequest, name)
			}
			if seenReq[clean] {
				continue
			}
			seenReq[clean] = true
			visibleInfos = append(visibleInfos, info)
		}
	}

	out := make([]projectedCol, 0, len(visibleInfos)+len(keyCols)+len(orderCols))
	descs := make([]ColumnDescriptor, 0, len(visibleInfos))
	seenProj := make(map[string]bool, len(visibleInfos)+len(keyCols)+len(orderCols))

	keyOrOrderSet := make(map[string]bool, len(keyCols)+len(orderCols))
	for _, kc := range keyCols {
		keyOrOrderSet[kc] = true
	}
	for _, oc := range orderCols {
		keyOrOrderSet[oc.Column] = true
	}

	makePC := func(info mysql.ColumnInfo, visible bool) projectedCol {
		isBin := mysql.IsBinaryDataType(info.DataType)
		isNum := mysql.IsNumericDataType(info.DataType)
		inKeyOrd := keyOrOrderSet[info.Name]
		return projectedCol{
			info:         info,
			isPK:         pkSet[info.Name],
			isBinary:     isBin,
			isNumeric:    isNum,
			needsLenCol:  needsPreviewLen(info.DataType) && !inKeyOrd,
			inKeyOrOrder: inKeyOrd,
			visible:      visible,
		}
	}

	for _, info := range visibleInfos {
		pc := makePC(info, true)
		out = append(out, pc)
		seenProj[info.Name] = true
		descs = append(descs, ColumnDescriptor{
			Ordinal:      info.Ordinal,
			Name:         info.Name,
			ColumnType:   info.ColumnType,
			DataType:     info.DataType,
			Nullable:     info.Nullable,
			IsPrimaryKey: pc.isPK,
			IsBinary:     pc.isBinary,
			IsNumeric:    pc.isNumeric,
			Sortable:     true,
			Filterable:   true,
		})
	}

	appendHidden := func(colName string) {
		if seenProj[colName] {
			return
		}
		if info, ok := colByName[colName]; ok {
			out = append(out, makePC(info, false))
			seenProj[colName] = true
		}
	}
	for _, kc := range keyCols {
		appendHidden(kc)
	}
	for _, oc := range orderCols {
		appendHidden(oc.Column)
	}
	return out, descs, nil
}

func needsPreviewLen(dataType string) bool {
	return mysql.NeedsPreviewTruncation(dataType)
}

func buildSelectClause(cols []projectedCol, maxBytes int) (string, []any, error) {
	exprs := make([]string, 0, len(cols)*2)
	args := make([]any, 0, len(cols))

	for _, pc := range cols {
		qCol, err := mysql.QuoteIdentifier(pc.info.Name)
		if err != nil {
			return "", nil, err
		}
		if !pc.needsLenCol {
			exprs = append(exprs, qCol)
			continue
		}

		dt := strings.ToLower(strings.TrimSpace(pc.info.DataType))
		switch dt {
		case "blob", "tinyblob", "mediumblob", "longblob", "binary", "varbinary":
			exprs = append(exprs, "SUBSTRING("+qCol+", 1, ?)", "COALESCE(OCTET_LENGTH("+qCol+"), 0)")
			args = append(args, maxBytes)
		case "bit":
			exprs = append(exprs, "SUBSTRING(CAST("+qCol+" AS BINARY), 1, ?)", "COALESCE(OCTET_LENGTH("+qCol+"), 0)")
			args = append(args, maxBytes)
		case "json":
			exprs = append(exprs, "LEFT(CAST("+qCol+" AS CHAR), ?)", "COALESCE(OCTET_LENGTH(CAST("+qCol+" AS CHAR)), 0)")
			args = append(args, maxBytes)
		case "geometry", "point", "linestring", "polygon", "multipoint", "multilinestring", "multipolygon", "geometrycollection":
			exprs = append(exprs, "SUBSTRING(CAST("+qCol+" AS BINARY), 1, ?)", "COALESCE(OCTET_LENGTH(CAST("+qCol+" AS BINARY)), 0)")
			args = append(args, maxBytes)
		default:
			// text, tinytext, mediumtext, longtext, varchar, char
			exprs = append(exprs, "LEFT("+qCol+", ?)", "COALESCE(OCTET_LENGTH("+qCol+"), 0)")
			args = append(args, maxBytes)
		}
	}
	return strings.Join(exprs, ", "), args, nil
}

func scanProjectionRow(rows *sql.Rows, cols []projectedCol, maxPreviewBytes int) ([]CellPayload, []sql.RawBytes, int64, error) {
	scanSlots := 0
	for _, pc := range cols {
		if pc.needsLenCol {
			scanSlots += 2
		} else {
			scanSlots++
		}
	}

	rawVals := make([]sql.RawBytes, scanSlots)
	intVals := make([]int64, len(cols))
	dests := make([]any, scanSlots)

	pos := 0
	for i, pc := range cols {
		dests[pos] = &rawVals[pos]
		pos++
		if pc.needsLenCol {
			dests[pos] = &intVals[i]
			pos++
		}
	}

	if err := rows.Scan(dests...); err != nil {
		return nil, nil, 0, err
	}

	visibleCells := make([]CellPayload, 0, len(cols))
	allRaw := make([]sql.RawBytes, len(cols))
	var rowBytes int64 = 64

	pos = 0
	for i, pc := range cols {
		raw := rawVals[pos]
		pos++
		var octLen int64
		if pc.needsLenCol {
			octLen = intVals[i]
			pos++
		} else if raw != nil {
			octLen = int64(len(raw))
		}

		var rawCopy sql.RawBytes
		if raw != nil {
			rawCopy = make(sql.RawBytes, len(raw))
			copy(rawCopy, raw)
		}
		allRaw[i] = rawCopy

		if !pc.visible {
			continue
		}

		cell, cellBytes := FormatRawCell(rawCopy, pc.isBinary, octLen, maxPreviewBytes, false)
		visibleCells = append(visibleCells, cell)
		rowBytes += cellBytes
	}

	return visibleCells, allRaw, rowBytes, nil
}

// FormatRawCell builds a lossless or safely truncated CellPayload plus estimated wire byte size.
func FormatRawCell(raw []byte, isBinary bool, declaredOctetLen int64, maxPreviewBytes int, binaryOnInvalidUTF8 bool) (CellPayload, int64) {
	if raw == nil {
		return CellPayload{
			IsNull:     true,
			IsBinary:   isBinary,
			ByteLength: 0,
		}, 24
	}
	octLen := declaredOctetLen
	if octLen <= 0 && len(raw) > 0 {
		octLen = int64(len(raw))
	}
	if !isBinary && binaryOnInvalidUTF8 && !utf8.Valid(raw) {
		isBinary = true
	}
	if isBinary {
		truncated := octLen > int64(maxPreviewBytes) || len(raw) > maxPreviewBytes
		slice := raw
		if len(slice) > maxPreviewBytes {
			slice = slice[:maxPreviewBytes]
			truncated = true
		}
		b64 := base64.StdEncoding.EncodeToString(slice)
		return CellPayload{
			IsNull:       false,
			IsBinary:     true,
			Truncated:    truncated,
			BinaryBase64: b64,
			ByteLength:   octLen,
		}, int64(len(b64)) + 32
	}

	truncated := octLen > int64(maxPreviewBytes) || len(raw) > maxPreviewBytes
	text := truncateUTF8ToBytes(string(raw), maxPreviewBytes, &truncated)
	return CellPayload{
		IsNull:     false,
		IsBinary:   false,
		Truncated:  truncated,
		Text:       text,
		ByteLength: octLen,
	}, int64(len(text)) + 32
}

func truncateUTF8ToBytes(s string, maxBytes int, truncated *bool) string {
	if len(s) <= maxBytes {
		return s
	}
	*truncated = true
	n := maxBytes
	for n > 0 && !utf8.ValidString(s[:n]) {
		n--
	}
	return s[:n]
}

func encodeRawForKey(raw sql.RawBytes, isBinary bool) string {
	if raw == nil {
		return ""
	}
	if isBinary {
		return base64.StdEncoding.EncodeToString(raw)
	}
	return string(raw)
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
