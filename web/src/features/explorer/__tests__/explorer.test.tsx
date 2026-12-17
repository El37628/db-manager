import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { resetCSRFToken } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

function renderExplorer(initialEntries: string[] = ["/"]) {
  const queryClient = createAppQueryClient({ retry: false });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={initialEntries}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Phase 2 lazy schema explorer & table structure", () => {
  beforeEach(() => {
    resetCSRFToken();
    useWorkspaceStore.getState().resetSessionUI();
    useWorkspaceStore.setState({
      themePreference: "light",
      resolvedTheme: "light",
      density: "comfortable",
      sidebarCollapsed: false,
      mobileNavOpen: false,
      activeConnectionId: null,
      expandedSchemas: {},
      liveAnnouncement: "",
    });
  });

  afterEach(() => {
    resetCSRFToken();
    vi.restoreAllMocks();
  });

  it("loads tables only on schema expand and displays composite PK, FKs, and estimated rows", async () => {
    const user = userEvent.setup();
    let tablesFetchCount = 0;

    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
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
                id: "u-admin",
                username: "admin",
                display_name: "Administrator",
                role: "admin",
                is_active: true,
                created_at: "2026-12-16T00:00:00Z",
              },
              csrf_token: "csrf-explorer-token-123456",
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/auth/csrf")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({ csrf_token: "csrf-explorer-token-123456" }),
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
                  id: "conn-mysql",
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
                  is_production: false,
                  created_at: "2026-12-16T00:00:00Z",
                  updated_at: "2026-12-16T00:00:00Z",
                },
              ],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-mysql/schemas")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              schemas: [
                {
                  name: "dbmanager_sandbox",
                  default_charset: "utf8mb4",
                  default_collation: "utf8mb4_unicode_ci",
                },
              ],
              cached: false,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.includes("/api/v1/connections/conn-mysql/tables")) {
        tablesFetchCount += 1;
        return Promise.resolve(
          new Response(
            JSON.stringify({
              schema: "dbmanager_sandbox",
              tables: [
                {
                  name: "order_items",
                  type: "BASE TABLE",
                  engine: "InnoDB",
                  estimated_rows: 2,
                  row_count_exact: false,
                  data_bytes: 16384,
                  index_bytes: 0,
                  collation: "utf8mb4_unicode_ci",
                  comment: "",
                },
                {
                  name: "active_customer_orders",
                  type: "VIEW",
                  engine: "",
                  estimated_rows: null,
                  row_count_exact: false,
                  data_bytes: 0,
                  index_bytes: 0,
                  collation: "",
                  comment: "",
                },
              ],
              cached: false,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.includes("/api/v1/connections/conn-mysql/table-metadata")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              metadata: {
                schema: "dbmanager_sandbox",
                table: {
                  name: "order_items",
                  type: "BASE TABLE",
                  engine: "InnoDB",
                  estimated_rows: 2,
                  row_count_exact: false,
                  data_bytes: 16384,
                  index_bytes: 0,
                  collation: "utf8mb4_unicode_ci",
                  comment: "",
                },
                columns: [
                  {
                    ordinal: 1,
                    name: "order_id",
                    column_type: "bigint unsigned",
                    data_type: "bigint",
                    nullable: false,
                    default_value: null,
                    key: "PRI",
                    extra: "",
                    collation: "",
                    comment: "",
                  },
                  {
                    ordinal: 2,
                    name: "line_no",
                    column_type: "int unsigned",
                    data_type: "int",
                    nullable: false,
                    default_value: null,
                    key: "PRI",
                    extra: "",
                    collation: "",
                    comment: "",
                  },
                ],
                indexes: [
                  {
                    name: "PRIMARY",
                    is_primary: true,
                    is_unique: true,
                    index_type: "BTREE",
                    columns: ["order_id", "line_no"],
                  },
                ],
                foreign_keys: [
                  {
                    name: "fk_order_items_order",
                    columns: ["order_id"],
                    referenced_schema: "dbmanager_sandbox",
                    referenced_table: "orders",
                    referenced_columns: ["id"],
                    update_rule: "CASCADE",
                    delete_rule: "CASCADE",
                  },
                ],
              },
              cached: false,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-mysql/browse")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              schema: "dbmanager_sandbox",
              table: "order_items",
              columns: [
                {
                  ordinal: 1,
                  name: "order_id",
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
                  name: "line_no",
                  column_type: "int unsigned",
                  data_type: "int",
                  nullable: false,
                  is_primary_key: true,
                  is_binary: false,
                  is_numeric: true,
                  sortable: true,
                  filterable: true,
                },
              ],
              rows: [
                {
                  cells: [
                    { is_null: false, is_binary: false, truncated: false, text: "1", byte_length: 1 },
                    { is_null: false, is_binary: false, truncated: false, text: "1", byte_length: 1 },
                  ],
                  row_key: { order_id: "1", line_no: "1" },
                },
              ],
              pagination: {
                strategy: "keyset",
                has_next: false,
                has_prev: false,
                page_size: 100,
                offset: 0,
                max_offset: 10000,
                keyset_supported: true,
                sort_indexed: true,
                key_columns: ["order_id", "line_no"],
              },
              estimated_rows: 2,
              row_count_exact: false,
              payload_truncated: false,
              payload_bytes: 256,
              duration_ms: 2,
              capabilities: {
                Dialect: "mysql",
                Version: "8.4.9",
                SupportsMaxExecutionTime: true,
                SupportsKillQuery: true,
                SupportsEstimatedRowCount: true,
                SupportsTransactionalDDL: false,
              },
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return Promise.resolve(new Response("Not Found", { status: 404 }));
    });

    renderExplorer(["/"]);

    const schemaBtn = await screen.findByRole("button", { name: "dbmanager_sandbox" }, { timeout: 3_000 });
    expect(schemaBtn).toHaveAttribute("aria-expanded", "false");
    expect(tablesFetchCount).toBe(0);

    await user.click(schemaBtn);
    await waitFor(() => {
      expect(tablesFetchCount).toBe(1);
    });
    expect(schemaBtn).toHaveAttribute("aria-expanded", "true");

    const orderItemsLink = await screen.findByRole("link", { name: /order_items/i });
    expect(screen.getByRole("link", { name: /active_customer_orders/i })).toBeInTheDocument();

    await user.click(orderItemsLink);

    const heading = await screen.findByRole("heading", { level: 1, name: /order_items/i });
    expect(heading).toHaveTextContent("dbmanager_sandbox.order_items");
    expect(await screen.findByText(/Keyset \(indexed\)/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Structure" }));
    expect(await screen.findByText("Estimated")).toBeInTheDocument();
    expect(screen.getByText("order_id, line_no")).toBeInTheDocument();
    expect(screen.getByText("fk_order_items_order")).toBeInTheDocument();
    expect(screen.getByText(/orders\(id\)/i)).toBeInTheDocument();
  });
});
