import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { resetCSRFToken } from "@/lib/api/client";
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
  });
});
