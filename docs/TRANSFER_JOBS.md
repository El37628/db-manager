# Import and export jobs

Open **Jobs** and choose the connection, database and table. Jobs start when a worker is free. Progress counts processed rows and bytes. An export appears as a download after the complete file is ready. A CSV import may also offer an error report containing the starting line, column where known, and a short reason for up to 100 rejected records. Reports omit cell values and database error text.

## Export formats

| Format | Scope and encoding |
|---|---|
| Raw CSV | One table or view, with a header. `\N` is SQL NULL, `\E` is empty text, doubled leading backslashes escape literal backslashes, `\B` plus base64 stores binary values, and `\T` plus base64 preserves text containing carriage returns or a leading BOM. Open raw CSV in a text tool or import it using **DB Manager raw CSV**. |
| Spreadsheet-safe CSV | Quotes every field and adds a visible `[text] ` prefix when a field resembles a formula, including after leading whitespace and control characters. Binary values use a visible `base64:` prefix. NULL and empty text both display blank. Spreadsheet interpretation varies by application and after re-saving. [OWASP CSV injection guidance](https://owasp.org/www-community/attacks/CSV_Injection) |
| JSON Lines | One metadata line with ordered column names and types, then one ordered array per row. SQL NULL is JSON `null`. Nonbinary values, including numbers and timestamps, are JSON strings. Binary values use an object with a `base64` field. |
| SQL | One base table. Choose its definition alone or its definition plus inserts, with generated columns omitted from inserts. Select an empty destination namespace with compatible SQL mode, time zone, engine and table dependencies before applying the file. Spatial column data is available through raw CSV and JSON Lines. |

Row exports use one SELECT, with consistency determined by the source engine and transaction settings. The SQL definition and row SELECT are separate statements. Concurrent DDL can change the table between them. No exact row count is run before the export. Very large records or rows beyond the configured cap fail the export and delete the partial file. SQL exports cover the chosen table definition and optional rows. Routines, triggers, grants, database creation, multi-table snapshots, and point-in-time recovery require a separate backup process.

## CSV import

1. Choose an InnoDB base table and select a UTF-8 CSV with a unique header row.
2. Preview up to five records and map CSV headers to distinct target columns. Omitted columns use the database's defaults. Plain CSV treats empty fields as empty text. Use DB Manager raw CSV to preserve SQL NULL, BIT, binary and empty values from a compatible export. Use matching database time zones for TIMESTAMP values and compatible SQL modes for legacy dates. MySQL and MariaDB apply the destination column’s precision and padding rules.
3. Choose how to commit, then queue the import.

| Mode | Behavior |
|---|---|
| Single transaction | All accepted target rows commit together. Any invalid or rejected row, timeout, or cancellation before commit rolls back the transaction. The transaction row cap applies. |
| Commit in batches | Commits groups of up to 100 input records. Rejected records are skipped if processing can continue. A malformed record or unrecoverable database failure stops the job and rolls back its open batch. Earlier committed batches remain. |

Write credentials need SELECT and INSERT on the target. Generated and spatial destination columns are excluded. InnoDB transaction boundaries apply to target rows. Trigger side effects on nontransactional tables and consumed auto-increment values can survive rollback.

Cancellation is a request to stop processing. A commit already in progress can finish before cancellation takes effect. When a commit cannot be confirmed, an import shows **Interrupted**. A restart also interrupts queued or running jobs. It never automatically replays an import. Inspect the target before retrying after interruption. The committed counter only includes writes the process confirmed and recorded before stopping.

## Access and limits

Downloads require the job owner and current access to the connection. Import reports also require current write access. A connection edit invalidates older downloads for that profile. Private files live in the state directory's `spool/` directory with restrictive permissions. File names are generated from job IDs. Active file transfers share the configured spool quota with uploads and partial files. The app rejects new work when queue or storage capacity is exhausted.

Use one DB Manager process per state directory. The transfer worker locks the spool against a second process. Expired files become unavailable immediately and are removed by background cleanup, which leaves an already open download available through its bounded request lifetime. Recent job metadata remains visible for up to seven days. The dashboard checks your 100 most recent jobs against your current connection permissions.

| Setting | Default |
|---|---|
| `APP_JOB_WORKERS` | 2 workers, with up to one active job per owner and profile |
| `APP_JOB_QUEUE` | 24 waiting jobs globally |
| `APP_JOB_PER_OWNER` | 4 active or waiting jobs |
| `APP_JOB_TIMEOUT` | 5 minutes each for queue wait and execution |
| `APP_JOB_ARTIFACT_TTL` | 1 hour after completion |
| `APP_JOB_SPOOL_BYTES` | 512 MiB combined spool quota |
| `APP_JOB_UPLOAD_BYTES` | 32 MiB per CSV upload |
| `APP_JOB_MAX_ROWS` | 1,000,000 processed rows per transfer |
| `APP_JOB_TRANSACTION_ROWS` | 10,000 rows per single-transaction import |

SQL script upload remains disabled. Transfer jobs use dedicated database pools. Protect the private state volume because uploaded CSVs and export files contain target data in plaintext while held on disk.
