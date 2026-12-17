import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "@/app/App";
import { resetCSRFToken } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

const ADMIN_USER = {
  id: "u-admin",
  username: "admin",
  display_name: "Administrator",
  role: "admin",
  is_active: true,
  created_at: "2026-12-16T00:00:00Z",
};

function mockAuthenticatedShell(readyShouldFail = false, phase = 2) {
  return vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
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
        new Response(JSON.stringify({ user: ADMIN_USER }), {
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
    if (url.endsWith("/api/v1/health")) {
      return Promise.resolve(
        new Response(JSON.stringify({ status: "ok", phase, version: "test-version" }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      );
    }
    if (url.endsWith("/api/v1/ready")) {
      if (readyShouldFail) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              error: {
                code: "service_unavailable",
                message: "internal storage is unavailable",
                request_id: "req-err-503",
              },
            }),
            {
              status: 503,
              headers: { "Content-Type": "application/json" },
            },
          ),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify({ status: "ready", storage: "ok" }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      );
    }
    return Promise.resolve(new Response("Not Found", { status: 404 }));
  });
}

function renderShell(initialEntries: string[] = ["/"]) {
  const queryClient = createAppQueryClient({ retry: false });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={initialEntries}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Workspace shell", () => {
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

    mockAuthenticatedShell(false);
  });

  afterEach(() => {
    resetCSRFToken();
    vi.restoreAllMocks();
  });

  it("renders skip link, readiness status, and workspace overview", async () => {
    renderShell(["/"]);

    const skipLink = await screen.findByRole("link", { name: "Skip to main content" });
    expect(skipLink).toHaveAttribute("href", "#main-content");

    expect(screen.getByRole("heading", { level: 1, name: "Database workspace" })).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText("Ready")).toBeInTheDocument();
    });
  });

  it.each([[7, "Scheduled"], [8, "Active"]] as const)(
    "reports the Phase 8 rollout for server phase %i as %s",
    async (phase, label) => {
      mockAuthenticatedShell(false, phase);
      renderShell(["/"]);

      const releasePhase = (await screen.findByText("Release hardening")).closest("li");
      if (!releasePhase) throw new Error("Release hardening is missing from the rollout list");
      await screen.findByText("Healthy");
      expect(within(releasePhase).getByText(label)).toBeInTheDocument();
    },
  );

  it("toggles light and dark themes cleanly", async () => {
    const user = userEvent.setup();
    renderShell(["/"]);

    const toggleBtn = await screen.findByRole("button", { name: "Switch to dark theme" });
    await user.click(toggleBtn);

    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(screen.getByRole("button", { name: "Switch to light theme" })).toBeInTheDocument();
  });

  it("supports keyboard arrow navigation between workspace tabs", async () => {
    const user = userEvent.setup();
    renderShell(["/"]);

    const overviewTab = await screen.findByRole("tab", { name: "Workspace" });
    overviewTab.focus();
    await user.keyboard("{ArrowRight}");

    expect(await screen.findByRole("heading", { level: 1, name: "Connections" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Connections" })).toHaveAttribute("aria-selected", "true");
    expect(document.title).toBe("Connections — DB Manager");
  });

  it("filters sidebar views and offers filter reset when empty", async () => {
    const user = userEvent.setup();
    renderShell(["/"]);

    const filterInput = await screen.findByLabelText("Filter views");
    await user.type(filterInput, "nomatch");

    expect(screen.getByText(/No views match/i)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filter" }));
    expect(screen.getByRole("link", { name: "Settings" })).toBeInTheDocument();
  });

  it("allows changing appearance and density on Settings", async () => {
    const user = userEvent.setup();
    renderShell(["/settings"]);

    expect(await screen.findByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: /Dark/i }));
    expect(document.documentElement.classList.contains("dark")).toBe(true);

    await user.click(screen.getByRole("radio", { name: /Compact/i }));
    expect(useWorkspaceStore.getState().density).toBe("compact");
  });

  it("shows actionable error panel with request ID when readiness fails", async () => {
    mockAuthenticatedShell(true);

    renderShell(["/"]);

    await waitFor(() => {
      expect(screen.getByText("Unable to verify backend readiness")).toBeInTheDocument();
    });
    expect(screen.getByText(/req-err-503/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry check" })).toBeInTheDocument();
  });
});
