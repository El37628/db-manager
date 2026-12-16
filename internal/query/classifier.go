package query

import (
	"fmt"
	"strings"
	"unicode"
)

// ClassifiedStatement holds normalized single-statement metadata for read-only Phase 4 execution.
type ClassifiedStatement struct {
	CleanSQL      string
	StatementType string
	CanExplain    bool
}

type tokenKind int

const (
	tokWord tokenKind = iota
	tokQuotedIdent
	tokString
	tokNumber
	tokVar
	tokSemicolon
	tokLParen
	tokRParen
	tokPunct
)

type sqlToken struct {
	kind  tokenKind
	raw   string
	upper string
	start int
	end   int
}

// ClassifyReadOnlySQL tokenizes MySQL/MariaDB SQL (including executable /*! ... */ comments)
// and enforces single-statement read-only semantics.
func ClassifyReadOnlySQL(rawSQL string, maxSQLBytes int) (ClassifiedStatement, error) {
	if strings.ContainsRune(rawSQL, '\x00') {
		return ClassifiedStatement{}, fmt.Errorf("%w: NUL bytes are not allowed in SQL", ErrInvalidQuery)
	}
	if maxSQLBytes > 0 && len(rawSQL) > maxSQLBytes {
		return ClassifiedStatement{}, fmt.Errorf("%w: SQL exceeds maximum allowed length of %d bytes", ErrInvalidQuery, maxSQLBytes)
	}

	tokens, err := tokenizeMySQL(rawSQL)
	if err != nil {
		return ClassifiedStatement{}, err
	}
	if len(tokens) == 0 {
		return ClassifiedStatement{}, fmt.Errorf("%w: SQL statement is empty", ErrInvalidQuery)
	}

	cleanSQL := strings.TrimSpace(rawSQL)
	// Strip at most one trailing semicolon if nothing follows it.
	if tokens[len(tokens)-1].kind == tokSemicolon {
		semi := tokens[len(tokens)-1]
		tokens = tokens[:len(tokens)-1]
		cleanSQL = strings.TrimSpace(rawSQL[:semi.start])
	}
	if len(tokens) == 0 || cleanSQL == "" {
		return ClassifiedStatement{}, fmt.Errorf("%w: SQL statement is empty", ErrInvalidQuery)
	}

	// Reject any remaining semicolons anywhere in tokens -> multi-statement disabled.
	for _, tok := range tokens {
		if tok.kind == tokSemicolon {
			return ClassifiedStatement{}, fmt.Errorf("%w: multi-statement SQL execution is disabled", ErrUnsupportedSQL)
		}
	}

	first := tokens[0]
	if first.kind == tokLParen {
		return classifySelectFamily(cleanSQL, tokens)
	}
	if first.kind != tokWord {
		return ClassifiedStatement{}, fmt.Errorf("%w: SQL must start with a supported read-only keyword", ErrUnsupportedSQL)
	}

	switch first.upper {
	case "SELECT":
		return classifySelectFamily(cleanSQL, tokens)
	case "WITH":
		return classifyWithStatement(cleanSQL, tokens)
	case "SHOW":
		if containsForbiddenKeyword(tokens[1:]) {
			return ClassifiedStatement{}, fmt.Errorf("%w: disallowed clause inside SHOW statement", ErrUnsupportedSQL)
		}
		return ClassifiedStatement{CleanSQL: cleanSQL, StatementType: "SHOW", CanExplain: false}, nil
	case "DESCRIBE", "DESC":
		if containsForbiddenKeyword(tokens[1:]) {
			return ClassifiedStatement{}, fmt.Errorf("%w: disallowed clause inside DESCRIBE statement", ErrUnsupportedSQL)
		}
		return ClassifiedStatement{CleanSQL: cleanSQL, StatementType: "DESCRIBE", CanExplain: false}, nil
	case "EXPLAIN":
		return classifyExplainStatement(cleanSQL, tokens)
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "LOAD", "IMPORT", "TRUNCATE", "MERGE":
		return ClassifiedStatement{}, fmt.Errorf("%w: %s statements require write mode", ErrReadOnlyViolation, first.upper)
	case "LOCK", "BEGIN", "START", "COMMIT", "ROLLBACK", "SAVEPOINT", "XA":
		return ClassifiedStatement{}, fmt.Errorf("%w: locking or transaction control statements are disabled in read-only mode", ErrReadOnlyViolation)
	default:
		return ClassifiedStatement{}, fmt.Errorf("%w: statement %q is not allowed in Phase 4 read-only SQL workspace", ErrUnsupportedSQL, first.upper)
	}
}

