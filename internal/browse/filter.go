package browse

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/db-manager/db-manager/internal/database/mysql"
)

const (
	maxFilterConditions = 16
	maxInValues         = 100
)

var likeEscaper = strings.NewReplacer(
	`!`, `!!`,
	`%`, `!%`,
	`_`, `!_`,
)

// EscapeLikePattern escapes LIKE wildcards and `!` using `!` as ESCAPE character.
func EscapeLikePattern(input string) string {
	return likeEscaper.Replace(input)
}

// BuildWhereClause validates filter conditions against table metadata and builds a parameterized
// SQL predicate alongside a canonical SHA-256 fingerprint for cursor binding.
func BuildWhereClause(meta mysql.TableMetadata, filters []FilterCondition) (string, []any, string, error) {
	if len(filters) > maxFilterConditions {
		return "", nil, "", fmt.Errorf("%w: at most %d filter conditions are allowed", ErrInvalidBrowseRequest, maxFilterConditions)
	}

	colByName := make(map[string]mysql.ColumnInfo, len(meta.Columns))
	for _, c := range meta.Columns {
		colByName[c.Name] = c
	}

	clauses := make([]string, 0, len(filters))
	args := make([]any, 0, len(filters))
	canonical := make([]FilterCondition, 0, len(filters))

	for _, f := range filters {
		colName := strings.TrimSpace(f.Column)
		colInfo, exists := colByName[colName]
		if !exists {
			return "", nil, "", fmt.Errorf("%w: unknown filter column %q", ErrInvalidBrowseRequest, f.Column)
		}
		qCol, err := mysql.QuoteIdentifier(colInfo.Name)
		if err != nil {
			return "", nil, "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidBrowseRequest, f.Column)
		}

		op := strings.ToLower(strings.TrimSpace(f.Operator))
		isBin := mysql.IsBinaryDataType(colInfo.DataType)

		switch op {
		case "eq":
			clauses = append(clauses, qCol+" = ?")
			args = append(args, f.Value)
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "neq":
			clauses = append(clauses, qCol+" <> ?")
			args = append(args, f.Value)
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "lt":
			clauses = append(clauses, qCol+" < ?")
			args = append(args, f.Value)
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "lte":
			clauses = append(clauses, qCol+" <= ?")
			args = append(args, f.Value)
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "gt":
			clauses = append(clauses, qCol+" > ?")
			args = append(args, f.Value)
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "gte":
			clauses = append(clauses, qCol+" >= ?")
			args = append(args, f.Value)
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "contains":
			if isBin {
				return "", nil, "", fmt.Errorf("%w: contains operator is unsupported on binary column %q", ErrInvalidBrowseRequest, colInfo.Name)
			}
			clauses = append(clauses, qCol+` LIKE ? ESCAPE '!'`)
			args = append(args, "%"+EscapeLikePattern(f.Value)+"%")
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "starts_with":
			if isBin {
				return "", nil, "", fmt.Errorf("%w: starts_with operator is unsupported on binary column %q", ErrInvalidBrowseRequest, colInfo.Name)
			}
			clauses = append(clauses, qCol+` LIKE ? ESCAPE '!'`)
			args = append(args, EscapeLikePattern(f.Value)+"%")
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Value: f.Value})
		case "is_null":
			clauses = append(clauses, qCol+" IS NULL")
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op})
		case "is_not_null":
			clauses = append(clauses, qCol+" IS NOT NULL")
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op})
		case "in":
			if len(f.Values) == 0 || len(f.Values) > maxInValues {
				return "", nil, "", fmt.Errorf("%w: IN filter requires between 1 and %d values", ErrInvalidBrowseRequest, maxInValues)
			}
			placeholders := make([]string, len(f.Values))
			valsCopy := make([]string, len(f.Values))
			for i, v := range f.Values {
				placeholders[i] = "?"
				valsCopy[i] = v
				args = append(args, v)
			}
			clauses = append(clauses, qCol+" IN ("+strings.Join(placeholders, ", ")+")")
			canonical = append(canonical, FilterCondition{Column: colInfo.Name, Operator: op, Values: valsCopy})
		default:
			return "", nil, "", fmt.Errorf("%w: unsupported filter operator %q", ErrInvalidBrowseRequest, f.Operator)
		}
	}

	rawFP, err := json.Marshal(canonical)
	if err != nil {
		return "", nil, "", fmt.Errorf("encode filter fingerprint: %w", err)
	}
	sum := sha256.Sum256(rawFP)
	return strings.Join(clauses, " AND "), args, hex.EncodeToString(sum[:]), nil
}
