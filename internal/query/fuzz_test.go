package query

import (
	"strings"
	"testing"
)

func FuzzClassifyReadOnlySQL(f *testing.F) {
	for _, seed := range []string{"", "SELECT 1;", "SELECT 'a;b'", "SHOW TABLES", "SELECT 名称 FROM 客户", "INSERT INTO sample VALUES (1)", "SELECT ("} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		const limit = 4096
		result, err := ClassifyReadOnlySQL(input, limit)
		if err != nil {
			return
		}
		if len(input) > limit || strings.ContainsRune(input, 0) || result.CleanSQL == "" {
			t.Fatalf("accepted input outside the read-only SQL envelope")
		}
		switch result.StatementType {
		case "SELECT", "WITH", "SHOW", "DESCRIBE", "EXPLAIN":
		default:
			t.Fatalf("accepted unrecognized statement type %q", result.StatementType)
		}
		tokens, err := TokenizeMySQL(input)
		if err != nil {
			t.Fatal(err)
		}
		last := 0
		for i, token := range tokens {
			if token.Start < last || token.End <= token.Start || token.End > len(input) ||
				input[token.Start:token.End] != token.Raw {
				t.Fatalf("invalid lexical token range")
			}
			if token.Kind == TokSemicolon && i != len(tokens)-1 {
				t.Fatalf("accepted an interior statement terminator")
			}
			last = token.End
		}
	})
}
