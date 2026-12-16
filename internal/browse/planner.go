package browse

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/db-manager/db-manager/internal/database/mysql"
)

const maxSortColumns = 8

// BrowsePlan captures resolved deterministic ordering and pagination strategy for a table or view.
type BrowsePlan struct {
	Strategy   string
	OrderCols  []SortSpec
	KeyCols    []string
	BinaryCols map[string]bool
	SortIndexed bool
	KeysetOK   bool
	Warning    string
	SortHash   string
}

// SelectDeterministicKey returns the highest-priority non-nullable primary or unique key column slice.
func SelectDeterministicKey(meta mysql.TableMetadata) ([]string, bool) {
	colByName := make(map[string]mysql.ColumnInfo, len(meta.Columns))
	for _, c := range meta.Columns {
		colByName[c.Name] = c
	}

	isAllNotNull := func(cols []string) bool {
		if len(cols) == 0 {
			return false
		}
		for _, name := range cols {
			info, ok := colByName[name]
			if !ok || info.Nullable {
				return false
			}
		}
		return true
	}

	for _, idx := range meta.Indexes {
		if idx.IsPrimary && isAllNotNull(idx.Columns) {
			return append([]string(nil), idx.Columns...), true
		}
	}
	for _, idx := range meta.Indexes {
		if !idx.IsPrimary && idx.IsUnique && isAllNotNull(idx.Columns) {
			return append([]string(nil), idx.Columns...), true
		}
	}
	return nil, false
}

// BuildBrowsePlan validates requested sort columns and derives either indexed keyset
// or bounded offset pagination with explicit warnings and sort fingerprint.
func BuildBrowsePlan(meta mysql.TableMetadata, requested []SortSpec) (BrowsePlan, error) {
	if len(requested) > maxSortColumns {
		return BrowsePlan{}, fmt.Errorf("%w: at most %d sort columns are allowed", ErrInvalidBrowseRequest, maxSortColumns)
	}

	colByName := make(map[string]mysql.ColumnInfo, len(meta.Columns))
	binaryCols := make(map[string]bool, len(meta.Columns))
	for _, c := range meta.Columns {
		colByName[c.Name] = c
		binaryCols[c.Name] = mysql.IsBinaryDataType(c.DataType)
	}

	cleanSort := make([]SortSpec, 0, len(requested))
	seen := make(map[string]bool, len(requested))
	hasNullableSort := false

	for _, s := range requested {
		colName := strings.TrimSpace(s.Column)
		info, ok := colByName[colName]
		if !ok {
			return BrowsePlan{}, fmt.Errorf("%w: unknown sort column %q", ErrInvalidBrowseRequest, s.Column)
		}
		if seen[colName] {
			return BrowsePlan{}, fmt.Errorf("%w: duplicate sort column %q", ErrInvalidBrowseRequest, colName)
		}
		seen[colName] = true

		dir := strings.ToLower(strings.TrimSpace(s.Direction))
		if dir == "" {
			dir = "asc"
		}
		if dir != "asc" && dir != "desc" {
			return BrowsePlan{}, fmt.Errorf("%w: unsupported sort direction %q", ErrInvalidBrowseRequest, s.Direction)
		}
		if info.Nullable {
			hasNullableSort = true
		}
		cleanSort = append(cleanSort, SortSpec{Column: info.Name, Direction: dir})
	}

	keyCols, hasKey := SelectDeterministicKey(meta)

	var orderCols []SortSpec
	var strategy string
	var warning string
	keysetSupported := hasKey

	if !hasKey {
		strategy = StrategyOffset
		orderCols = append(orderCols, cleanSort...)
		warning = "No non-nullable primary or unique key; using bounded offset pagination."
	} else if hasNullableSort {
		strategy = StrategyOffset
		orderCols = appendDeterministicTieBreakers(cleanSort, keyCols)
		warning = "Sorting by a nullable column uses bounded offset pagination."
	} else {
		strategy = StrategyKeyset
		orderCols = appendDeterministicTieBreakers(cleanSort, keyCols)
	}

	sortIndexed := false
	if len(cleanSort) == 0 {
		sortIndexed = hasKey
	} else {
		sortIndexed = isLeadingPrefixIndexed(meta.Indexes, cleanSort)
	}

	return BrowsePlan{
		Strategy:    strategy,
		OrderCols:   orderCols,
		KeyCols:     keyCols,
		BinaryCols:  binaryCols,
		SortIndexed: sortIndexed,
		KeysetOK:    keysetSupported,
		Warning:     warning,
		SortHash:    hashSortSpecs(orderCols),
	}, nil
}

