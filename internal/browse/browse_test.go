package browse

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/database/mysql"
)

func fixtureOrderItemsMeta() mysql.TableMetadata {
	return mysql.TableMetadata{
		Schema: "dbmanager_sandbox",
		Table:  mysql.TableSummary{Name: "order_items", Type: "BASE TABLE"},
		Columns: []mysql.ColumnInfo{
			{Ordinal: 1, Name: "order_id", DataType: "bigint", Nullable: false, Key: "PRI"},
			{Ordinal: 2, Name: "line_no", DataType: "int", Nullable: false, Key: "PRI"},
			{Ordinal: 3, Name: "sku", DataType: "varchar", Nullable: false},
			{Ordinal: 4, Name: "note", DataType: "varchar", Nullable: true},
			{Ordinal: 5, Name: "raw_blob", DataType: "varbinary", Nullable: true},
		},
		Indexes: []mysql.IndexInfo{
			{Name: "PRIMARY", IsPrimary: true, IsUnique: true, IndexType: "BTREE", Columns: []string{"order_id", "line_no"}},
			{Name: "idx_sku", IsUnique: false, IndexType: "BTREE", Columns: []string{"sku"}},
		},
	}
}

func TestQuoteIdentifierAndTable(t *testing.T) {
	if _, err := mysql.QuoteIdentifier(""); !errors.Is(err, mysql.ErrInvalidIdentifier) {
		t.Fatalf("empty identifier got %v, want ErrInvalidIdentifier", err)
	}
	if _, err := mysql.QuoteIdentifier("bad\x00ident"); !errors.Is(err, mysql.ErrInvalidIdentifier) {
		t.Fatalf("NUL identifier got %v, want ErrInvalidIdentifier", err)
	}
	q, err := mysql.QuoteIdentifier("audit`log 2026")
	if err != nil || q != "`audit``log 2026`" {
		t.Fatalf("QuoteIdentifier got %q err=%v", q, err)
	}
	qt, err := mysql.QuoteTable("dbmanager_sandbox", "café label")
	if err != nil || qt != "`dbmanager_sandbox`.`café label`" {
		t.Fatalf("QuoteTable got %q err=%v", qt, err)
	}
}

func TestFilterBuilderValidationAndEscaping(t *testing.T) {
	meta := fixtureOrderItemsMeta()

	whereSQL, args, fp1, err := BuildWhereClause(meta, []FilterCondition{
		{Column: "sku", Operator: "contains", Value: "100%_!alpha"},
		{Column: "note", Operator: "is_null"},
		{Column: "order_id", Operator: "in", Values: []string{"1", "2"}},
	})
	if err != nil {
		t.Fatalf("BuildWhereClause failed: %v", err)
	}
	if !strings.Contains(whereSQL, "`sku` LIKE ? ESCAPE '!'") || !strings.Contains(whereSQL, "`note` IS NULL") || !strings.Contains(whereSQL, "`order_id` IN (?, ?)") {
		t.Fatalf("unexpected WHERE SQL: %s", whereSQL)
	}
	if len(args) != 3 || args[0] != "%100!%!_!!alpha%" || args[1] != "1" || args[2] != "2" {
		t.Fatalf("unexpected args: %#v", args)
	}
	if strings.Count(whereSQL, "?") != len(args) {
		t.Fatalf("placeholder count %d != args %d", strings.Count(whereSQL, "?"), len(args))
	}

	// Same canonical filters produce identical fingerprint.
	_, _, fp2, err := BuildWhereClause(meta, []FilterCondition{
		{Column: "sku", Operator: "contains", Value: "100%_!alpha"},
		{Column: "note", Operator: "is_null"},
		{Column: "order_id", Operator: "in", Values: []string{"1", "2"}},
	})
	if err != nil || fp1 != fp2 {
		t.Fatalf("fingerprints differed: %q vs %q (err=%v)", fp1, fp2, err)
	}

	// Reject binary contains, unknown column, >16 filters.
	if _, _, _, err := BuildWhereClause(meta, []FilterCondition{{Column: "raw_blob", Operator: "contains", Value: "aa"}}); !errors.Is(err, ErrInvalidBrowseRequest) {
		t.Fatalf("binary contains got %v, want ErrInvalidBrowseRequest", err)
	}
	if _, _, _, err := BuildWhereClause(meta, []FilterCondition{{Column: "nonexistent", Operator: "eq", Value: "x"}}); !errors.Is(err, ErrInvalidBrowseRequest) {
		t.Fatalf("unknown filter column got %v, want ErrInvalidBrowseRequest", err)
	}
	tooMany := make([]FilterCondition, 17)
	for i := range tooMany {
		tooMany[i] = FilterCondition{Column: "sku", Operator: "eq", Value: "a"}
	}
	if _, _, _, err := BuildWhereClause(meta, tooMany); !errors.Is(err, ErrInvalidBrowseRequest) {
		t.Fatalf("17 filters got %v, want ErrInvalidBrowseRequest", err)
	}
}

