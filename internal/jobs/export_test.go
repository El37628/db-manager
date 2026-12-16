package jobs

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/db-manager/db-manager/internal/database/mysql"
)

func TestExportRawCSV(t *testing.T) {
	tests := []struct {
		label  string
		value  []byte
		binary bool
		want   string
	}{
		{"null", nil, false, `\N`},
		{"empty text", []byte{}, false, `\E`},
		{"empty binary", []byte{}, true, `\B`},
		{"binary bytes", []byte{0x00, 0xff}, true, `\BAP8=`},
		{"ordinary Unicode", []byte("café, \"menu\"\n新"), false, "café, \"menu\"\n新"},
		{"carriage return", []byte("a\r\nb"), false, `\TYQ0KYg==`},
		{"leading BOM", []byte("\uFEFFid"), false, `\T77u/aWQ=`},
		{"leading escape", []byte(`\N`), false, `\\N`},
		{"invalid UTF-8 bytes", []byte{0xff}, false, `\B/w==`},
	}
	for _, tc := range tests {
		t.Run(tc.label, func(t *testing.T) {
			got := exportCSVCell("raw", tc.value, tc.binary)
			if got != tc.want {
				t.Fatalf("raw cell = %q, want %q", got, tc.want)
			}
			var output strings.Builder
			writer := csv.NewWriter(&output)
			if err := writeExportCSVRecord("raw", []string{got}, writer, &output); err != nil {
				t.Fatal(err)
			}
			writer.Flush()
			record, err := csv.NewReader(strings.NewReader(output.String())).Read()
			if err != nil || record[0] != tc.want {
				t.Fatalf("parsed CSV = %q, %v", record, err)
			}
		})
	}
}

func TestExportSpreadsheetCSV(t *testing.T) {
	values := []string{" leading text", "=1+1", "\t@SUM(1)", " －1", "a\",\n=1", "\rtest"}
	fields := make([]string, len(values))
	for i, value := range values {
		fields[i] = exportCSVCell("spreadsheet", []byte(value), false)
	}
	var output strings.Builder
	if err := writeExportCSVRecord("spreadsheet", fields, nil, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(output.String(), `" leading text","[text] =1+1","`) {
		t.Fatalf("unexpected CSV framing: %q", output.String())
	}
	record, err := csv.NewReader(strings.NewReader(output.String())).Read()
	if err != nil {
		t.Fatal(err)
	}
	if record[0] != values[0] || record[4] != values[4] {
		t.Fatalf("ordinary values changed or CSV framing broke: %q", record)
	}
	for _, index := range []int{1, 2, 3, 5} {
		if record[index] != "[text] "+values[index] {
			t.Errorf("protected value %q = %q", values[index], record[index])
		}
	}
	if err := writeExportCSVRecord("spreadsheet", []string{strings.Repeat("a", maxRecordSize)}, nil, io.Discard); !errors.Is(err, ErrRecordLimit) {
		t.Fatalf("oversize field error = %v", err)
	}
}

func TestExportSelectParameterizesBounds(t *testing.T) {
	columns := []mysql.ColumnInfo{{Name: "escaped`identifier", DataType: "varchar"}, {Name: "image", DataType: "blob"}}
	statement, args, err := exportSelect("`catalog`.`items`", columns, 701)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statement, "CAST(`escaped``identifier` AS CHAR CHARACTER SET utf8mb4)") ||
		!strings.Contains(statement, "CAST(`image` AS BINARY)") ||
		!strings.HasSuffix(statement, "FROM `catalog`.`items` LIMIT ?") {
		t.Fatalf("unexpected SELECT: %s", statement)
	}
	if len(args) != 3 || args[0] != maxRecordSize/2 || args[1] != maxRecordSize/2 || args[2] != int64(701) {
		t.Fatalf("unexpected arguments: %#v", args)
	}
}

func TestSQLExportLiterals(t *testing.T) {
	tests := []struct {
		value    []byte
		dataType string
		want     string
	}{
		{nil, "varchar", "NULL"},
		{[]byte{}, "varchar", "CONVERT(X'' USING utf8mb4)"},
		{[]byte("'\\\n\x00"), "text", "CONVERT(X'275c0a00' USING utf8mb4)"},
		{[]byte{0x00, 0xff}, "binary", "X'00ff'"},
		{[]byte{0x01, 0x01}, "bit", "b'100000001'"},
	}
	for _, tc := range tests {
		got, err := exportSQLCell(tc.value, tc.dataType)
		if err != nil || got != tc.want {
			t.Errorf("%q (%s) = %q, %v, want %q", tc.value, tc.dataType, got, err, tc.want)
		}
	}
}

func TestJSONLExportPreservesTypesAndOrdinalCells(t *testing.T) {
	columns := []mysql.ColumnInfo{
		{Name: "amount", ColumnType: "bigint unsigned", DataType: "bigint"},
		{Name: "file", ColumnType: "blob", DataType: "blob"},
		{Name: "label", ColumnType: "text", DataType: "text"},
		{Name: "parent", ColumnType: "int", DataType: "int"},
	}
	var output strings.Builder
	encoder := json.NewEncoder(&output)
	if err := writeExportHeader(exportJSONL, "", columns, nil, encoder, &output); err != nil {
		t.Fatal(err)
	}
	rows := []sql.RawBytes{[]byte("18446744073709551615"), []byte{0, 255}, {}, nil}
	if err := writeExportRow(exportJSONL, "", columns, rows, "", nil, encoder, &output); err != nil {
		t.Fatal(err)
	}
	want := "{\"columns\":[{\"name\":\"amount\",\"type\":\"bigint unsigned\",\"binary\":false},{\"name\":\"file\",\"type\":\"blob\",\"binary\":true},{\"name\":\"label\",\"type\":\"text\",\"binary\":false},{\"name\":\"parent\",\"type\":\"int\",\"binary\":false}]}\n" +
		"[\"18446744073709551615\",{\"base64\":\"AP8=\"},\"\",null]\n"
	if output.String() != want {
		t.Fatalf("JSON Lines = %s", output.String())
	}
}
