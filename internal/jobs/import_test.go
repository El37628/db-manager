package jobs

import (
	"encoding/csv"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestImportRawCSVFields(t *testing.T) {
	file, headers, err := openCSV(strings.NewReader("\ufeff\" café,name\",note,bytes\r\n"+
		"\\N,\\TCg0K,\\BAP8=\r\n\\E,\\\\N,\\B\r\n"), "raw")
	if err != nil || !reflect.DeepEqual(headers, []string{" café,name", "note", "bytes"}) {
		t.Fatalf("headers = %#v, %v", headers, err)
	}

	for index, want := range [][]any{{nil, "\n\r\n", []byte{0, 255}}, {"", `\N`, []byte{}}} {
		row, line, err := file.read()
		if err != nil || line != index+2 {
			t.Fatalf("read row %d = %#v, %d, %v", index, row, line, err)
		}
		for i, field := range row {
			got, err := decodeImportCell(field, "raw")
			if err != nil || !reflect.DeepEqual(got, want[i]) {
				t.Fatalf("row %d field %d = %#v, %v; want %#v", index, i, got, err, want[i])
			}
		}
	}
	if _, _, err := file.read(); !errors.Is(err, io.EOF) {
		t.Fatalf("read after last row: %v", err)
	}
}

func TestImportCSVRejectsInvalidHeaders(t *testing.T) {
	for _, input := range []string{"", "x,x\n", "\\N\n", "a,,b\n", "\"a\n"} {
		if _, _, err := openCSV(strings.NewReader(input), "raw"); !errors.Is(err, ErrCSV) {
			t.Errorf("open %q = %v; want invalid CSV", input, err)
		}
	}
}

func TestImportCSVBoundsAndLineNumbers(t *testing.T) {
	file, _, err := openCSV(strings.NewReader("id,text\n1,\"line 2\nline 3,\"\n2\n3,ok\n"), "plain")
	if err != nil {
		t.Fatal(err)
	}
	if row, line, err := file.read(); err != nil || line != 2 || row[1] != "line 2\nline 3," {
		t.Fatalf("multiline row = %#v, %d, %v", row, line, err)
	}
	if _, line, err := file.read(); !errors.Is(err, csv.ErrFieldCount) || line != 4 {
		t.Fatalf("wrong-width row = %d, %v", line, err)
	}
	if row, line, err := file.read(); err != nil || line != 5 || row[1] != "ok" {
		t.Fatalf("next row = %#v, %d, %v", row, line, err)
	}

	for _, input := range []string{strings.Repeat(",", maxColumns), "\"" + strings.Repeat("x", maxRecordSize)} {
		file, _, err := openCSV(strings.NewReader("name\n"+input), "plain")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := file.read(); !errors.Is(err, ErrRecordLimit) {
			t.Fatalf("overlong record = %v", err)
		}
	}
}

func TestImportPlanQuotesMetadataAndHandlesBinary(t *testing.T) {
	spec := specification{
		Target:  Target{Schema: "d`b", Table: "items"},
		Mapping: map[string]string{"payload": "bin`ary", "flags": "bits"},
	}
	headers := []string{"flags", "payload", "ignored"}
	columns := []importColumn{
		{name: "bin`ary", dataType: "blob"},
		{name: "bits", dataType: "bit"},
		{name: "computed", extra: "VIRTUAL GENERATED"},
		{name: "shape", dataType: "geometry"},
	}
	plan, err := planImport(spec, headers, columns)
	want := "INSERT INTO `d``b`.`items` (`bits`, `bin``ary`) VALUES (CAST(? AS UNSIGNED), UNHEX(?))"
	if err != nil || plan.statement != want {
		t.Fatalf("plan = %q, %v; want %q", plan.statement, err, want)
	}
	if got, issue := importArgument(`\BAP8=`, columns[0], "raw"); got != "00ff" || issue != "" {
		t.Fatalf("blob argument = %v, %q", got, issue)
	}
	if got, issue := importArgument(`\B//////////8=`, columns[1], "raw"); got != "18446744073709551615" || issue != "" {
		t.Fatalf("BIT argument = %v, %q", got, issue)
	}
	for _, destination := range []string{"bin`ary", "computed", "shape", "unknown"} {
		spec.Mapping["flags"] = destination
		if _, err := planImport(spec, headers, columns); !errors.Is(err, ErrMapping) {
			t.Errorf("map to %q = %v; want invalid mapping", destination, err)
		}
	}
}

func TestImportTemporalValuesArePassedToTheTarget(t *testing.T) {
	for _, test := range []struct {
		dataType string
		value    string
	}{
		{dataType: "date", value: "0000-00-00"},
		{dataType: "datetime", value: "0000-00-00 00:00:00"},
		{dataType: "datetime", value: "2026-12-17 00:04:05.123456"},
		{dataType: "timestamp", value: "2026-12-17 04:05:06.000001"},
	} {
		got, issue := importArgument(test.value, importColumn{dataType: test.dataType}, "raw")
		if got != test.value || issue != "" {
			t.Errorf("%s value = %q, %q; want unchanged %q", test.dataType, got, issue, test.value)
		}
	}
}
