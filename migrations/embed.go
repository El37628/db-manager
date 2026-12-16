package migrations

import "embed"

// Files holds versioned internal SQLite SQL migrations in ascending filename order.
//
//go:embed *.sql
var Files embed.FS