func classifySelectFamily(cleanSQL string, tokens []sqlToken) (ClassifiedStatement, error) {
	// Skip balanced leading parentheses to confirm underlying query starts with SELECT or WITH.
	idx := 0
	for idx < len(tokens) && tokens[idx].kind == tokLParen {
		idx++
	}
	if idx >= len(tokens) || tokens[idx].kind != tokWord {
		return ClassifiedStatement{}, fmt.Errorf("%w: query must select rows using SELECT or WITH", ErrUnsupportedSQL)
	}
	switch tokens[idx].upper {
	case "SELECT", "VALUES":
		// Allowed read query forms.
	case "WITH":
		return classifyWithStatement(cleanSQL, tokens[idx:])
	default:
		if isWriteKeyword(tokens[idx].upper) {
			return ClassifiedStatement{}, fmt.Errorf("%w: %s is disabled in read-only mode", ErrReadOnlyViolation, tokens[idx].upper)
		}
		return ClassifiedStatement{}, fmt.Errorf("%w: query form %q is not supported", ErrUnsupportedSQL, tokens[idx].upper)
	}

	if err := validateReadOnlyTokens(tokens); err != nil {
		return ClassifiedStatement{}, err
	}
	return ClassifiedStatement{
		CleanSQL:      cleanSQL,
		StatementType: "SELECT",
		CanExplain:    true,
	}, nil
}

func classifyWithStatement(cleanSQL string, tokens []sqlToken) (ClassifiedStatement, error) {
	if err := validateReadOnlyTokens(tokens); err != nil {
		return ClassifiedStatement{}, err
	}
	// Verify the CTE body culminates in a top-level SELECT/VALUES/TABLE (or parenthesized SELECT).
	depth := 0
	foundTopSelect := false
	for i := 1; i < len(tokens); i++ {
		switch tokens[i].kind {
		case tokLParen:
			if depth == 0 && i+1 < len(tokens) && tokens[i+1].kind == tokWord && tokens[i+1].upper == "SELECT" {
				foundTopSelect = true
			}
			depth++
		case tokRParen:
			if depth > 0 {
				depth--
			}
		case tokWord:
			if depth == 0 {
				if tokens[i].upper == "SELECT" || tokens[i].upper == "VALUES" || tokens[i].upper == "TABLE" {
					foundTopSelect = true
				}
			}
		}
	}
	if !foundTopSelect {
		return ClassifiedStatement{}, fmt.Errorf("%w: WITH CTE must culminate in a SELECT query", ErrUnsupportedSQL)
	}
	return ClassifiedStatement{
		CleanSQL:      cleanSQL,
		StatementType: "WITH",
		CanExplain:    true,
	}, nil
}

func classifyExplainStatement(cleanSQL string, tokens []sqlToken) (ClassifiedStatement, error) {
	if len(tokens) < 2 {
		return ClassifiedStatement{}, fmt.Errorf("%w: incomplete EXPLAIN statement", ErrInvalidQuery)
	}
	idx := 1
	for idx < len(tokens) && tokens[idx].kind == tokWord {
		u := tokens[idx].upper
		if u == "ANALYZE" {
			return ClassifiedStatement{}, fmt.Errorf("%w: EXPLAIN ANALYZE executes statements and is disabled in read-only mode", ErrUnsupportedSQL)
		}
		if u == "EXTENDED" || u == "PARTITIONS" {
			idx++
			continue
		}
		if u == "FORMAT" {
			// Skip FORMAT [=] <fmt>
			idx++
			if idx < len(tokens) && tokens[idx].raw == "=" {
				idx++
			}
			if idx < len(tokens) {
				idx++
			}
			continue
		}
		break
	}
	if idx >= len(tokens) {
		return ClassifiedStatement{}, fmt.Errorf("%w: incomplete EXPLAIN target", ErrInvalidQuery)
	}
	// Allow EXPLAIN SELECT/WITH/(...) and EXPLAIN [schema.]table shorthand; reject DML/DDL.
	if err := validateReadOnlyTokens(tokens[idx:]); err != nil {
		return ClassifiedStatement{}, err
	}
	if tokens[idx].kind == tokWord && isDisallowedAdminOrRoutine(tokens[idx].upper) {
		return ClassifiedStatement{}, fmt.Errorf("%w: EXPLAIN target %q is not permitted", ErrUnsupportedSQL, tokens[idx].upper)
	}
	return ClassifiedStatement{
		CleanSQL:      cleanSQL,
		StatementType: "EXPLAIN",
		CanExplain:    false,
	}, nil
}

