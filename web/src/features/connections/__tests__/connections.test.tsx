import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { resetCSRFToken, type ConnectionProfileView } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

function renderConnections(initialEntries: string[] = ["/connections"]) {
  const queryClient = createAppQueryClient({ retry: false });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={initialEntries}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Phase 2 connections management UI", () => {
  beforeEach(() => {
    resetCSRFToken();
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

  it("allows admins to create, test, and delete profiles with CSRF headers", async () => {
    const user = userEvent.setup();
    let stored: ConnectionProfileView[] = [];
    const csrfHeaders: Array<string | null> = [];

    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = typeof input === "string" ? input : input.toString();
      const method = (init?.method ?? "GET").toUpperCase();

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
              csrf_token: "csrf-admin-token-999999",
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections") && method === "GET") {
        return Promise.resolve(
          new Response(JSON.stringify({ connections: stored }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections") && method === "POST") {
        csrfHeaders.push(new Headers(init?.headers).get("X-CSRF-Token"));
        const body = JSON.parse(String(init?.body ?? "{}")) as {
          name: string;
          dialect: "mysql" | "mariadb";
          host: string;
          port: number;
          default_database: string;
          tls_mode: "verify_full" | "verify_ca" | "preferred";
          username: string;
          password?: string;
          read_only: boolean;
          is_production: boolean;
        };
        const created: ConnectionProfileView = {
          id: "conn-1",
          name: body.name,
          dialect: body.dialect,
          host: body.host,
          port: body.port,
          default_database: body.default_database,
          tls_mode: body.tls_mode,
          ssl_ca_path: "",
          username: body.username,
          has_saved_password: Boolean(body.password),
          read_only: body.read_only,
          is_production: body.is_production,
          created_at: "2026-12-16T00:00:00Z",
          updated_at: "2026-12-16T00:00:00Z",
        };
        stored = [created];
        return Promise.resolve(
          new Response(JSON.stringify({ connection: created }), {
            status: 201,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-1/check") && method === "POST") {
        csrfHeaders.push(new Headers(init?.headers).get("X-CSRF-Token"));
        return Promise.resolve(
          new Response(
            JSON.stringify({
              diagnostic: {
                status: "ok",
                dialect: "mysql",
                version: "8.4.8",
                latency_ms: 4,
                capabilities: {
                  Dialect: "mysql",
                  Version: "8.4.8",
                  SupportsMaxExecutionTime: true,
                  SupportsKillQuery: true,
                  SupportsEstimatedRowCount: true,
                  SupportsTransactionalDDL: false,
                },
              },
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-1") && method === "DELETE") {
        csrfHeaders.push(new Headers(init?.headers).get("X-CSRF-Token"));
        stored = [];
        return Promise.resolve(
          new Response(JSON.stringify({ status: "deleted" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-1/schemas")) {
        return Promise.resolve(
          new Response(JSON.stringify({ schemas: [], cached: false }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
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
      return Promise.resolve(new Response("Not Found", { status: 404 }));
    });

    renderConnections(["/connections"]);

    const addBtn = await screen.findByRole("button", { name: "Add connection" });
    await user.click(addBtn);

    expect(
      await screen.findByRole("dialog", { name: "Add database connection" }),
    ).toBeInTheDocument();

    await user.type(screen.getByLabelText("Profile name"), "local-mysql");
    await user.type(screen.getByLabelText("Host"), "127.0.0.1");
    await user.clear(screen.getByLabelText("Port"));
    await user.type(screen.getByLabelText("Port"), "13306");
    await user.type(screen.getByLabelText("Default database"), "dbmanager_sandbox");
    await user.selectOptions(screen.getByLabelText("TLS verification"), "preferred");
    await user.type(screen.getByLabelText("Database username"), "dbm_viewer");
    await user.type(screen.getByLabelText("Database password (optional)"), "dev-only-viewer-pass");
    await user.click(screen.getByRole("button", { name: "Create connection" }));

    expect(await screen.findByRole("heading", { name: "local-mysql" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Test connection" }));
    await waitFor(() => {
      expect(screen.getByText("Connected cleanly")).toBeInTheDocument();
    });
    expect(screen.getByText("8.4.8")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Delete local-mysql" }));
    expect(
      await screen.findByRole("dialog", { name: "Delete “local-mysql”?" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Delete connection" }));

    await waitFor(() => {
      expect(screen.queryByRole("heading", { name: "local-mysql" })).not.toBeInTheDocument();
    });
    expect(csrfHeaders).toEqual([
      "csrf-admin-token-999999",
      "csrf-admin-token-999999",
      "csrf-admin-token-999999",
    ]);
  });

  it("hides administrative actions from viewer users", async () => {
    const profile: ConnectionProfileView = {
      id: "conn-ro",
      name: "shared-ro-mariadb",
      dialect: "mariadb",
      host: "127.0.0.1",
      port: 13307,
      default_database: "dbmanager_sandbox",
      tls_mode: "preferred",
      ssl_ca_path: "",
      username: "dbm_viewer",
      has_saved_password: true,
      read_only: true,
      is_production: false,
      created_at: "2026-12-16T00:00:00Z",
      updated_at: "2026-12-16T00:00:00Z",
    };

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
                id: "u-viewer",
                username: "viewer1",
                display_name: "Viewer",
                role: "viewer",
                is_active: true,
                created_at: "2026-12-16T00:00:00Z",
              },
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/connections")) {
        return Promise.resolve(
          new Response(JSON.stringify({ connections: [profile] }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections/conn-ro/schemas")) {
        return Promise.resolve(
          new Response(JSON.stringify({ schemas: [], cached: false }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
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
      return Promise.resolve(new Response("Not Found", { status: 404 }));
    });

    renderConnections(["/connections"]);

    expect(
      await screen.findByRole("heading", { name: "shared-ro-mariadb" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Test connection" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add connection" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Edit /i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Delete /i })).not.toBeInTheDocument();
  });
});
