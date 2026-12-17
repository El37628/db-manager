package query

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
)

func TestReadSchemaRestoresOrDiscardsPinnedConnection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		previous  driver.Value
		fail      bool
		wantClose bool
	}{
		{name: "restore existing schema", previous: "tenant\x60one"},
		{name: "discard after failed restore", previous: "tenant\x60one", fail: true, wantClose: true},
		{name: "discard when default schema was NULL", wantClose: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			raw := &schemaTestConn{schema: tc.previous, restoreFails: tc.fail}
			db := sql.OpenDB(schemaTestConnector{raw})
			defer db.Close()
			conn, err := db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			restore, err := useReadSchema(ctx, conn, "other")
			if err != nil {
				t.Fatalf("select alternate schema: %v", err)
			}
			if raw.schema != "other" {
				t.Fatalf("selected schema = %v", raw.schema)
			}
			restore()
			_ = conn.Close()
			if raw.closed != tc.wantClose {
				t.Fatalf("closed = %v, want %v", raw.closed, tc.wantClose)
			}
			if !tc.wantClose && raw.schema != tc.previous {
				t.Fatalf("restored schema = %v, want %v", raw.schema, tc.previous)
			}
		})
	}
}

type schemaTestConnector struct{ conn *schemaTestConn }

func (c schemaTestConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (schemaTestConnector) Driver() driver.Driver                          { return nil }

type schemaTestConn struct {
	schema       driver.Value
	restoreFails bool
	closed       bool
}

func (*schemaTestConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (*schemaTestConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }
func (c *schemaTestConn) Close() error                      { c.closed = true; return nil }

func (c *schemaTestConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if query != "SELECT DATABASE()" {
		return nil, errors.New("unexpected query")
	}
	return &schemaTestRows{value: c.schema}, nil
}

func (c *schemaTestConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	switch query {
	case "USE `other`":
		c.schema = "other"
	case "USE `tenant``one`":
		if c.restoreFails {
			return nil, errors.New("original default database disappeared")
		}
		c.schema = "tenant`one"
	default:
		return nil, errors.New("unexpected statement")
	}
	return driver.RowsAffected(0), nil
}

type schemaTestRows struct {
	value driver.Value
	read  bool
}

func (*schemaTestRows) Columns() []string { return []string{"DATABASE()"} }
func (*schemaTestRows) Close() error      { return nil }
func (r *schemaTestRows) Next(values []driver.Value) error {
	if r.read {
		return io.EOF
	}
	values[0], r.read = r.value, true
	return nil
}