func validateReadOnlyTokens(tokens []sqlToken) error {
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.kind != tokWord {
			continue
		}
		u := tok.upper
		if isWriteKeyword(u) {
			return fmt.Errorf("%w: %s is disabled in read-only mode", ErrReadOnlyViolation, u)
		}
		if isDisallowedAdminOrRoutine(u) {
			return fmt.Errorf("%w: keyword %q is disabled in Phase 4 SQL workspace", ErrUnsupportedSQL, u)
		}
		switch u {
		case "INTO":
			if i+1 < len(tokens) {
				next := tokens[i+1]
				if next.kind == tokVar {
					return fmt.Errorf("%w: SELECT ... INTO user variable is disabled", ErrUnsupportedSQL)
				}
				if next.kind == tokWord && (next.upper == "OUTFILE" || next.upper == "DUMPFILE") {
					return fmt.Errorf("%w: SELECT ... INTO %s is disabled", ErrUnsupportedSQL, next.upper)
				}
			}
		case "FOR":
			if i+1 < len(tokens) && tokens[i+1].kind == tokWord {
				if tokens[i+1].upper == "UPDATE" || tokens[i+1].upper == "SHARE" {
					return fmt.Errorf("%w: row-locking clause FOR %s is disabled in read-only mode", ErrReadOnlyViolation, tokens[i+1].upper)
				}
			}
		case "LOCK":
			if i+1 < len(tokens) && tokens[i+1].kind == tokWord && tokens[i+1].upper == "IN" {
				return fmt.Errorf("%w: LOCK IN SHARE MODE is disabled in read-only mode", ErrReadOnlyViolation)
			}
		}
	}
	return nil
}

func containsForbiddenKeyword(tokens []sqlToken) bool {
	for _, t := range tokens {
		if t.kind != tokWord {
			continue
		}
		if isWriteKeyword(t.upper) || isDisallowedAdminOrRoutine(t.upper) {
			return true
		}
	}
	return false
}

func isWriteKeyword(upper string) bool {
	switch upper {
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "TRUNCATE", "MERGE", "LOAD", "IMPORT":
		return true
	default:
		return false
	}
}

func isDisallowedAdminOrRoutine(upper string) bool {
	switch upper {
	case "CREATE", "ALTER", "DROP", "RENAME",
		"CALL", "DO", "HANDLER", "PREPARE", "EXECUTE", "DEALLOCATE",
		"SET", "USE", "GRANT", "REVOKE", "FLUSH", "KILL", "RESET",
		"PURGE", "CHANGE", "INSTALL", "UNINSTALL", "SHUTDOWN",
		"BEGIN", "COMMIT", "ROLLBACK", "SAVEPOINT", "UNLOCK", "XA":
		return true
	default:
		return false
	}
}

