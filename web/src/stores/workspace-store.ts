import { create } from "zustand";
import { browsePageCache } from "@/features/browse/page-cache";
import {
  applyThemePreference,
  readStoredThemePreference,
  resolveTheme,
  type ResolvedTheme,
  type ThemePreference,
} from "@/lib/theme";

export type DensityMode = "comfortable" | "compact";

export interface WorkspaceTab {
  id: string;
  label: string;
  path: string;
  closable: boolean;
}

const DEFAULT_TABS: WorkspaceTab[] = [
  { id: "overview", label: "Workspace", path: "/", closable: false },
  { id: "connections", label: "Connections", path: "/connections", closable: false },
  { id: "sql", label: "SQL", path: "/sql", closable: false },
  { id: "jobs", label: "Jobs", path: "/jobs", closable: false },
  { id: "settings", label: "Settings", path: "/settings", closable: false },
];

export function buildTableTabId(connectionId: string, schema: string, table: string): string {
  return `table:${connectionId}:${schema}:${table}`;
}

const MAX_DYNAMIC_TABS = 8;

interface WorkspaceState {
  themePreference: ThemePreference;
  resolvedTheme: ResolvedTheme;
  density: DensityMode;
  sidebarCollapsed: boolean;
  mobileNavOpen: boolean;
  activeConnectionId: string | null;
  expandedSchemas: Record<string, string[]>;
  tabs: WorkspaceTab[];
  liveAnnouncement: string;
  setThemePreference: (pref: ThemePreference) => void;
  toggleTheme: () => void;
  setDensity: (density: DensityMode) => void;
  toggleSidebarCollapsed: () => void;
  setMobileNavOpen: (open: boolean) => void;
  setActiveConnectionId: (connectionId: string | null) => void;
  toggleSchemaExpanded: (connectionId: string, schemaName: string) => void;
  openTableTab: (params: { connectionId: string; schema: string; table: string }) => string;
  closeTab: (tabId: string) => string | null;
  announce: (message: string) => void;
  resetSessionUI: () => void;
  resetLayout: () => void;
}

const initialPref = readStoredThemePreference();
const initialResolved = resolveTheme(initialPref);

export const useWorkspaceStore = create<WorkspaceState>((set, get) => ({
  themePreference: initialPref,
  resolvedTheme: initialResolved,
  density: "comfortable",
  sidebarCollapsed: false,
  mobileNavOpen: false,
  activeConnectionId: null,
  expandedSchemas: {},
  tabs: DEFAULT_TABS,
  liveAnnouncement: "",

  setThemePreference: (pref) => {
    const resolved = applyThemePreference(pref);
    set({
      themePreference: pref,
      resolvedTheme: resolved,
      liveAnnouncement: `Theme changed to ${resolved} mode`,
    });
  },

  toggleTheme: () => {
    const next: ThemePreference = get().resolvedTheme === "dark" ? "light" : "dark";
    const resolved = applyThemePreference(next);
    set({
      themePreference: next,
      resolvedTheme: resolved,
      liveAnnouncement: `Theme changed to ${resolved} mode`,
    });
  },

  setDensity: (density) => {
    set({
      density,
      liveAnnouncement: `Layout density set to ${density}`,
    });
  },

  toggleSidebarCollapsed: () => {
    const next = !get().sidebarCollapsed;
    set({
      sidebarCollapsed: next,
      liveAnnouncement: next ? "Explorer sidebar collapsed" : "Explorer sidebar expanded",
    });
  },

  setMobileNavOpen: (open) => {
    set({ mobileNavOpen: open });
  },

  setActiveConnectionId: (connectionId) => {
    set({ activeConnectionId: connectionId });
  },

  toggleSchemaExpanded: (connectionId, schemaName) => {
    const current = get().expandedSchemas[connectionId] ?? [];
    const exists = current.includes(schemaName);
    const updated = exists
      ? current.filter((s) => s !== schemaName)
      : [...current, schemaName];
    set({
      expandedSchemas: {
        ...get().expandedSchemas,
        [connectionId]: updated,
      },
    });
  },

  announce: (message) => {
    set({ liveAnnouncement: message });
  },

  openTableTab: ({ connectionId, schema, table }) => {
    const tabId = buildTableTabId(connectionId, schema, table);
    const path = `/connections/${encodeURIComponent(connectionId)}/schemas/${encodeURIComponent(schema)}/tables/${encodeURIComponent(table)}`;
    const current = get().tabs;
    if (current.some((t) => t.id === tabId)) {
      return path;
    }
    const nextTabs = [
      ...current,
      { id: tabId, label: `${schema}.${table}`, path, closable: true },
    ];
    const closableTabs = nextTabs.filter((t) => t.closable);
    if (closableTabs.length > MAX_DYNAMIC_TABS) {
      const oldestClosable = closableTabs[0];
      if (oldestClosable) {
        browsePageCache.evictTab(oldestClosable.id);
        set({
          tabs: nextTabs.filter((t) => t.id !== oldestClosable.id),
        });
        return path;
      }
    }
    set({ tabs: nextTabs });
    return path;
  },

  closeTab: (tabId) => {
    const current = get().tabs;
    const idx = current.findIndex((t) => t.id === tabId && t.closable);
    if (idx < 0) {
      return null;
    }
    browsePageCache.evictTab(tabId);
    const nextTabs = current.filter((t) => t.id !== tabId);
    const fallback = nextTabs[Math.max(0, idx - 1)] ?? nextTabs[0] ?? null;
    set({
      tabs: nextTabs,
      liveAnnouncement: `Closed tab ${current[idx]?.label ?? ""}`.trim(),
    });
    return fallback?.path ?? "/";
  },

  resetSessionUI: () => {
    browsePageCache.clearAll();
    set({
      activeConnectionId: null,
      expandedSchemas: {},
      mobileNavOpen: false,
      tabs: DEFAULT_TABS,
    });
  },

  resetLayout: () => {
    set({
      density: "comfortable",
      sidebarCollapsed: false,
      mobileNavOpen: false,
      liveAnnouncement: "Workspace layout reset to defaults",
    });
  },
}));
