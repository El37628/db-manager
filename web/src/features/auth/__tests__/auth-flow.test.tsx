import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { resetCSRFToken, type DatabaseLoginServer } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

function renderApp(initialEntries: string[] = ["/"]) {
  const queryClient = createAppQueryClient({ retry: false });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={initialEntries}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Phase 2 auth lifecycle UI", () => {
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

  it("renders setup flow when unbootstrapped, validates with focus management, and submits with CSRF", async () => {
    const user = userEvent.setup();
    let bootstrapped = false;
    let setupCSRFHeader: string | null = null;

    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = typeof input === "string" ? input : input.toString();
      const method = (init?.method ?? "GET").toUpperCase();

      if (url.endsWith("/api/v1/auth/status")) {
        return Promise.resolve(
          new Response(JSON.stringify({ bootstrapped }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/auth/csrf")) {
        return Promise.resolve(
          new Response(JSON.stringify({ csrf_token: "csrf-setup-token-123456" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/setup") && method === "POST") {
        const headers = new Headers(init?.headers);
        setupCSRFHeader = headers.get("X-CSRF-Token");
        bootstrapped = true;
        return Promise.resolve(
          new Response(
            JSON.stringify({
              user: {
                id: "u-admin",
                username: "opsadmin",
                display_name: "Ops Admin",
                role: "admin",
                is_active: true,
                created_at: "2026-12-16T00:00:00Z",
              },
              csrf_token: "csrf-session-token-123456",
            }),
            { status: 201, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/auth/me")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              user: {
                id: "u-admin",
                username: "opsadmin",
                display_name: "Ops Admin",
                role: "admin",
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
          new Response(JSON.stringify({ connections: [] }), {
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

    renderApp(["/"]);

    expect(
      await screen.findByRole("heading", { level: 1, name: "Initial administrator setup" }),
    ).toBeInTheDocument();

    // Empty submission shows field errors and focuses first invalid input.
    await user.click(screen.getByRole("button", { name: "Create administrator account" }));
    const secretInput = screen.getByLabelText("Bootstrap secret");
    expect(secretInput).toHaveAttribute("aria-invalid", "true");
    expect(secretInput).toHaveFocus();
    expect(screen.getByText(/Choose a password with at least 12 characters/i)).toBeInTheDocument();

    await user.type(secretInput, "bootstrap-secret-val");
    await user.type(screen.getByLabelText("Username"), "opsadmin");
    await user.type(screen.getByLabelText("Display name"), "Ops Admin");
    await user.type(screen.getByLabelText("Password"), "correct-horse-battery-staple");
    await user.click(screen.getByRole("button", { name: "Create administrator account" }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Database workspace" }),
    ).toBeInTheDocument();
    expect(setupCSRFHeader).toBe("csrf-setup-token-123456");
  });

  it("handles login error feedback, sign in with CSRF, and sign out back to login", async () => {
    const user = userEvent.setup();
    let loggedIn = false;
    let logoutCSRFHeader: string | null = null;
    let loginPayload: unknown;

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
      if (url.endsWith("/api/v1/auth/csrf")) {
        return Promise.resolve(
          new Response(JSON.stringify({ csrf_token: "csrf-login-token-abcdef" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/auth/me")) {
        if (!loggedIn) {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                error: { code: "unauthorized", message: "authentication required", request_id: "req-me-401" },
              }),
              { status: 401, headers: { "Content-Type": "application/json" } },
            ),
          );
        }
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
              csrf_token: "csrf-session-token-xyz123",
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/auth/login") && method === "POST") {
        const parsed = JSON.parse(String(init?.body ?? "{}")) as { password?: string };
        loginPayload = parsed;
        if (parsed.password !== "valid-password-123") {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                error: {
                  code: "unauthorized",
                  message: "invalid username or password",
                  request_id: "req-auth-401",
                },
              }),
              { status: 401, headers: { "Content-Type": "application/json" } },
            ),
          );
        }
        loggedIn = true;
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
              csrf_token: "csrf-session-token-xyz123",
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          ),
        );
      }
      if (url.endsWith("/api/v1/auth/logout") && method === "POST") {
        const headers = new Headers(init?.headers);
        logoutCSRFHeader = headers.get("X-CSRF-Token");
        loggedIn = false;
        return Promise.resolve(
          new Response(JSON.stringify({ status: "signed_out" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.endsWith("/api/v1/connections")) {
        return Promise.resolve(
          new Response(JSON.stringify({ connections: [] }), {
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

    renderApp(["/"]);

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in to DB Manager" }),
    ).toBeInTheDocument();

    await user.type(screen.getByLabelText("Username"), "admin");
    await user.type(screen.getByLabelText("Password"), "wrong-password-123");
    await user.click(screen.getByRole("button", { name: "Sign in" }));

    await waitFor(() => {
      expect(screen.getByText("invalid username or password")).toBeInTheDocument();
    });
    expect(screen.getByText(/req-auth-401/)).toBeInTheDocument();

    await user.clear(screen.getByLabelText("Password"));
    await user.type(screen.getByLabelText("Password"), "valid-password-123");
    await user.click(screen.getByRole("button", { name: "Sign in" }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Database workspace" }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Sign out" }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in to DB Manager" }),
    ).toBeInTheDocument();
    expect(logoutCSRFHeader).toBe("csrf-session-token-xyz123");
    expect(loginPayload).toEqual({ username: "admin", password: "valid-password-123" });
    expect(screen.queryByLabelText("Database server")).not.toBeInTheDocument();
  });
});

describe("Database sign-in", () => {
  afterEach(() => {
    resetCSRFToken();
    vi.restoreAllMocks();
  });

  function mockDatabaseSignIn(servers: DatabaseLoginServer[]) {
    const loginRequests: Array<{ body: unknown; csrf: string | null }> = [];
    const user = {
      id: "db-operator",
      username: "DbOperator",
      display_name: "DbOperator",
      role: "operator",
      is_active: true,
      created_at: "2026-12-16T00:00:00Z",
    };
    let signedIn = false;
    const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }));
    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      switch (String(input)) {
        case "/api/v1/auth/status":
          return json({ bootstrapped: true, database_servers: servers });
        case "/api/v1/auth/me":
          return signedIn ? json({ user }) : json({ error: { message: "Sign in required" } }, 401);
        case "/api/v1/auth/csrf":
          return json({ csrf_token: "direct-csrf" });
        case "/api/v1/auth/login":
          loginRequests.push({
            body: JSON.parse(String(init?.body)),
            csrf: new Headers(init?.headers).get("X-CSRF-Token"),
          });
          signedIn = true;
          return json({ user, csrf_token: "session-csrf" });
        case "/api/v1/auth/logout":
          signedIn = false;
          return json({ status: "signed_out" });
        case "/api/v1/connections":
          return json({ connections: [] });
        case "/api/v1/health":
          return json({ status: "ok", phase: 8, version: "1.0.0" });
        case "/api/v1/ready":
          return json({ status: "ready", storage: "ok" });
        default:
          return json({}, 404);
      }
    });
    return loginRequests;
  }

  it("requires a server choice, retains the username case, and keeps DB sign-in after signout", async () => {
    const user = userEvent.setup();
    const requests = mockDatabaseSignIn([
      { id: "server-one", name: "Operations" },
      { id: "server-two", name: "Reporting" },
    ]);
    renderApp();

    const server = await screen.findByLabelText("Database server");
    const username = screen.getByLabelText("Database username");
    const password = screen.getByLabelText("Database password");
    const submit = screen.getByRole("button", { name: "Sign in" });
    await user.type(username, "DbOperator");
    await user.type(password, "fixture-password");
    await user.click(submit);
    expect(server).toHaveFocus();
    expect(server).toHaveAccessibleDescription("Choose a database server.");
    expect(requests).toHaveLength(0);

    await user.selectOptions(server, "server-two");
    await user.click(submit);
    await screen.findByRole("heading", { name: "Database workspace" });
    expect(requests).toEqual([{
      body: { server_id: "server-two", username: "DbOperator", password: "fixture-password" },
      csrf: "direct-csrf",
    }]);

    await user.click(screen.getByRole("button", { name: "Sign out" }));
    expect(await screen.findByLabelText("Database server")).toHaveValue("");
  });

  it("selects a lone server and validates the database username length", async () => {
    const user = userEvent.setup();
    const requests = mockDatabaseSignIn([{ id: "only-server", name: "Operations" }]);
    renderApp();

    expect(await screen.findByLabelText("Database server")).toHaveValue("only-server");
    const username = screen.getByLabelText("Database username");
    await user.type(username, "Ä".repeat(81));
    await user.type(screen.getByLabelText("Database password"), "fixture-password");
    const submit = screen.getByRole("button", { name: "Sign in" });
    await user.click(submit);
    expect(username).toHaveFocus();
    expect(username).toHaveAccessibleDescription("Enter a database username of 80 characters or fewer.");
    expect(requests).toHaveLength(0);

    await user.clear(username);
    await user.type(username, "Ä".repeat(80));
    await user.click(submit);
    await screen.findByRole("heading", { name: "Database workspace" });
    expect(requests).toEqual([{
      body: { server_id: "only-server", username: "Ä".repeat(80), password: "fixture-password" },
      csrf: "direct-csrf",
    }]);
  });
});
