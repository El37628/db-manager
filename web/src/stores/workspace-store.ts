import { create } from "zustand";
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

interface WorkspaceState {
  themePreference: ThemePreference;
  resolvedTheme: ResolvedTheme;
  density: DensityMode;
  sidebarCollapsed: boolean;
  mobileNavOpen: boolean;
  tabs: WorkspaceTab[];
  liveAnnouncement: string;
  setThemePreference: (pref: ThemePreference) => void;
  toggleTheme: () => void;
  setDensity: (density: DensityMode) => void;
  toggleSidebarCollapsed: () => void;
  setMobileNavOpen: (open: boolean) => void;
  announce: (message: string) => void;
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

  announce: (message) => {
    set({ liveAnnouncement: message });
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
