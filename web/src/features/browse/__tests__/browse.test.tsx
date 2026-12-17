import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { BrowsePageCache, browsePageCache } from "@/features/browse/page-cache";
import { resetCSRFToken, type BrowsePageResponse } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

function makePageResponse(overrides?: Partial<BrowsePageResponse>): BrowsePageResponse {
  return {
    schema: "dbmanager_sandbox",
    table: "edge_data_types",
    columns: [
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
        name: "u64_val",
        column_type: "bigint unsigned",
        data_type: "bigint",
        nullable: false,
        is_primary_key: false,
        is_binary: false,
        is_numeric: true,
        sortable: true,
        filterable: true,
      },
      {
        ordinal: 3,
        name: "nullable_note",
        column_type: "varchar(120)",
        data_type: "varchar",
        nullable: true,
        is_primary_key: false,
        is_binary: false,
        is_numeric: false,
        sortable: true,
        filterable: true,
      },
      {
        ordinal: 4,
        name: "empty_text",
        column_type: "varchar(64)",
        data_type: "varchar",
        nullable: false,
        is_primary_key: false,
        is_binary: false,
        is_numeric: false,
        sortable: true,
        filterable: true,
      },
      {
        ordinal: 5,
        name: "bin_payload",
        column_type: "varbinary(255)",
        data_type: "varbinary",
        nullable: true,
        is_primary_key: false,
        is_binary: true,
        is_numeric: false,
        sortable: true,
        filterable: true,
      },
      {
        ordinal: 6,
        name: "large_text",
        column_type: "mediumtext",
        data_type: "mediumtext",
        nullable: true,
        is_primary_key: false,
        is_binary: false,
        is_numeric: false,
        sortable: true,
        filterable: true,
      },
    ],
    rows: [
      {
        cells: [
          { is_null: false, is_binary: false, truncated: false, text: "1", byte_length: 1 },
          { is_null: false, is_binary: false, truncated: false, text: "18446744073709551615", byte_length: 20 },
          { is_null: true, is_binary: false, truncated: false, byte_length: 0 },
          { is_null: false, is_binary: false, truncated: false, text: "", byte_length: 0 },
          { is_null: false, is_binary: true, truncated: false, binary_base64: "3q2+7wABAg==", byte_length: 7 },
          { is_null: false, is_binary: false, truncated: true, text: "AAAA-preview", byte_length: 6000 },
        ],
        row_key: { id: "1" },
      },
    ],
    pagination: {
      strategy: "keyset",
      next_cursor: "cursor-page-2",
      has_next: true,
      has_prev: false,
      page_size: 100,
      offset: 0,
      max_offset: 10000,
      keyset_supported: true,
      sort_indexed: true,
      key_columns: ["id"],
    },
    estimated_rows: 4,
    row_count_exact: false,
    payload_truncated: false,
    payload_bytes: 1024,
    duration_ms: 3,
    capabilities: {
      Dialect: "mysql",
      Version: "8.4.9",
      SupportsMaxExecutionTime: true,
      SupportsKillQuery: true,
      SupportsEstimatedRowCount: true,
      SupportsTransactionalDDL: false,
    },
    ...overrides,
  };
}

function renderBrowse(initialPath = "/connections/conn-1/schemas/dbmanager_sandbox/tables/edge_data_types") {
  const queryClient = createAppQueryClient({ retry: false });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Phase 3 browse page cache LRU eviction", () => {
  it("enforces max 5 pages per tab and global byte cap cleanly", () => {
    const cache = new BrowsePageCache({
      maxPagesPerTab: 5,
      maxBytesPerTab: 100_000,
      maxBytesGlobal: 10_000,
    });
    const sample = makePageResponse({ payload_bytes: 2000 });
    for (let i = 1; i <= 6; i++) {
      cache.set("tab-a", `k-${i}`, sample);
    }
    expect(cache.get("tab-a", "k-1")).toBeUndefined();
    expect(cache.get("tab-a", "k-6")).toBeDefined();
    expect(cache.stats().tabCounts["tab-a"]).toBe(5);

    // Trigger global byte eviction (>10,000 bytes).
    cache.set("tab-b", "b-1", sample);
    expect(cache.stats().totalBytes).toBeLessThanOrEqual(10_000);
    cache.evictTab("tab-a");
    expect(cache.stats().tabCounts["tab-a"]).toBeUndefined();
  });
});

