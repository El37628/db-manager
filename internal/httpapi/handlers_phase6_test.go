package httpapi

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadCSVUploadStreamsSingleFile(t *testing.T) {
	for _, test := range []struct {
		name  string
		file  string
		extra bool
		want  error
	}{
		{"CSV", "fixture.csv", false, nil},
		{"script", "fixture.sql", false, errMultipartCSV},
		{"extra part", "fixture.csv", true, errMultipartCSV},
	} {
		t.Run(test.name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			if err := writer.WriteField("options", `{"encoding":"plain"}`); err != nil {
				t.Fatal(err)
			}
			part, err := writer.CreateFormFile("file", test.file)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(part, "x,y\n1,2\n"); err != nil {
				t.Fatal(err)
			}
			if test.extra {
				if err := writer.WriteField("ignored", "unexpected"); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/imports", &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			options, reader, err := readCSVUpload(req)
			data := ""
			if err == nil {
				b, readErr := io.ReadAll(reader)
				data, err = string(b), readErr
			}
			if !errors.Is(err, test.want) {
				t.Fatalf("read result = %v, want %v", err, test.want)
			}
			if test.want == nil && (options.Encoding != "plain" || !strings.HasSuffix(data, "1,2\n")) {
				t.Fatalf("wrong options or file: %+v %q", options, data)
			}
		})
	}
}
