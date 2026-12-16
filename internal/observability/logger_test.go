package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestNewLoggerRedactsSensitiveFields(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger("info", "json", &buf)

	ctx := WithRequestID(context.Background(), "req-abc-123")
	if got := RequestIDFromContext(ctx); got != "req-abc-123" {
		t.Fatalf("RequestIDFromContext = %q, want req-abc-123", got)
	}

	logger.InfoContext(ctx, "auth attempt",
		"request_id", RequestIDFromContext(ctx),
		"password", "super-secret-value",
		"db_dsn", "user:pass@tcp(127.0.0.1:3306)/db",
		"master_key_hex", "deadbeef",
		"safe_field", "visible",
	)

	out := buf.String()
	if strings.Contains(out, "super-secret-value") || strings.Contains(out, "deadbeef") {
		t.Fatalf("sensitive value leaked in logs: %s", out)
	}

	var parsed map[string]any
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid json log: %v", err)
	}
	if parsed["password"] != "[REDACTED]" || parsed["db_dsn"] != "[REDACTED]" || parsed["master_key_hex"] != "[REDACTED]" {
		t.Fatalf("expected [REDACTED] values, got: %v", parsed)
	}
	if parsed["safe_field"] != "visible" {
		t.Fatalf("safe_field = %v, want visible", parsed["safe_field"])
	}
}