func TestCursorSigningTamperingAndBinding(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	signer, err := NewCursorSigner([]byte("0123456789abcdef0123456789abcdef"), func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewCursorSigner failed: %v", err)
	}

	tok := CursorToken{
		ActorID:      "u-1",
		ConnectionID: "c-1",
		Schema:       "s-1",
		Table:        "t-1",
		Strategy:     StrategyKeyset,
		Direction:    DirectionNext,
		SortHash:     "sort-a",
		FilterHash:   "filter-a",
		Values:       []string{"10", "2"},
		BinaryMask:   []bool{false, false},
		Offset:       100,
	}
	encoded, err := signer.Encode(tok)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}

	decoded, err := signer.DecodeAndVerify(encoded, "u-1", "c-1", "s-1", "t-1", "sort-a", "filter-a")
	if err != nil || decoded.Offset != 100 || len(decoded.Values) != 2 {
		t.Fatalf("DecodeAndVerify valid cursor failed: %+v err=%v", decoded, err)
	}

	// Tamper signature char.
	tampered := encoded[:len(encoded)-1] + func() string {
		if encoded[len(encoded)-1] == 'A' {
			return "B"
		}
		return "A"
	}()
	if _, err := signer.DecodeAndVerify(tampered, "u-1", "c-1", "s-1", "t-1", "sort-a", "filter-a"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("tampered signature got %v, want ErrInvalidCursor", err)
	}

	// Cross-user, cross-table, sort change, filter change must reject.
	if _, err := signer.DecodeAndVerify(encoded, "u-2", "c-1", "s-1", "t-1", "sort-a", "filter-a"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("wrong actor got %v, want ErrInvalidCursor", err)
	}
	if _, err := signer.DecodeAndVerify(encoded, "u-1", "c-1", "s-1", "t-2", "sort-a", "filter-a"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("wrong table got %v, want ErrInvalidCursor", err)
	}
	if _, err := signer.DecodeAndVerify(encoded, "u-1", "c-1", "s-1", "t-1", "sort-b", "filter-a"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("sort mismatch got %v, want ErrInvalidCursor", err)
	}
	if _, err := signer.DecodeAndVerify(encoded, "u-1", "c-1", "s-1", "t-1", "sort-a", "filter-b"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("filter mismatch got %v, want ErrInvalidCursor", err)
	}

	// Expired cursor (>2h) must reject.
	now = now.Add(2*time.Hour + time.Minute)
	if _, err := signer.DecodeAndVerify(encoded, "u-1", "c-1", "s-1", "t-1", "sort-a", "filter-a"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expired cursor got %v, want ErrInvalidCursor", err)
	}
}

func TestPlannerKeysetOffsetAndConditions(t *testing.T) {
	meta := fixtureOrderItemsMeta()

	// 1. Default ordering uses composite PK (order_id ASC, line_no ASC) -> keyset + indexed.
	plan1, err := BuildBrowsePlan(meta, nil)
	if err != nil {
		t.Fatalf("BuildBrowsePlan default failed: %v", err)
	}
	if plan1.Strategy != StrategyKeyset || !plan1.SortIndexed || len(plan1.OrderCols) != 2 {
		t.Fatalf("unexpected default plan: %+v", plan1)
	}
	condFwd, argsFwd, err := BuildKeysetCondition(plan1.OrderCols, []string{"1", "2"}, []bool{false, false}, false)
	if err != nil || condFwd != "(`order_id`, `line_no`) > (?, ?)" || len(argsFwd) != 2 {
		t.Fatalf("composite forward tuple failed: cond=%q args=%v err=%v", condFwd, argsFwd, err)
	}
	condBack, _, err := BuildKeysetCondition(plan1.OrderCols, []string{"1", "2"}, []bool{false, false}, true)
	if err != nil || condBack != "(`order_id`, `line_no`) < (?, ?)" {
		t.Fatalf("composite backward tuple failed: cond=%q err=%v", condBack, err)
	}

	// 2. Non-unique indexed column (sku DESC) appends PK tie-breakers & uses disjunction if mixed.
	plan2, err := BuildBrowsePlan(meta, []SortSpec{{Column: "sku", Direction: "desc"}})
	if err != nil {
		t.Fatalf("BuildBrowsePlan sku DESC failed: %v", err)
	}
	if plan2.Strategy != StrategyKeyset || !plan2.SortIndexed || len(plan2.OrderCols) != 3 {
		t.Fatalf("expected 3 orderCols with PK tiebreakers, got %+v", plan2)
	}
	for _, s := range plan2.OrderCols {
		if s.Direction != "desc" {
			t.Fatalf("expected tie-breaker to match DESC: %+v", plan2.OrderCols)
		}
	}

	// Mixed direction condition builds lexicographic disjunction.
	mixedCond, mixedArgs, err := BuildKeysetCondition(
		[]SortSpec{{Column: "sku", Direction: "desc"}, {Column: "order_id", Direction: "asc"}},
		[]string{"SKU-B", "5"}, []bool{false, false}, false,
	)
	if err != nil || mixedCond != "((`sku` < ?) OR (`sku` = ? AND `order_id` > ?))" || len(mixedArgs) != 3 {
		t.Fatalf("mixed condition unexpected: %q args=%v err=%v", mixedCond, mixedArgs, err)
	}

	// 3. Nullable sort falls back to offset with warning.
	planNull, err := BuildBrowsePlan(meta, []SortSpec{{Column: "note", Direction: "asc"}})
	if err != nil {
		t.Fatalf("BuildBrowsePlan nullable failed: %v", err)
	}
	if planNull.Strategy != StrategyOffset || planNull.Warning == "" {
		t.Fatalf("nullable sort expected offset strategy + warning, got %+v", planNull)
	}

	// 4. Keyless table falls back to offset without failing.
	keyless := mysql.TableMetadata{
		Schema: "dbmanager_sandbox",
		Table:  mysql.TableSummary{Name: "keyless_events", Type: "BASE TABLE"},
		Columns: []mysql.ColumnInfo{
			{Ordinal: 1, Name: "event_code", DataType: "varchar", Nullable: false},
			{Ordinal: 2, Name: "status", DataType: "varchar", Nullable: false},
		},
	}
	planKeyless, err := BuildBrowsePlan(keyless, nil)
	if err != nil || planKeyless.Strategy != StrategyOffset || planKeyless.KeysetOK || planKeyless.Warning == "" {
		t.Fatalf("keyless plan unexpected: %+v err=%v", planKeyless, err)
	}
}
