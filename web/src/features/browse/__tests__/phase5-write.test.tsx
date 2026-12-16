import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { RowDeleteDialog } from "@/features/browse/RowDeleteDialog";
import { RowEditorDialog } from "@/features/browse/RowEditorDialog";
import { SchemaOperationDialog } from "@/features/explorer/SchemaOperationDialog";
import { AdminAccessPanel } from "@/features/settings/AdminAccessPanel";
import { resetCSRFToken, type ColumnDescriptor, type ColumnInfo, type RowPayload } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useSqlWorkspaceStore } from "@/stores/sql-workspace-store";
import { useWorkspaceStore } from "@/stores/workspace-store";

function jsonResponse(payload: unknown, status = 200) {
  return Promise.resolve(
    new Response(JSON.stringify(payload), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

const SAMPLE_COLUMNS: ColumnDescriptor[] = [
  {
    ordinal: 1,
    name: "id",
    column_type: "bigint unsigned",
    data_type: "bigint",
    nullable: false,
    is_primary_key: true,
    is_binary: false,
    is_numeric: true,
    sortable: true,
    filterable: true,
  },
  {
    ordinal: 2,
    name: "display_name",
    column_type: "varchar(120)",
    data_type: "varchar",
    nullable: true,
    is_primary_key: false,
    is_binary: false,
    is_numeric: false,
    sortable: true,
    filterable: true,
  },
];

const SAMPLE_COLUMN_INFOS: ColumnInfo[] = [
  {
    name: "id",
    ordinal: 1,
    data_type: "bigint",
    column_type: "bigint unsigned",
    nullable: false,
    key: "PRI",
    default_value: null,
    extra: "auto_increment",
    collation: "",
    comment: "",
  },
  {
    name: "display_name",
    ordinal: 2,
    data_type: "varchar",
    column_type: "varchar(120)",
    nullable: true,
    key: "",
    default_value: null,
    extra: "",
    collation: "utf8mb4_unicode_ci",
    comment: "",
  },
];

const SAMPLE_ROW: RowPayload = {
  row_key: { id: "1" },
  cells: [
    { is_null: false, is_binary: false, truncated: false, text: "1", byte_length: 1 },
    { is_null: false, is_binary: false, truncated: false, text: "Original Name", byte_length: 13 },
  ],
};

describe("Phase 5 safe record editing, DDL, admin access, and write-mode SQL", () => {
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

  it("handles NULL vs DEFAULT modes, previews SQL, and surfaces 409 conflict without auto-retrying", async () => {
    const user = userEvent.setup();
    const onReloadRequested = vi.fn();
    const onCompleted = vi.fn();
    const onClose = vi.fn();
    let updateAttempts = 0;

    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/api/v1/auth/csrf")) {
        return jsonResponse({ csrf_token: "csrf-p5-test" });
      }
      if (url.endsWith("/mutations/preview")) {
        return jsonResponse({
          operation: "update",
          target: "dbmanager_sandbox.customers",
          sql_preview: "UPDATE `dbmanager_sandbox`.`customers` SET `display_name` = NULL WHERE `id` = ? LIMIT 1;",
          warnings: [],
          requires_confirmation: false,
          required_confirmation_text: "",
        });
      }
      if (url.endsWith("/rows/update")) {
        updateAttempts += 1;
        return jsonResponse(
          {
            error: {
              code: "stale_row",
              message: "Row was modified concurrently before update.",
              request_id: "req-conflict-1",
            },
            conflict_columns: ["display_name"],
          },
          409,
        );
      }
      return jsonResponse({ error: { code: "not_found", message: url, request_id: "1" } }, 404);
    });

    render(
      <RowEditorDialog
        open={true}
        mode="edit"
        connectionId="conn-1"
        schema="dbmanager_sandbox"
        table="customers"
        columns={SAMPLE_COLUMNS}
        metaColumns={SAMPLE_COLUMN_INFOS}
        row={SAMPLE_ROW}
        onClose={onClose}
        onCompleted={onCompleted}
        onReloadRequested={onReloadRequested}
      />,
    );

    await user.selectOptions(screen.getByLabelText("Value mode for display_name"), "null");
    expect(screen.getByText(/SQL NULL will be written/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Preview SQL" }));
    expect(await screen.findByText(/Parameterized SQL preview/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Apply update" }));
    expect(await screen.findByText(/Conflicting columns: display_name/i)).toBeInTheDocument();
    expect(updateAttempts).toBe(1);
    expect(onCompleted).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "Reload latest rows" }));
    expect(onReloadRequested).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("gates row deletion on exact target confirmation text", async () => {
    const user = userEvent.setup();
    const onDeleted = vi.fn();
    let deleteCalls = 0;

    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/api/v1/auth/csrf")) {
        return jsonResponse({ csrf_token: "csrf-p5-del" });
      }
      if (url.endsWith("/mutations/preview")) {
        return jsonResponse({
          operation: "delete",
          target: "dbmanager_sandbox.customers",
          sql_preview: "DELETE FROM `dbmanager_sandbox`.`customers` WHERE `id` = ? LIMIT 1;",
          warnings: ["Referenced by foreign key(s) on orders; deletion may fail or cascade."],
          requires_confirmation: true,
          required_confirmation_text: "dbmanager_sandbox.customers",
          confirmation_token: "signed-delete-tok",
        });
      }
      if (url.endsWith("/rows/delete")) {
        deleteCalls += 1;
        return jsonResponse({
          operation: "delete",
          target: "dbmanager_sandbox.customers",
          affected_rows: 1,
          sql_preview: "DELETE ...",
          duration_ms: 4,
        });
      }
      return jsonResponse({}, 404);
    });

    render(
      <RowDeleteDialog
        open={true}
        connectionId="conn-1"
        schema="dbmanager_sandbox"
        table="customers"
        columns={SAMPLE_COLUMNS}
        row={SAMPLE_ROW}
        onClose={vi.fn()}
        onDeleted={onDeleted}
        onReloadRequested={vi.fn()}
      />,
    );

    const confirmInput = await screen.findByLabelText(/Confirm target/i);
    await user.type(confirmInput, "wrong.table");
    await user.click(screen.getByRole("button", { name: "Delete row" }));
    expect(deleteCalls).toBe(0);
    expect(await screen.findByText(/Enter dbmanager_sandbox\.customers exactly/i)).toBeInTheDocument();

    await user.clear(confirmInput);
    await user.type(confirmInput, "dbmanager_sandbox.customers");
    await user.click(screen.getByRole("button", { name: "Delete row" }));
    await waitFor(() => {
      expect(deleteCalls).toBe(1);
      expect(onDeleted).toHaveBeenCalledTimes(1);
    });
  });

  it("previews structured DDL diff, enforces target confirmation, and invokes onApplied", async () => {
    const user = userEvent.setup();
    const onApplied = vi.fn();

    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/api/v1/auth/csrf")) {
        return jsonResponse({ csrf_token: "csrf-p5-ddl" });
      }
      if (url.endsWith("/schema/preview")) {
        return jsonResponse({
          operation: "drop_table",
          target: "dbmanager_sandbox.disposable_items",
          sql_preview: "DROP TABLE `dbmanager_sandbox`.`disposable_items`;",
          structure_diff: {
            before_summary: "2 columns, 1 index",
            after_summary: "Table removed permanently",
            changes: ["DROP TABLE"],
          },
          warnings: ["Dropping a table triggers an implicit commit and deletes all rows."],
          implicit_commit: true,
          required_confirmation_text: "dbmanager_sandbox.disposable_items",
          confirmation_token: "ddl-confirm-tok",
        });
      }
      if (url.endsWith("/schema/apply")) {
        return jsonResponse({
          operation: "drop_table",
          target: "dbmanager_sandbox.disposable_items",
          sql_preview: "DROP TABLE `dbmanager_sandbox`.`disposable_items`;",
          implicit_commit: true,
          cache_invalidated: true,
          duration_ms: 8,
        });
      }
      return jsonResponse({}, 404);
    });

    render(
      <SchemaOperationDialog
        open={true}
        operation="drop_table"
        connectionId="conn-1"
        schema="dbmanager_sandbox"
        table="disposable_items"
        existingColumns={SAMPLE_COLUMN_INFOS}
        onClose={vi.fn()}
        onApplied={onApplied}
      />,
    );

    await user.click(screen.getByRole("button", { name: "Preview DDL" }));
    expect(await screen.findByText(/Generated DDL preview/i)).toBeInTheDocument();
    expect(screen.getByText(/2 columns, 1 index/i)).toBeInTheDocument();

    await user.type(await screen.findByLabelText(/Confirm target/i), "dbmanager_sandbox.disposable_items");
    await user.click(screen.getByRole("button", { name: "Drop table" }));
    await waitFor(() => {
      expect(onApplied).toHaveBeenCalledWith("drop_table", "disposable_items");
    });
  });

  it("renders AdminAccessPanel users & audit trail and creates an operator account", async () => {
    const user = userEvent.setup();
    const users = [
      {
        id: "u-adm",
        username: "admin",
        display_name: "Administrator",
        role: "admin",
        is_active: true,
        created_at: "2026-12-16T00:00:00Z",
      },
    ];

    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/api/v1/auth/csrf")) {
        return jsonResponse({ csrf_token: "csrf-p5-adm" });
      }
      if (url.endsWith("/api/v1/users") && (!init?.method || init.method === "GET")) {
        return jsonResponse({ users });
      }
      if (url.endsWith("/api/v1/users") && init?.method === "POST") {
        const created = {
          id: "u-op-1",
          username: "op_alice",
          display_name: "Operator Alice",
          role: "operator",
          is_active: true,
          created_at: "2026-12-17T00:00:00Z",
        };
        users.push(created);
        return jsonResponse({ user: created }, 201);
      }
      if (url.includes("/api/v1/audit")) {
        return jsonResponse({
          events: [
            {
              id: "ev-1",
              request_id: "req-1",
              actor_user_id: "u-adm",
              connection_id: "conn-1",
              database_name: "dbmanager_sandbox",
              operation_category: "row.insert",
              status: "ok",
              duration_ms: 6,
              created_at: "2026-12-17T00:00:00Z",
            },
          ],
        });
      }
      return jsonResponse({}, 404);
    });

    render(<AdminAccessPanel />);
    expect(await screen.findByText("row.insert")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add user" }));
    await user.type(screen.getByLabelText("Account username"), "op_alice");
    await user.type(screen.getByLabelText("Display name"), "Operator Alice");
    await user.selectOptions(screen.getByLabelText("Workspace role"), "operator");
    await user.type(screen.getByLabelText(/Account password/i), "operator-strong-pass-99");
    await user.click(screen.getByRole("button", { name: "Create user" }));

    expect(await screen.findByText("op_alice")).toBeInTheDocument();
  });

  it("keeps SQL workspace read-only by default and supports opt-in write preview, tx begin, and rollback", async () => {
    const user = userEvent.setup();
    let txRolledBack = false;
    let writeExecuted = false;

    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url.endsWith("/api/v1/auth/status")) {
        return jsonResponse({ bootstrapped: true });
      }
      if (url.endsWith("/api/v1/auth/me")) {
        return jsonResponse({
          user: {
            id: "u-adm",
            username: "admin",
            display_name: "Admin",
            role: "admin",
            is_active: true,
            created_at: "2026-12-16T00:00:00Z",
          },
          csrf_token: "csrf-sql-p5",
        });
      }
      if (url.endsWith("/api/v1/ready")) {
        return jsonResponse({ status: "ready", storage: "ok" });
      }
      if (url.endsWith("/api/v1/connections")) {
        return jsonResponse({
          connections: [
            {
              id: "conn-w",
              name: "write-mysql",
              dialect: "mysql",
              host: "127.0.0.1",
              port: 13306,
              default_database: "dbmanager_sandbox",
              tls_mode: "preferred",
              username: "dbm_viewer",
              has_saved_password: true,
              write_username: "dbm_operator",
              has_write_password: true,
              can_write: true,
              read_only: false,
              is_production: true,
              created_at: "2026-12-16T00:00:00Z",
              updated_at: "2026-12-16T00:00:00Z",
            },
          ],
        });
      }
      if (url.includes("/schemas")) {
        return jsonResponse({
          schemas: [{ name: "dbmanager_sandbox", catalog: "def", table_count: 1 }],
          cached: false,
        });
      }
      if (url.endsWith("/transactions")) {
        return jsonResponse(
          {
            tx_id: "tx-p5-unit-1234",
            connection_id: "conn-w",
            schema: "dbmanager_sandbox",
            status: "open",
            statement_count: 0,
            ddl_implicit_commit_warning: "DDL triggers an implicit commit in MySQL/MariaDB and cannot be rolled back.",
            created_at: "2026-12-17T01:00:00Z",
            last_used_at: "2026-12-17T01:00:00Z",
            idle_expires_at: "2026-12-17T01:02:00Z",
            max_expires_at: "2026-12-17T01:05:00Z",
          },
          201,
        );
      }
      if (url.endsWith("/sql/write/preview")) {
        return jsonResponse({
          statement_type: "UPDATE",
          is_ddl: false,
          missing_where_warning: true,
          target: "write-mysql (dbmanager_sandbox)",
          sql_preview: "UPDATE customers SET tier = 'priority';",
          warnings: [
            "UPDATE statement has no top-level WHERE clause and may affect every row in the target table.",
          ],
          requires_confirmation: true,
          confirmation_token: "wsql-tok-1",
        });
      }
      if (url.endsWith("/sql/write/execute")) {
        writeExecuted = true;
        return jsonResponse({
          status: "completed",
          statement_type: "UPDATE",
          is_ddl: false,
          affected_rows: 1,
          duration_ms: 5,
          tx_id: "tx-p5-unit-1234",
          tx_state: "open",
          implicit_commit_possible: false,
        });
      }
      if (url.endsWith("/rollback")) {
        txRolledBack = true;
        return jsonResponse({
          tx_id: "tx-p5-unit-1234",
          connection_id: "conn-w",
          schema: "dbmanager_sandbox",
          status: "rolled_back",
          statement_count: 1,
          ddl_implicit_commit_warning: "DDL triggers an implicit commit in MySQL/MariaDB and cannot be rolled back.",
          created_at: "2026-12-17T01:00:00Z",
          last_used_at: "2026-12-17T01:01:00Z",
          idle_expires_at: "2026-12-17T01:03:00Z",
          max_expires_at: "2026-12-17T01:05:00Z",
        });
      }
      return jsonResponse({}, 404);
    });

    const queryClient = createAppQueryClient({ retry: false });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/sql"]}>
          <AppRoutes />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Defaults strictly to Read-only mode even for write-capable profiles.
    expect(await screen.findByText("Read-only mode")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Run query" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Enable write mode" }));
    expect(await screen.findByText("Write mode")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Begin transaction" }));
    expect(await screen.findByText(/DDL triggers an implicit commit/i)).toBeInTheDocument();
    expect(screen.getByLabelText("Connection")).toBeDisabled();

    const editor = screen.getByLabelText("SQL query editor");
    await user.clear(editor);
    await user.type(editor, "UPDATE customers SET tier = 'priority'");
    await user.click(screen.getByRole("button", { name: "Preview write SQL" }));

    expect(await screen.findByRole("dialog", { name: "Confirm write SQL statement" })).toBeInTheDocument();
    expect(screen.getByText(/no top-level WHERE clause/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Execute write SQL" }));
    expect(await screen.findByText("Write executed")).toBeInTheDocument();
    expect(writeExecuted).toBe(true);

    await user.click(screen.getByRole("button", { name: "Rollback transaction" }));
    expect(await screen.findByText(/Transaction rolled back/i)).toBeInTheDocument();
    expect(txRolledBack).toBe(true);
  });
});
