import { create } from "zustand";
import type {
  AppliedQueryLimits,
  CellPayload,
  QueryCancelState,
  QueryExecutionStatus,
  SqlColumnMeta,
  SqlExplainResponse,
  TxSessionSnapshot,
  WriteSQLExecuteResponse,
} from "@/lib/api/client";

export interface SqlHistoryItem {
  id: string;
  connectionId: string;
  schema: string;
  preview: string;
  executedAt: string;
  status: QueryExecutionStatus;
  durationMS: number;
}

export interface SqlQueryTabState {
  id: string;
  title: string;
  sql: string;
  lastExecutedSql: string;
  connectionId: string | null;
  schema: string;
  queryId: string | null;
  statementType: string;
  status: QueryExecutionStatus | "idle";
  cancelState: QueryCancelState;
  limits: AppliedQueryLimits | null;
  columns: SqlColumnMeta[];
  rows: CellPayload[][];
  rowsReturned: number;
  bytesSent: number;
  truncated: boolean;
  truncationReason: string;
  durationMS: number;
  serverOwnershipVerified: boolean;
  error: string;
  explain: SqlExplainResponse | null;
  explainError: string;
  explaining: boolean;
  writeMode: boolean;
  txSession: TxSessionSnapshot | null;
  lastWriteResult: WriteSQLExecuteResponse | null;
}

interface SqlPreferences {
  saveHistory: boolean;
  saveDrafts: boolean;
}

interface StoredDraftPayload {
  activeTabId: string;
  tabs: Array<{
    id: string;
    title: string;
    sql: string;
    connectionId: string | null;
    schema: string;
  }>;
}

const MAX_SQL_TABS = 8;
const MAX_HISTORY_ITEMS = 20;
const MAX_HISTORY_PREVIEW_CHARS = 120;
const SENSITIVE_SQL_PATTERN = /\b(password|passwd|secret|token|api_key|private_key)\b/i;

function makeInitialTab(index: number, sql = "SELECT 1 AS ping;"): SqlQueryTabState {
  return {
    id: `sql-tab-${index}-${Math.random().toString(36).slice(2, 7)}`,
    title: `Query ${index}`,
    sql,
    lastExecutedSql: "",
    connectionId: null,
    schema: "",
    queryId: null,
    statementType: "",
    status: "idle",
    cancelState: "none",
    limits: null,
    columns: [],
    rows: [],
    rowsReturned: 0,
    bytesSent: 0,
    truncated: false,
    truncationReason: "",
    durationMS: 0,
    serverOwnershipVerified: false,
    error: "",
    explain: null,
    explainError: "",
    explaining: false,
    writeMode: false,
    txSession: null,
    lastWriteResult: null,
  };
}

export function isSqlTabDirty(tab: SqlQueryTabState): boolean {
  return tab.sql.trim() !== "" && tab.sql !== tab.lastExecutedSql;
}

export function redactSqlPreview(sql: string): string {
  const compact = sql.replace(/\s+/g, " ").trim();
  if (SENSITIVE_SQL_PATTERN.test(compact)) {
    return "[redacted SQL containing sensitive identifier or literal]";
  }
  if (compact.length <= MAX_HISTORY_PREVIEW_CHARS) {
    return compact;
  }
  return `${compact.slice(0, MAX_HISTORY_PREVIEW_CHARS - 1)}…`;
}

function prefsKey(userId: string) {
  return `dbm.sql.prefs.${userId}`;
}

function historyKey(userId: string) {
  return `dbm.sql.history.${userId}`;
}

function draftsKey(userId: string) {
  return `dbm.sql.drafts.${userId}`;
}

function readLocalPrefs(userId: string): SqlPreferences {
  if (!userId || typeof window === "undefined") {
    return { saveHistory: false, saveDrafts: false };
  }
  try {
    const raw = window.localStorage.getItem(prefsKey(userId));
    if (!raw) {
      return { saveHistory: false, saveDrafts: false };
    }
    const parsed = JSON.parse(raw) as Partial<SqlPreferences>;
    return {
      saveHistory: Boolean(parsed.saveHistory),
      saveDrafts: Boolean(parsed.saveDrafts),
    };
  } catch {
    return { saveHistory: false, saveDrafts: false };
  }
}