func tokenizeMySQL(src string) ([]sqlToken, error) {
	tokens := make([]sqlToken, 0, 32)
	n := len(src)
	i := 0
	inExecComment := false

	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
			i++
			continue
		}

		// Close executable comment body if we entered /*! ... */ or /*M! ... */.
		if inExecComment && b == '*' && i+1 < n && src[i+1] == '/' {
			inExecComment = false
			i += 2
			continue
		}

		// Single-line '#' comment.
		if b == '#' {
			i++
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}

		// Single-line '-- ' comment (MySQL requires whitespace or EOF after --).
		if b == '-' && i+1 < n && src[i+1] == '-' {
			if i+2 == n || src[i+2] == ' ' || src[i+2] == '\t' || src[i+2] == '\n' || src[i+2] == '\r' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
		}

		// Block comment /* ... */ or executable comment /*! ... */ / /*M! ... */.
		if b == '/' && i+1 < n && src[i+1] == '*' {
			if i+2 < n && src[i+2] == '!' {
				inExecComment = true
				i += 3
				for i < n && src[i] >= '0' && src[i] <= '9' {
					i++
				}
				continue
			}
			if i+3 < n && (src[i+2] == 'M' || src[i+2] == 'm') && src[i+3] == '!' {
				inExecComment = true
				i += 4
				for i < n && src[i] >= '0' && src[i] <= '9' {
					i++
				}
				continue
			}
			endIdx := strings.Index(src[i+2:], "*/")
			if endIdx < 0 {
				return nil, fmt.Errorf("%w: unterminated block comment", ErrInvalidQuery)
			}
			i = i + 2 + endIdx + 2
			continue
		}

		// Single or double quoted string literals (supporting '' / "" and \' / \").
		if b == '\'' || b == '"' {
			quote := b
			start := i
			i++
			closed := false
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					i += 2
					continue
				}
				if c == quote {
					if i+1 < n && src[i+1] == quote {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%w: unterminated string literal", ErrInvalidQuery)
			}
			tokens = append(tokens, sqlToken{kind: tokString, raw: src[start:i], start: start, end: i})
			continue
		}

		// Backtick quoted identifier `...`.
		if b == '`' {
			start := i
			i++
			closed := false
			for i < n {
				if src[i] == '`' {
					if i+1 < n && src[i+1] == '`' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("%w: unterminated quoted identifier", ErrInvalidQuery)
			}
			tokens = append(tokens, sqlToken{kind: tokQuotedIdent, raw: src[start:i], start: start, end: i})
			continue
		}

		// Session / system variable (@foo, @@version).
		if b == '@' {
			start := i
			i++
			if i < n && src[i] == '@' {
				i++
			}
			for i < n && (isWordChar(src[i]) || src[i] == '.') {
				i++
			}
			tokens = append(tokens, sqlToken{kind: tokVar, raw: src[start:i], upper: strings.ToUpper(src[start:i]), start: start, end: i})
			continue
		}

		switch b {
		case ';':
			tokens = append(tokens, sqlToken{kind: tokSemicolon, raw: ";", start: i, end: i + 1})
			i++
			continue
		case '(':
			tokens = append(tokens, sqlToken{kind: tokLParen, raw: "(", start: i, end: i + 1})
			i++
			continue
		case ')':
			tokens = append(tokens, sqlToken{kind: tokRParen, raw: ")", start: i, end: i + 1})
			i++
			continue
		}

		// Numeric literal.
		if b >= '0' && b <= '9' {
			start := i
			for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.' || src[i] == 'e' || src[i] == 'E' || src[i] == 'x' || src[i] == 'X') {
				i++
			}
			tokens = append(tokens, sqlToken{kind: tokNumber, raw: src[start:i], start: start, end: i})
			continue
		}

		// Unquoted identifier or keyword.
		if isWordStart(b) {
			start := i
			for i < n && isWordChar(src[i]) {
				i++
			}
			raw := src[start:i]
			tokens = append(tokens, sqlToken{
				kind:  tokWord,
				raw:   raw,
				upper: strings.ToUpper(raw),
				start: start,
				end:   i,
			})
			continue
		}

		// Non-ASCII identifier start or punctuation.
		r := rune(b)
		if b >= 0x80 {
			for _, ru := range src[i:] {
				r = ru
				break
			}
			if unicode.IsLetter(r) {
				start := i
				for i < n {
					var cur rune
					var w int
					for idx, ru := range src[i:] {
						if idx == 0 {
							cur = ru
							w = len(string(ru))
						} else {
							break
						}
					}
					if unicode.IsLetter(cur) || unicode.IsDigit(cur) || cur == '_' || cur == '$' {
						i += w
					} else {
						break
					}
				}
				raw := src[start:i]
				tokens = append(tokens, sqlToken{
					kind:  tokWord,
					raw:   raw,
					upper: strings.ToUpper(raw),
					start: start,
					end:   i,
				})
				continue
			}
		}

		tokens = append(tokens, sqlToken{kind: tokPunct, raw: src[i : i+1], start: i, end: i + 1})
		i++
	}

	if inExecComment {
		return nil, fmt.Errorf("%w: unterminated executable comment", ErrInvalidQuery)
	}
	return tokens, nil
}

// TokenKind classifies lexical tokens emitted by TokenizeMySQL.
type TokenKind = tokenKind

const (
	TokWord        TokenKind = tokWord
	TokQuotedIdent TokenKind = tokQuotedIdent
	TokString      TokenKind = tokString
	TokNumber      TokenKind = tokNumber
	TokVar         TokenKind = tokVar
	TokSemicolon   TokenKind = tokSemicolon
	TokLParen      TokenKind = tokLParen
	TokRParen      TokenKind = tokRParen
	TokPunct       TokenKind = tokPunct
)

// Token represents a lexical token extracted from MySQL/MariaDB SQL.
type Token struct {
	Kind  TokenKind
	Raw   string
	Upper string
	Start int
	End   int
}

// TokenizeMySQL scans SQL including executable comments (/*! ... */ and /*M! ... */).
func TokenizeMySQL(src string) ([]Token, error) {
	raw, err := tokenizeMySQL(src)
	if err != nil {
		return nil, err
	}
	out := make([]Token, len(raw))
	for i, t := range raw {
		out[i] = Token{Kind: t.kind, Raw: t.raw, Upper: t.upper, Start: t.start, End: t.end}
	}
	return out, nil
}

func isWordStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '$'
}

func isWordChar(b byte) bool {
	return isWordStart(b) || (b >= '0' && b <= '9')
}