func appendDeterministicTieBreakers(requested []SortSpec, keyCols []string) []SortSpec {
	out := make([]SortSpec, 0, len(requested)+len(keyCols))
	inOut := make(map[string]bool, len(requested)+len(keyCols))
	for _, s := range requested {
		out = append(out, s)
		inOut[s.Column] = true
	}

	tieDir := "asc"
	if len(requested) > 0 {
		tieDir = requested[len(requested)-1].Direction
	}
	for _, kc := range keyCols {
		if !inOut[kc] {
			out = append(out, SortSpec{Column: kc, Direction: tieDir})
			inOut[kc] = true
		}
	}
	return out
}

func isLeadingPrefixIndexed(indexes []mysql.IndexInfo, requested []SortSpec) bool {
	if len(requested) == 0 {
		return false
	}
	for _, idx := range indexes {
		if len(idx.Columns) < len(requested) {
			continue
		}
		matched := true
		for i, s := range requested {
			if idx.Columns[i] != s.Column {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func hashSortSpecs(specs []SortSpec) string {
	var b strings.Builder
	for i, s := range specs {
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString(s.Column)
		b.WriteByte(':')
		b.WriteString(s.Direction)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// BuildOrderByClause formats the ORDER BY clause for forward or reversed traversal.
func BuildOrderByClause(orderCols []SortSpec, reverse bool) (string, error) {
	if len(orderCols) == 0 {
		return "", nil
	}
	parts := make([]string, len(orderCols))
	for i, s := range orderCols {
		qCol, err := mysql.QuoteIdentifier(s.Column)
		if err != nil {
			return "", err
		}
		dir := strings.ToUpper(s.Direction)
		if reverse {
			if dir == "ASC" {
				dir = "DESC"
			} else {
				dir = "ASC"
			}
		}
		parts[i] = qCol + " " + dir
	}
	return "ORDER BY " + strings.Join(parts, ", "), nil
}

// BuildKeysetCondition constructs a strictly parameterized keyset predicate for forward or backward paging.
// Uses compact index-friendly tuple comparison `(a, b) > (?, ?)` whenever directions match uniformly,
// falling back to lexicographic disjunction for mixed ASC/DESC multi-column sorts.
func BuildKeysetCondition(orderCols []SortSpec, values []string, binaryMask []bool, backward bool) (string, []any, error) {
	n := len(orderCols)
	if n == 0 || len(values) != n || len(binaryMask) != n {
		return "", nil, ErrInvalidCursor
	}

	decodedVals := make([]any, n)
	quotedCols := make([]string, n)
	ops := make([]string, n)
	allSameOp := true

	for i, s := range orderCols {
		qCol, err := mysql.QuoteIdentifier(s.Column)
		if err != nil {
			return "", nil, err
		}
		quotedCols[i] = qCol

		isDesc := s.Direction == "desc"
		wantGT := !isDesc
		if backward {
			wantGT = !wantGT
		}
		if wantGT {
			ops[i] = ">"
		} else {
			ops[i] = "<"
		}
		if i > 0 && ops[i] != ops[0] {
			allSameOp = false
		}

		if binaryMask[i] {
			b, err := base64.StdEncoding.DecodeString(values[i])
			if err != nil {
				return "", nil, ErrInvalidCursor
			}
			decodedVals[i] = b
		} else {
			decodedVals[i] = values[i]
		}
	}

	if n == 1 {
		return fmt.Sprintf("%s %s ?", quotedCols[0], ops[0]), []any{decodedVals[0]}, nil
	}

	if allSameOp {
		placeholders := strings.Repeat("?, ", n)
		placeholders = strings.TrimSuffix(placeholders, ", ")
		return fmt.Sprintf("(%s) %s (%s)", strings.Join(quotedCols, ", "), ops[0], placeholders), decodedVals, nil
	}

	branches := make([]string, 0, n)
	args := make([]any, 0, n*(n+1)/2)
	for i := 0; i < n; i++ {
		conj := make([]string, 0, i+1)
		for j := 0; j < i; j++ {
			conj = append(conj, quotedCols[j]+" = ?")
			args = append(args, decodedVals[j])
		}
		conj = append(conj, fmt.Sprintf("%s %s ?", quotedCols[i], ops[i]))
		args = append(args, decodedVals[i])
		branches = append(branches, "("+strings.Join(conj, " AND ")+")")
	}
	return "(" + strings.Join(branches, " OR ") + ")", args, nil
}