function readLocalHistory(userId: string, enabled: boolean): SqlHistoryItem[] {
  if (!enabled || !userId || typeof window === "undefined") {
    return [];
  }
  try {
    const raw = window.localStorage.getItem(historyKey(userId));
    if (!raw) {
      return [];
    }
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? (parsed as SqlHistoryItem[]).slice(0, MAX_HISTORY_ITEMS) : [];
  } catch {
    return [];
  }
}

function readLocalDrafts(userId: string, enabled: boolean): StoredDraftPayload | null {
  if (!enabled || !userId || typeof window === "undefined") {
    return null;
  }
  try {
    const raw = window.localStorage.getItem(draftsKey(userId));
    if (!raw) {
      return null;
    }
    const parsed = JSON.parse(raw) as Partial<StoredDraftPayload>;
    if (!parsed || !Array.isArray(parsed.tabs) || parsed.tabs.length === 0) {
      return null;
    }
    return parsed as StoredDraftPayload;
  } catch {
    return null;
  }
}

function writeLocalDrafts(userId: string | null, enabled: boolean, tabs: SqlQueryTabState[], activeTabId: string) {
  if (!userId || typeof window === "undefined") {
    return;
  }
  try {
    if (!enabled) {
      window.localStorage.removeItem(draftsKey(userId));
      return;
    }
    const payload: StoredDraftPayload = {
      activeTabId,
      tabs: tabs.map((t) => ({
        id: t.id,
        title: t.title,
        sql: t.sql,
        connectionId: t.connectionId,
        schema: t.schema,
      })),
    };
    window.localStorage.setItem(draftsKey(userId), JSON.stringify(payload));
  } catch {
    // Ignore storage quota errors silently.
  }
}

interface SqlWorkspaceState {
  userId: string | null;
  tabs: SqlQueryTabState[];
  activeTabId: string;
  saveHistory: boolean;
  saveDrafts: boolean;
  history: SqlHistoryItem[];
  initUserScope: (userId: string) => void;
  setPreferences: (prefs: Partial<SqlPreferences>) => void;
  clearHistory: () => void;
  addTab: (initial?: Partial<Pick<SqlQueryTabState, "sql" | "connectionId" | "schema" | "title">>) => string;
  closeTab: (tabId: string) => void;
  setActiveTab: (tabId: string) => void;
  updateTab: (tabId: string, patch: Partial<SqlQueryTabState>) => void;
  appendTabRows: (tabId: string, batch: CellPayload[][], rowsSoFar: number, bytesSoFar: number) => void;
  recordHistoryItem: (item: SqlHistoryItem) => void;
  resetSessionUI: () => void;
}

const firstTab = makeInitialTab(1);

