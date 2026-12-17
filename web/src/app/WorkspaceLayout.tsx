import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  CheckCircle2,
  Database,
  Loader2,
  LogOut,
  Menu,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Sun,
  User,
  X,
} from "lucide-react";
import { Link, Outlet, useLocation, useNavigate } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Drawer } from "@/components/ui/drawer";
import { WorkspaceRoute } from "@/app/WorkspaceRoute";
import { SidebarContent } from "@/features/explorer/SidebarContent";
import { logoutUser, type AuthStatusResponse } from "@/lib/api/client";
import {
  AUTH_ME_QUERY_KEY,
  AUTH_STATUS_QUERY_KEY,
  useAuthMeQuery,
  useReadinessQuery,
} from "@/lib/api/queries";
import { cn } from "@/lib/utils";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function WorkspaceLayout() {
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const resolvedTheme = useWorkspaceStore((s) => s.resolvedTheme);
  const density = useWorkspaceStore((s) => s.density);
  const sidebarCollapsed = useWorkspaceStore((s) => s.sidebarCollapsed);
  const mobileNavOpen = useWorkspaceStore((s) => s.mobileNavOpen);
  const tabs = useWorkspaceStore((s) => s.tabs);
  const liveAnnouncement = useWorkspaceStore((s) => s.liveAnnouncement);
  const toggleTheme = useWorkspaceStore((s) => s.toggleTheme);
  const toggleSidebarCollapsed = useWorkspaceStore((s) => s.toggleSidebarCollapsed);
  const setMobileNavOpen = useWorkspaceStore((s) => s.setMobileNavOpen);
  const closeTab = useWorkspaceStore((s) => s.closeTab);

  const mobileMenuBtnRef = React.useRef<HTMLButtonElement | null>(null);
  const mainRef = React.useRef<HTMLElement | null>(null);
  const tabRefs = React.useRef<Array<HTMLButtonElement | null>>([]);
  const isFirstRenderRef = React.useRef(true);
  const [signingOut, setSigningOut] = React.useState(false);

  const meQuery = useAuthMeQuery(true);
  const readinessQuery = useReadinessQuery();

  React.useEffect(() => {
    if (isFirstRenderRef.current) {
      isFirstRenderRef.current = false;
      return;
    }
    setMobileNavOpen(false);
    mainRef.current?.focus();
  }, [location.pathname, setMobileNavOpen]);

  const activeTabIndex = React.useMemo(() => {
    const exact = tabs.findIndex((t) => t.path === location.pathname);
    if (exact >= 0) {
      return exact;
    }
    const idx = tabs.findIndex((t) =>
      t.path === "/" ? location.pathname === "/" : location.pathname.startsWith(t.path),
    );
    return idx >= 0 ? idx : 0;
  }, [tabs, location.pathname]);

  const handleCloseTab = (tabId: string) => {
    const isActive = tabs[activeTabIndex]?.id === tabId;
    const nextPath = closeTab(tabId);
    if (isActive && nextPath) {
      navigate(nextPath);
    }
  };

  const handleTabKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (tabs.length === 0) {
      return;
    }
    let nextIdx = -1;
    if (event.key === "ArrowRight") {
      nextIdx = (index + 1) % tabs.length;
    } else if (event.key === "ArrowLeft") {
      nextIdx = (index - 1 + tabs.length) % tabs.length;
    } else if (event.key === "Home") {
      nextIdx = 0;
    } else if (event.key === "End") {
      nextIdx = tabs.length - 1;
    }
    if (nextIdx >= 0) {
      event.preventDefault();
      const targetTab = tabs[nextIdx];
      if (targetTab) {
        tabRefs.current[nextIdx]?.focus();
        navigate(targetTab.path);
      }
    }
  };

  const handleSignOut = async () => {
    setSigningOut(true);
    try {
      await logoutUser();
    } finally {
      await queryClient.cancelQueries();
      queryClient.setQueryData<AuthStatusResponse>(AUTH_STATUS_QUERY_KEY, (status) => ({ ...status, bootstrapped: true }));
      queryClient.setQueryData(AUTH_ME_QUERY_KEY, null);
      navigate("/", { replace: true });
    }
  };

  const currentUser = meQuery.data?.user;

  return (
    <div
      data-density={density}
      className="flex min-h-dvh w-full flex-col bg-canvas text-ink"
    >
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:start-2 focus:z-50 focus:rounded-md focus:bg-accent focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-accent-ink"
      >
        Skip to main content
      </a>

      <div
        inert={mobileNavOpen || undefined}
        className="flex min-h-dvh w-full flex-col"
      >
        <header className="sticky top-0 z-30 flex h-12 w-full shrink-0 items-center justify-between gap-2 border-b border-line bg-surface ps-2 pe-2 sm:ps-3 sm:pe-3">
          <div className="flex min-w-0 items-center gap-1.5 sm:gap-2">
            <Button
              ref={mobileMenuBtnRef}
              variant="ghost"
              size="icon"
              className="lg:hidden"
              aria-label="Open navigation menu"
              aria-expanded={mobileNavOpen}
              onClick={() => setMobileNavOpen(true)}
            >
              <Menu className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
            </Button>

            <Button
              variant="ghost"
              size="icon"
              className="hidden lg:inline-flex"
              aria-label={sidebarCollapsed ? "Expand explorer sidebar" : "Collapse explorer sidebar"}
              aria-expanded={!sidebarCollapsed}
              onClick={toggleSidebarCollapsed}
            >
              {sidebarCollapsed ? (
                <PanelLeftOpen className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              ) : (
                <PanelLeftClose className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              )}
            </Button>

            <Link
              to="/"
              className="flex min-w-0 items-center gap-2 rounded-md px-1.5 py-1 text-ink hover:bg-hover transition-[background-color] duration-150 ease-out"
            >
              <Database className="size-4 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
              <span className="truncate text-sm font-semibold tracking-[-0.01em]">
                DB Manager
              </span>
            </Link>
          </div>

          <div className="flex shrink-0 items-center gap-1 sm:gap-2">
            {currentUser ? (
              <Badge tone="neutral" className="hidden md:inline-flex">
                <User className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>
                  <bdi>{currentUser.username}</bdi> ({currentUser.role})
                </span>
              </Badge>
            ) : null}

            {readinessQuery.isPending ? (
              <Badge tone="neutral">
                <Loader2 className="size-3 shrink-0 animate-spin" strokeWidth={1.5} aria-hidden="true" />
                <span>Checking</span>
              </Badge>
            ) : readinessQuery.isError ? (
              <Badge tone="danger">
                <AlertTriangle className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>Offline</span>
              </Badge>
            ) : (
              <Badge tone="success">
                <CheckCircle2 className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>Ready</span>
              </Badge>
            )}

            <Button
              variant="ghost"
              size="icon"
              aria-label={
                resolvedTheme === "dark" ? "Switch to light theme" : "Switch to dark theme"
              }
              onClick={toggleTheme}
            >
              {resolvedTheme === "dark" ? (
                <Sun className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              ) : (
                <Moon className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              )}
            </Button>

            <Button
              variant="ghost"
              size="sm"
              className="px-2 sm:px-2.5"
              aria-label="Sign out"
              disabled={signingOut}
              onClick={() => void handleSignOut()}
            >
              <LogOut className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              <span className="hidden sm:inline">Sign out</span>
            </Button>
          </div>
        </header>

        <div className="flex min-h-0 w-full flex-1">
          {!sidebarCollapsed ? (
            <aside
              aria-label="Workspace explorer"
              className="hidden lg:flex w-64 shrink-0 flex-col border-e border-line bg-sidebar p-3 overflow-y-auto overscroll-contain-panel"
            >
              <SidebarContent idPrefix="desktop" />
            </aside>
          ) : null}

          <div className="flex min-w-0 flex-1 flex-col">
            <div className="border-b border-line bg-surface">
              <div
                role="tablist"
                aria-label="Workspace views"
                className="flex items-center gap-1 overflow-x-auto px-3 sm:px-4"
              >
                {tabs.map((tab, idx) => {
                  const selected = idx === activeTabIndex;
                  return (
                    <div
                      key={tab.id}
                      className={cn(
                        "relative flex h-10 shrink-0 items-center border-b-2 transition-[border-color] duration-150 ease-out",
                        selected ? "border-accent" : "border-transparent",
                      )}
                    >
                      <button
                        ref={(el) => {
                          tabRefs.current[idx] = el;
                        }}
                        type="button"
                        role="tab"
                        aria-selected={selected}
                        tabIndex={selected ? 0 : -1}
                        onClick={() => navigate(tab.path)}
                        onKeyDown={(e) => handleTabKeyDown(e, idx)}
                        className={cn(
                          "flex h-full items-center whitespace-nowrap px-3 text-[0.8125rem] font-medium transition-[color] duration-150 ease-out cursor-pointer",
                          tab.closable ? "pe-1.5 max-w-44 truncate" : "",
                          selected
                            ? "text-ink"
                            : "text-ink-secondary hover:text-ink",
                        )}
                      >
                        <span className="truncate">{tab.label}</span>
                      </button>
                      {tab.closable ? (
                        <button
                          type="button"
                          aria-label={`Close ${tab.label} tab`}
                          onClick={() => handleCloseTab(tab.id)}
                          className="me-1 inline-flex size-6 items-center justify-center rounded text-ink-muted hover:bg-hover hover:text-ink cursor-pointer"
                        >
                          <X className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                        </button>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            </div>

            <main
              id="main-content"
              ref={mainRef}
              tabIndex={-1}
              className={cn(
                "flex-1 min-w-0 outline-none",
                density === "compact" ? "p-3 sm:p-4" : "p-4 sm:p-6",
              )}
            >
              <div className="mx-auto w-full min-w-0 max-w-6xl">
                <WorkspaceRoute key={location.pathname}>
                  <Outlet />
                </WorkspaceRoute>
              </div>
            </main>
          </div>
        </div>
      </div>

      <Drawer
        open={mobileNavOpen}
        onClose={() => setMobileNavOpen(false)}
        title="Workspace explorer"
        returnFocusTo={mobileMenuBtnRef}
      >
        <SidebarContent
          idPrefix="mobile"
          onNavigate={() => setMobileNavOpen(false)}
        />
      </Drawer>

      <div role="status" aria-live="polite" className="sr-only">
        {liveAnnouncement}
      </div>
    </div>
  );
}
