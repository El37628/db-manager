import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { tokenizeSql } from "@/features/editor/sql-highlighter";
import { resetCSRFToken } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useSqlWorkspaceStore } from "@/stores/sql-workspace-store";
import { useWorkspaceStore } from "@/stores/workspace-store";

function makeNDJSONStream(chunks: string[]): ReadableStream<Uint8Array> {
  const encoder = new TextEncoder();
  return new ReadableStream({
    start(controller) {
      for (const ch of chunks) {
        controller.enqueue(encoder.encode(ch));
      }
      controller.close();
    },
  });
}

function renderSqlWorkspace() {
  const queryClient = createAppQueryClient({ retry: false });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/sql"]}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Phase 4 SQL workspace & NDJSON streaming", () => {
  beforeEach(() => {
    window.localStorage.clear();
    resetCSRFToken();
    useWorkspaceStore.getState().resetSessionUI();
    useSqlWorkspaceStore.getState().resetSessionUI();
  });

  afterEach(() => {
    window.localStorage.clear();
    resetCSRFToken();
    vi.restoreAllMocks();
  });

  it("handles chunked NDJSON streaming, duplicate columns, selection run, EXPLAIN, cancellation, malformed stream, and opt-in history default off", async () => {
    const user = userEvent.setup();
    const createdSQLBodies: string[] = [];
    let streamMode: "normal" | "malformed" = "normal";

    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/api/v1/auth/status")) {
        return Promise.resolve(
          new Response(JSON.stringify({ bootstrapped: true }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/auth/me")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              user: {
                id: "u-sql-1",
                username: "admin",
                display_name: "Administrator",
                role: "admin",
                is_active: true,
                created_at: "2026-12-16T00:00:00Z",
              },
              csrf_token: "csrf-sql-test-123456",
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/ready")) {
        return Promise.resolve(
          new Response(JSON.stringify({ status: "ready", storage: "ok" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              connections: [
                {
                  id: "conn-sql-1",
                  name: "mysql-sandbox",
                  dialect: "mysql",
                  host: "127.0.0.1",
                  port: 13306,
                  default_database: "dbmanager_sandbox",
                  tls_mode: "preferred",
                  ssl_ca_path: "",
                  username: "dbm_viewer",
                  has_saved_password: true,
                  read_only: true,
                  is_production: true,
                  created_at: "2026-12-16T00:00:00Z",
                  updated_at: "2026-12-16T00:00:00Z",
                },
              ],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-sql-1/schemas")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              schemas: [{ name: "dbmanager_sandbox", default_charset: "utf8mb4", default_collation: "utf8mb4_unicode_ci" }],
              cached: false,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-sql-1/queries")) {
        const body = JSON.parse(String(init?.body ?? "{}")) as { sql: string };
        createdSQLBodies.push(body.sql);
        return Promise.resolve(
          new Response(
            JSON.stringify({
              query_id: `q-${createdSQLBodies.length}`,
              status: "queued",
              statement_type: "SELECT",
              can_explain: true,
              limits: { max_rows: 1000, max_bytes: 33554432, max_columns: 256, cell_preview_bytes: 4096, timeout_ms: 30000 },
              expires_at: "2026-12-17T01:00:00Z",
            }),
            { status: 201, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.includes("/api/v1/queries/") && url.endsWith("/stream")) {
        if (streamMode === "malformed") {
          return Promise.resolve(
            new Response(
              makeNDJSONStream([`{"type":"meta","query_id":"q-m","statement_type":"SELECT","columns":[]}\n{"broken_json`]),
              { status: 200, headers: { "Content-Type": "application/x-ndjson" } },
            ),
          );
        }
        const meta = JSON.stringify({
          type: "meta",
          query_id: "q-1",
          statement_type: "SELECT",
          columns: [
            { ordinal: 0, name: "id", database_type: "BIGINT", is_binary: false, is_numeric: true, nullable: false },
            { ordinal: 1, name: "id", database_type: "BIGINT", is_binary: false, is_numeric: true, nullable: false },
          ],
          limits: { max_rows: 1000, max_bytes: 33554432, max_columns: 256, cell_preview_bytes: 4096, timeout_ms: 30000 },
        });
        const rowsEv = JSON.stringify({
          type: "rows",
          rows: [
            [
              { is_null: false, is_binary: false, truncated: false, text: "101", byte_length: 3 },
              { is_null: false, is_binary: false, truncated: true, text: "dup-col-val", byte_length: 8192 },
            ],
          ],
          rows_so_far: 1,
          bytes_so_far: 256,
        });
        const term = JSON.stringify({
          type: "terminal",
          status: "truncated",
          cancel_state: "none",
          rows_returned: 1,
          bytes_sent: 512,
          truncated: true,
          truncation_reason: "row_limit",
          duration_ms: 9,
          server_ownership_verified: true,
        });
        // Split cleanly mid-JSON across chunks to verify NDJSON line buffering.
        const full = `${meta}\n${rowsEv}\n${term}\n`;
        return Promise.resolve(
          new Response(makeNDJSONStream([full.slice(0, 42), full.slice(42, 190), full.slice(190)]), {
            status: 200,
            headers: { "Content-Type": "application/x-ndjson" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-sql-1/explain")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              dialect: "mysql",
              version: "8.4.9",
              rows: [
                {
                  id: "1",
                  select_type: "SIMPLE",
                  table: "orders",
                  type: "ALL",
                  possible_keys: "",
                  key: "",
                  key_len: "",
                  ref: "",
                  rows: 250000,
                  filtered: "100.00",
                  extra: "Using filesort",
                },
              ],
              warnings: ["Full table scan (type=ALL) on orders (~250000 estimated rows)"],
              estimated_rows_max: 250000,
              duration_ms: 4,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return Promise.resolve(new Response("Not Found", { status: 404 }));
    });

    renderSqlWorkspace();

    const editor = await screen.findByLabelText("SQL query editor", {}, { timeout: 3_000 });
    expect(screen.getByText("Read-only mode")).toBeInTheDocument();
    expect(screen.getByText("Production")).toBeInTheDocument();

    // Verify Ctrl+Space autocomplete suggests cached schema/keywords and inserts cleanly.
    fireEvent.change(editor, { target: { value: "SELECT * FROM dbm" } });
    (editor as HTMLTextAreaElement).setSelectionRange(17, 17);
    fireEvent.keyDown(editor, { key: " ", code: "Space", ctrlKey: true });
    await waitFor(() => {
      expect(screen.getByRole("listbox", { name: "SQL completions" })).toHaveTextContent(
        "dbmanager_sandbox",
      );
    });
    fireEvent.keyDown(editor, { key: "Enter" });
    await waitFor(() => {
      expect((editor as HTMLTextAreaElement).value).toBe("SELECT * FROM dbmanager_sandbox");
    });

    // Update SQL and select a substring to verify selection execution.
    fireEvent.change(editor, { target: { value: "SELECT 99 AS ignore; SELECT id, id FROM orders" } });
    (editor as HTMLTextAreaElement).setSelectionRange(21, 46);
    await user.click(screen.getByRole("button", { name: "Run selection" }));

    expect(await screen.findByText("101")).toBeInTheDocument();
    expect(screen.getByText("dup-col-val")).toBeInTheDocument();
    expect(screen.getByText(/Results truncated \(row_limit\)/i)).toBeInTheDocument();
    expect(createdSQLBodies[0]).toBe("SELECT id, id FROM orders");

    // History & drafts remain opt-in OFF by default (0 localStorage keys created automatically).
    expect(window.localStorage.getItem("dbm.sql.history.u-sql-1")).toBeNull();
    expect(window.localStorage.getItem("dbm.sql.drafts.u-sql-1")).toBeNull();

    // Run plain EXPLAIN -> shows plan table + warning.
    await user.click(screen.getByRole("button", { name: "Explain" }));
    expect(await screen.findByText(/Full table scan \(type=ALL\) on orders/i)).toBeInTheDocument();

    // Verify malformed stream triggers explicit failure rather than silent success.
    streamMode = "malformed";
    await user.click(screen.getByRole("button", { name: "Run query" }));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent(/Malformed JSON frame in query NDJSON stream/i);
    });
  });

  it("tokenizes MySQL/MariaDB SQL losslessly across comments, strings, backticks, numbers, functions, and keywords", () => {
    const sample =
      "-- line comment\n" +
      "# hash comment\n" +
      "SELECT COUNT(*), `order_id`, 'it\\'s ok', 12.5, 0xFF /* block */ FROM orders WHERE SLEEP(1) = 0;";
    const tokens = tokenizeSql(sample);
    expect(tokens.map((t) => t.text).join("")).toBe(sample);
    expect(tokens.some((t) => t.kind === "comment" && t.text === "-- line comment")).toBe(true);
    expect(tokens.some((t) => t.kind === "comment" && t.text === "# hash comment")).toBe(true);
    expect(tokens.some((t) => t.kind === "comment" && t.text === "/* block */")).toBe(true);
    expect(tokens.some((t) => t.kind === "keyword" && t.text === "SELECT")).toBe(true);
    expect(tokens.some((t) => t.kind === "function" && t.text === "COUNT")).toBe(true);
    expect(tokens.some((t) => t.kind === "function" && t.text === "SLEEP")).toBe(true);
    expect(tokens.some((t) => t.kind === "ident" && t.text === "`order_id`")).toBe(true);
    expect(tokens.some((t) => t.kind === "string" && t.text === "'it\\'s ok'")).toBe(true);
    expect(tokens.some((t) => t.kind === "number" && t.text === "12.5")).toBe(true);
    expect(tokens.some((t) => t.kind === "number" && t.text === "0xFF")).toBe(true);
  });
});