export const useSqlWorkspaceStore = create<SqlWorkspaceState>((set, get) => ({
  userId: null,
  tabs: [firstTab],
  activeTabId: firstTab.id,
  saveHistory: false,
  saveDrafts: false,
  history: [],

  initUserScope: (userId) => {
    if (!userId || get().userId === userId) {
      return;
    }
    const prefs = readLocalPrefs(userId);
    const hist = readLocalHistory(userId, prefs.saveHistory);
    const saved = readLocalDrafts(userId, prefs.saveDrafts);
    if (saved) {
      const hydrated = saved.tabs.slice(0, MAX_SQL_TABS).map((t, idx) => ({
        ...makeInitialTab(idx + 1, t.sql),
        id: t.id,
        title: t.title,
        connectionId: t.connectionId,
        schema: t.schema,
      }));
      const active = hydrated.some((t) => t.id === saved.activeTabId)
        ? saved.activeTabId
        : (hydrated[0]?.id ?? firstTab.id);
      set({
        userId,
        saveHistory: prefs.saveHistory,
        saveDrafts: prefs.saveDrafts,
        history: hist,
        tabs: hydrated,
        activeTabId: active,
      });
      return;
    }
    set({
      userId,
      saveHistory: prefs.saveHistory,
      saveDrafts: prefs.saveDrafts,
      history: hist,
    });
  },

  setPreferences: (patch) => {
    const state = get();
    const nextPrefs: SqlPreferences = {
      saveHistory: patch.saveHistory ?? state.saveHistory,
      saveDrafts: patch.saveDrafts ?? state.saveDrafts,
    };
    const nextHistory = nextPrefs.saveHistory ? state.history : [];
    if (state.userId && typeof window !== "undefined") {
      try {
        if (!nextPrefs.saveHistory && !nextPrefs.saveDrafts) {
          window.localStorage.removeItem(prefsKey(state.userId));
        } else {
          window.localStorage.setItem(prefsKey(state.userId), JSON.stringify(nextPrefs));
        }
        if (!nextPrefs.saveHistory) {
          window.localStorage.removeItem(historyKey(state.userId));
        }
        writeLocalDrafts(state.userId, nextPrefs.saveDrafts, state.tabs, state.activeTabId);
      } catch {
        // Ignore storage failures.
      }
    }
    set({
      saveHistory: nextPrefs.saveHistory,
      saveDrafts: nextPrefs.saveDrafts,
      history: nextHistory,
    });
  },

  clearHistory: () => {
    const uid = get().userId;
    if (uid && typeof window !== "undefined") {
      try {
        window.localStorage.removeItem(historyKey(uid));
      } catch {
        // Ignore storage failures.
      }
    }
    set({ history: [] });
  },

  addTab: (initial) => {
    const state = get();
    const num = state.tabs.length + 1;
    const created: SqlQueryTabState = {
      ...makeInitialTab(num, initial?.sql ?? ""),
      title: initial?.title ?? `Query ${num}`,
      connectionId: initial?.connectionId ?? null,
      schema: initial?.schema ?? "",
    };
    let nextTabs = [...state.tabs, created];
    if (nextTabs.length > MAX_SQL_TABS) {
      nextTabs = nextTabs.slice(nextTabs.length - MAX_SQL_TABS);
    }
    writeLocalDrafts(state.userId, state.saveDrafts, nextTabs, created.id);
    set({ tabs: nextTabs, activeTabId: created.id });
    return created.id;
  },

  closeTab: (tabId) => {
    const state = get();
    if (state.tabs.length <= 1) {
      return;
    }
    const idx = state.tabs.findIndex((t) => t.id === tabId);
    if (idx < 0) {
      return;
    }
    const nextTabs = state.tabs.filter((t) => t.id !== tabId);
    const nextActive =
      state.activeTabId === tabId
        ? (nextTabs[Math.max(0, idx - 1)]?.id ?? nextTabs[0]!.id)
        : state.activeTabId;
    writeLocalDrafts(state.userId, state.saveDrafts, nextTabs, nextActive);
    set({ tabs: nextTabs, activeTabId: nextActive });
  },

  setActiveTab: (tabId) => {
    const state = get();
    if (!state.tabs.some((t) => t.id === tabId)) {
      return;
    }
    writeLocalDrafts(state.userId, state.saveDrafts, state.tabs, tabId);
    set({ activeTabId: tabId });
  },

  updateTab: (tabId, patch) => {
    const state = get();
    const nextTabs = state.tabs.map((t) => (t.id === tabId ? { ...t, ...patch } : t));
    if (patch.sql !== undefined || patch.connectionId !== undefined || patch.schema !== undefined || patch.title !== undefined) {
      writeLocalDrafts(state.userId, state.saveDrafts, nextTabs, state.activeTabId);
    }
    set({ tabs: nextTabs });
  },

  appendTabRows: (tabId, batch, rowsSoFar, bytesSoFar) => {
    set((state) => ({
      tabs: state.tabs.map((t) =>
        t.id === tabId
          ? {
              ...t,
              rows: [...t.rows, ...batch],
              rowsReturned: rowsSoFar,
              bytesSent: bytesSoFar,
            }
          : t,
      ),
    }));
  },

  recordHistoryItem: (item) => {
    const state = get();
    if (!state.saveHistory) {
      return;
    }
    const next = [item, ...state.history].slice(0, MAX_HISTORY_ITEMS);
    if (state.userId && typeof window !== "undefined") {
      try {
        window.localStorage.setItem(historyKey(state.userId), JSON.stringify(next));
      } catch {
        // Ignore storage failures.
      }
    }
    set({ history: next });
  },

  resetSessionUI: () => {
    const fresh = makeInitialTab(1);
    set({
      userId: null,
      tabs: [fresh],
      activeTabId: fresh.id,
      saveHistory: false,
      saveDrafts: false,
      history: [],
    });
  },
}));
