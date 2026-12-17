import {
  ApiClientError,
  type ApiErrorDetail,
  type CellPayload,
  type SqlStreamMetaEvent,
  type SqlStreamRowsEvent,
  type SqlStreamTerminalEvent,
} from "@/lib/api/client";

const CLIENT_MAX_ROWS = 10_000;
const CLIENT_MAX_BYTES = 32 * 1024 * 1024;
const ROW_FLUSH_INTERVAL_MS = 50;
const ROW_FLUSH_BATCH_COUNT = 200;

export interface StreamQueryHandlers {
  onMeta: (meta: SqlStreamMetaEvent) => void;
  onRowsBatch: (rows: CellPayload[][], rowsSoFar: number, bytesSoFar: number) => void;
  onTerminal: (term: SqlStreamTerminalEvent) => void;
  onError: (err: Error) => void;
}

export async function streamSqlQuery(
  queryId: string,
  handlers: StreamQueryHandlers,
  signal?: AbortSignal,
): Promise<void> {
  const response = await fetch(`/api/v1/queries/${encodeURIComponent(queryId)}/stream`, {
    method: "GET",
    headers: {
      Accept: "application/x-ndjson",
    },
    credentials: "same-origin",
    signal,
  });

  if (signal?.aborted) {
    await response.body?.cancel().catch(() => undefined);
    return;
  }

  if (!response.ok) {
    const contentType = response.headers.get("content-type") ?? "";
    if (contentType.includes("application/json")) {
      try {
        const payload = (await response.json()) as { error?: Partial<ApiErrorDetail> };
        const err = new ApiClientError(
          response.status,
          payload.error?.code ?? "http_error",
          payload.error?.message ?? `Stream failed with status ${response.status}`,
          payload.error?.request_id ?? response.headers.get("X-Request-ID") ?? "",
        );
        if (!signal?.aborted) handlers.onError(err);
        return;
      } catch {
        // Fall through to generic status error below.
      }
    }
    if (signal?.aborted) return;
    handlers.onError(
      new ApiClientError(
        response.status,
        "http_error",
        `Query stream failed with status ${response.status}`,
        response.headers.get("X-Request-ID") ?? "",
      ),
    );
    return;
  }

  if (!response.body) {
    handlers.onError(new Error("Query response did not provide a readable stream"));
    return;
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let totalBytes = 0;
  let totalRows = 0;
  let sawTerminal = false;
  let pendingRows: CellPayload[][] = [];
  let latestRowsSoFar = 0;
  let latestBytesSoFar = 0;
  let flushTimer: ReturnType<typeof setTimeout> | null = null;

  const flushRows = () => {
    if (flushTimer !== null) {
      clearTimeout(flushTimer);
      flushTimer = null;
    }
    if (signal?.aborted) {
      pendingRows = [];
      return;
    }
    if (pendingRows.length === 0) {
      return;
    }
    const batch = pendingRows;
    pendingRows = [];
    handlers.onRowsBatch(batch, latestRowsSoFar, latestBytesSoFar);
  };

  const scheduleFlush = () => {
    if (pendingRows.length >= ROW_FLUSH_BATCH_COUNT) {
      flushRows();
      return;
    }
    if (flushTimer === null) {
      flushTimer = setTimeout(flushRows, ROW_FLUSH_INTERVAL_MS);
    }
  };

  const processLine = (rawLine: string): "continue" | "terminal" | "abort" => {
    const trimmed = rawLine.trim();
    if (!trimmed) {
      return "continue";
    }
    if (sawTerminal) {
      return "terminal";
    }
    let parsed: unknown;
    try {
      parsed = JSON.parse(trimmed);
    } catch {
      flushRows();
      handlers.onError(new Error("Malformed JSON frame in query NDJSON stream"));
      return "abort";
    }
    if (!parsed || typeof parsed !== "object" || !("type" in parsed)) {
      flushRows();
      handlers.onError(new Error("Invalid event frame in query NDJSON stream"));
      return "abort";
    }

    const kind = (parsed as { type: unknown }).type;
    if (kind === "meta") {
      handlers.onMeta(parsed as SqlStreamMetaEvent);
      return "continue";
    }
    if (kind === "rows") {
      const ev = parsed as SqlStreamRowsEvent;
      if (Array.isArray(ev.rows) && ev.rows.length > 0) {
        const remaining = Math.max(0, CLIENT_MAX_ROWS - totalRows);
        const accepted = ev.rows.slice(0, remaining);
        if (accepted.length > 0) {
          totalRows += accepted.length;
          pendingRows.push(...accepted);
          latestRowsSoFar = Math.max(ev.rows_so_far ?? totalRows, totalRows);
          latestBytesSoFar = ev.bytes_so_far ?? totalBytes;
          scheduleFlush();
        }
        if (totalRows >= CLIENT_MAX_ROWS && accepted.length < ev.rows.length) {
          flushRows();
          sawTerminal = true;
          handlers.onTerminal({
            type: "terminal",
            status: "truncated",
            cancel_state: "local_stopped",
            rows_returned: totalRows,
            bytes_sent: totalBytes,
            truncated: true,
            truncation_reason: "client_row_limit",
            duration_ms: 0,
            server_ownership_verified: false,
          });
          return "abort";
        }
      }
      return "continue";
    }
    if (kind === "terminal") {
      flushRows();
      sawTerminal = true;
      handlers.onTerminal(parsed as SqlStreamTerminalEvent);
      return "terminal";
    }
    return "continue";
  };

  const onAbort = () => {
    flushRows();
    void reader.cancel().catch(() => undefined);
  };
  signal?.addEventListener("abort", onAbort, { once: true });
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (signal?.aborted) return;
      if (done) {
        break;
      }
      totalBytes += value.byteLength;
      if (totalBytes > CLIENT_MAX_BYTES) {
        flushRows();
        sawTerminal = true;
        await reader.cancel().catch(() => undefined);
        handlers.onTerminal({
          type: "terminal",
          status: "truncated",
          cancel_state: "local_stopped",
          rows_returned: totalRows,
          bytes_sent: totalBytes,
          truncated: true,
          truncation_reason: "client_byte_limit",
          duration_ms: 0,
          server_ownership_verified: false,
        });
        return;
      }

      buffer += decoder.decode(value, { stream: true });
      let nlIdx = buffer.indexOf("\n");
      while (nlIdx !== -1) {
        const line = buffer.slice(0, nlIdx);
        buffer = buffer.slice(nlIdx + 1);
        const action = processLine(line);
        if (action === "abort") {
          await reader.cancel().catch(() => undefined);
          return;
        }
        nlIdx = buffer.indexOf("\n");
      }
    }

    buffer += decoder.decode();
    if (buffer.trim()) {
      const action = processLine(buffer);
      if (action === "abort") {
        return;
      }
    }
    flushRows();

    if (!sawTerminal) {
      handlers.onError(
        new Error("Query stream ended unexpectedly before receiving a terminal status event"),
      );
    }
  } catch (err) {
    flushRows();
    if (signal?.aborted) {
      return;
    }
    handlers.onError(err instanceof Error ? err : new Error("Query stream interrupted"));
  } finally {
    if (flushTimer !== null) {
      clearTimeout(flushTimer);
    }
    signal?.removeEventListener("abort", onAbort);
    reader.releaseLock();
  }
}
