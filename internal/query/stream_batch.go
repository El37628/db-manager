package query

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/browse"
)

const (
	streamMinBatchRows    = 16
	streamMaxBatchRows    = 128
	streamBatchBytes      = 64 << 10
	streamBatchDelay      = 40 * time.Millisecond
	streamTerminalReserve = 1024

	rowFrameStart = `{"type":"rows","rows":[`
	rowCountStart = `],"rows_so_far":`
	rowBytesStart = `,"bytes_so_far":`
	rowFrameEnd   = "}\n"
)

type streamBatch struct {
	rows     [][]byte
	bytes    int64
	rowLimit int
}

func (b *streamBatch) append(row []byte) {
	b.bytes += int64(len(row))
	if len(b.rows) > 0 {
		b.bytes++
	}
	b.rows = append(b.rows, row)
}

func (b *streamBatch) lengthWith(extra []byte, sentRows, bytesSent int64) int64 {
	rows := len(b.rows)
	bytes := b.bytes
	if extra != nil {
		bytes += int64(len(extra))
		if rows > 0 {
			bytes++
		}
		rows++
	}
	return bytes + int64(len(rowFrameStart)+len(rowCountStart)+len(rowBytesStart)+len(rowFrameEnd)) +
		decimalLen(sentRows+int64(rows)) + decimalLen(bytesSent)
}

func (b *streamBatch) flush(w io.Writer, flusher Flusher, sentRows, bytesSent *int64, full bool) error {
	if len(b.rows) == 0 {
		return nil
	}
	rowCount := *sentRows + int64(len(b.rows))
	frame := make([]byte, 0, b.lengthWith(nil, *sentRows, *bytesSent))
	frame = append(frame, rowFrameStart...)
	for i, row := range b.rows {
		if i > 0 {
			frame = append(frame, ',')
		}
		frame = append(frame, row...)
	}
	frame = append(frame, rowCountStart...)
	frame = strconv.AppendInt(frame, rowCount, 10)
	frame = append(frame, rowBytesStart...)
	frame = strconv.AppendInt(frame, *bytesSent, 10)
	frame = append(frame, rowFrameEnd...)
	if err := writeStreamFrame(w, bytesSent, frame); err != nil {
		return err
	}
	*sentRows = rowCount
	if flusher != nil {
		flusher.Flush()
	}

	if full && len(b.rows) == b.rowLimit && int64(len(frame)) < streamBatchBytes/2 {
		b.rowLimit = min(b.rowLimit*2, streamMaxBatchRows)
	} else if !full || int64(len(frame)) >= streamBatchBytes {
		b.rowLimit = max(b.rowLimit/2, streamMinBatchRows)
	}
	clear(b.rows)
	b.rows = b.rows[:0]
	b.bytes = 0
	return nil
}

func decimalLen(number int64) int64 {
	var length int64 = 1
	for number >= 10 {
		number /= 10
		length++
	}
	return length
}

type streamRow struct {
	data  []byte
	limit string
	err   error
}

func scanStreamRows(ctx context.Context, rows *sql.Rows, cols []ColumnMeta, limits AppliedLimits, out chan<- streamRow) {
	defer close(out)
	send := func(event streamRow) bool {
		select {
		case out <- event:
			return true
		case <-ctx.Done():
			return false
		}
	}

	raw := make([]sql.RawBytes, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}

	for count := 0; rows.Next(); count++ {
		if count >= limits.MaxRows {
			send(streamRow{limit: "row_limit"})
			return
		}
		if err := rows.Scan(dest...); err != nil {
			send(streamRow{err: err})
			return
		}
		data, err := encodeStreamRow(raw, cols, limits.CellPreviewBytes, limits.MaxBytes)
		if err != nil {
			send(streamRow{err: err})
			return
		}
		if data == nil {
			send(streamRow{limit: "byte_limit"})
			return
		}
		if !send(streamRow{data: data}) {
			return
		}
	}
	if err := rows.Err(); err != nil {
		send(streamRow{err: err})
	}
}

func encodeStreamRow(raw []sql.RawBytes, cols []ColumnMeta, previewBytes int, maxBytes int64) ([]byte, error) {
	row := append(make([]byte, 0, min(1024, maxBytes)), '[')
	for i, col := range cols {
		cell, err := json.Marshal(formatStreamCell(raw[i], col.IsBinary, previewBytes))
		if err != nil {
			return nil, err
		}
		if int64(len(row)+len(cell)+2) > maxBytes {
			return nil, nil
		}
		if i > 0 {
			row = append(row, ',')
		}
		row = append(row, cell...)
	}
	return append(row, ']'), nil
}

func formatStreamCell(raw sql.RawBytes, binary bool, previewBytes int) browse.CellPayload {
	fullLen := len(raw)
	binary = binary || !utf8.Valid(raw)
	if fullLen > previewBytes {
		end := previewBytes
		if !binary {
			for end > 0 && !utf8.RuneStart(raw[end]) {
				end--
			}
		}
		raw = raw[:end]
	}
	cell, _ := browse.FormatRawCell(raw, binary, int64(fullLen), previewBytes, false)
	return cell
}

func writeStreamFrame(w io.Writer, bytesSent *int64, frame []byte) error {
	n, err := w.Write(frame)
	*bytesSent += int64(n)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}