describe("Phase 3 virtualized table browser UI", () => {
  beforeEach(() => {
    resetCSRFToken();
    browsePageCache.clearAll();
    useWorkspaceStore.getState().resetSessionUI();
    useWorkspaceStore.setState({
      themePreference: "light",
      resolvedTheme: "light",
      density: "comfortable",
      sidebarCollapsed: false,
      mobileNavOpen: false,
      liveAnnouncement: "",
    });
  });

  afterEach(() => {
    resetCSRFToken();
    browsePageCache.clearAll();
    vi.restoreAllMocks();
  });

  it("renders lossless types, sorts, pages, lazily inspects full cells, counts exact on click, and closes tab cleanly", async () => {
    const user = userEvent.setup();
    let countCalls = 0;
    let cellCalls = 0;
    const browseBodies: Array<{ sort?: unknown; filters?: unknown; cursor?: string; direction?: string }> = [];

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
                id: "u-admin",
                username: "admin",
                display_name: "Administrator",
                role: "admin",
                is_active: true,
                created_at: "2026-12-16T00:00:00Z",
              },
              csrf_token: "csrf-browse-token-123456",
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
                  id: "conn-1",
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
      if (url.endsWith("/api/v1/connections/conn-1/schemas")) {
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
      if (url.includes("/api/v1/connections/conn-1/table-metadata")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              metadata: {
                schema: "dbmanager_sandbox",
                table: {
                  name: "edge_data_types",
                  type: "BASE TABLE",
                  engine: "InnoDB",
                  estimated_rows: 4,
                  row_count_exact: false,
                  data_bytes: 16384,
                  index_bytes: 0,
                  collation: "utf8mb4_unicode_ci",
                  comment: "",
                },
                columns: [],
                indexes: [],
                foreign_keys: [],
              },
              cached: false,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-1/browse")) {
        const body = JSON.parse(String(init?.body ?? "{}")) as {
          sort?: unknown;
          filters?: unknown;
          cursor?: string;
          direction?: string;
        };
        browseBodies.push(body);
        if (body.cursor === "cursor-page-2") {
          return Promise.resolve(
            new Response(
              JSON.stringify(
                makePageResponse({
                  pagination: {
                    strategy: "keyset",
                    prev_cursor: "cursor-page-1",
                    has_next: false,
                    has_prev: true,
                    page_size: 100,
                    offset: 1,
                    max_offset: 10000,
                    keyset_supported: true,
                    sort_indexed: true,
                    key_columns: ["id"],
                  },
                }),
              ),
              { status: 200, headers: { "Content-Type": "application/json" } },
            ),
          );
        }
        return Promise.resolve(
          new Response(JSON.stringify(makePageResponse()), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-1/browse/cell")) {
        cellCalls += 1;
        return Promise.resolve(
          new Response(
            JSON.stringify({
              column: "large_text",
              cell: {
                is_null: false,
                is_binary: false,
                truncated: false,
                text: "FULL-6000-BYTE-PAYLOAD-CONTENT",
                byte_length: 6000,
              },
              max_bytes: 1048576,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-1/browse/count")) {
        countCalls += 1;
        return Promise.resolve(
          new Response(
            JSON.stringify({
              schema: "dbmanager_sandbox",
              table: "edge_data_types",
              mode: "exact",
              count: 4,
              exact: true,
              duration_ms: 2,
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      return Promise.resolve(new Response("Not Found", { status: 404 }));
    });

    renderBrowse();

    // Lossless cell states rendered, zero automatic exact counts.
    expect(await screen.findByText("18446744073709551615", {}, { timeout: 3_000 })).toBeInTheDocument();
    expect(screen.getByText("NULL")).toBeInTheDocument();
    expect(screen.getByText("(empty)")).toBeInTheDocument();
    expect(screen.getByText(/Binary · 7 B/i)).toBeInTheDocument();
    expect(screen.getByText("Truncated")).toBeInTheDocument();
    expect(screen.getByText(/Estimated ~4 rows/i)).toBeInTheDocument();
    expect(countCalls).toBe(0);
    expect(cellCalls).toBe(0);

    // Click truncated cell -> lazy fetch full value into modal.
    await user.click(screen.getByRole("button", { name: /large_text row 1/i }));
    expect(await screen.findByRole("dialog", { name: /Cell detail — large_text/i })).toBeInTheDocument();
    expect(await screen.findByText("FULL-6000-BYTE-PAYLOAD-CONTENT")).toBeInTheDocument();
    expect(cellCalls).toBe(1);
    await user.click(screen.getByRole("button", { name: "Close" }));

    // Server-side sort click -> triggers sorted browse request.
    await user.click(screen.getByRole("button", { name: "Sort by id" }));
    await waitFor(() => {
      expect(browseBodies.some((b) => Array.isArray(b.sort) && b.sort.length === 1)).toBe(true);
    });

    // Opt-in exact row count.
    await user.click(screen.getByRole("button", { name: "Count exact rows" }));
    expect(await screen.findByText(/Exact: 4 rows/i)).toBeInTheDocument();
    expect(countCalls).toBe(1);

    // Pagination Next cursor.
    await user.click(screen.getByRole("button", { name: "Next" }));
    await waitFor(() => {
      expect(browseBodies.some((b) => b.cursor === "cursor-page-2")).toBe(true);
    });

    // Tab close evicts table tab cache cleanly.
    await user.click(screen.getByRole("button", { name: "Close dbmanager_sandbox.edge_data_types tab" }));
    await waitFor(() => {
      expect(browsePageCache.stats().totalEntries).toBe(0);
    });
  });
});
