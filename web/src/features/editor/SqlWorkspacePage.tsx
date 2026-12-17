import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Check,
  History,
  Lock,
  Play,
  Plus,
  RotateCcw,
  ShieldAlert,
  Sparkles,
  Square,
  TerminalSquare,
  Trash2,
  Unlock,
  X,
} from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { EmptyState, ErrorState, LoadingState } from "@/components/ui/state-panel";
import { ExplainPanel } from "@/features/editor/ExplainPanel";
import { SqlCodeEditor } from "@/features/editor/SqlCodeEditor";
import {
  type SqlCodeEditorHandle,
  type SqlCompletionMetadata,
} from "@/features/editor/sql-highlighter";
import { SqlResultsGrid } from "@/features/editor/SqlResultsGrid";
import {
  ApiClientError,
  beginSqlTransaction,
  cancelSqlQuery,
  commitSqlTransaction,
  createSqlQuery,
  executeWriteSql,
  explainSqlQuery,
  previewWriteSql,
  rollbackSqlTransaction,
  type TableMetadata,
  type TableSummary,
  type WriteSQLPreviewResponse,
} from "@/lib/api/client";
import { useConnectionsQuery, useDocumentTitle, useSchemasQuery } from "@/lib/api/queries";
import { streamSqlQuery } from "@/lib/api/query-stream";
import { formatBytes, formatNumber, formatTime } from "@/lib/formatters/format";
import { cn } from "@/lib/utils";
import {
  isSqlTabDirty,
  redactSqlPreview,
  useSqlWorkspaceStore,
} from "@/stores/sql-workspace-store";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function SqlWorkspacePage() {
  useDocumentTitle("SQL workspace");
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const density = useWorkspaceStore((s) => s.density);
  const activeConnectionId = useWorkspaceStore((s) => s.activeConnectionId);
  const announce = useWorkspaceStore((s) => s.announce);

  const tabs = useSqlWorkspaceStore((s) => s.tabs);
  const activeTabId = useSqlWorkspaceStore((s) => s.activeTabId);
  const saveHistory = useSqlWorkspaceStore((s) => s.saveHistory);
  const saveDrafts = useSqlWorkspaceStore((s) => s.saveDrafts);
  const history = useSqlWorkspaceStore((s) => s.history);
  const addTab = useSqlWorkspaceStore((s) => s.addTab);
  const closeTab = useSqlWorkspaceStore((s) => s.closeTab);
  const setActiveTab = useSqlWorkspaceStore((s) => s.setActiveTab);
  const updateTab = useSqlWorkspaceStore((s) => s.updateTab);
  const appendTabRows = useSqlWorkspaceStore((s) => s.appendTabRows);
  const recordHistoryItem = useSqlWorkspaceStore((s) => s.recordHistoryItem);
  const setPreferences = useSqlWorkspaceStore((s) => s.setPreferences);
  const clearHistory = useSqlWorkspaceStore((s) => s.clearHistory);

  const connectionsQuery = useConnectionsQuery(true);
  const connections = React.useMemo(() => connectionsQuery.data ?? [], [connectionsQuery.data]);

  const activeTab = React.useMemo(
    () => tabs.find((t) => t.id === activeTabId) ?? tabs[0]!,
    [tabs, activeTabId],
  );

  const selectedConnId =
    activeTab.connectionId && connections.some((c) => c.id === activeTab.connectionId)
      ? activeTab.connectionId
      : activeConnectionId && connections.some((c) => c.id === activeConnectionId)
        ? activeConnectionId
        : (connections[0]?.id ?? "");

  const selectedConn = React.useMemo(
    () => connections.find((c) => c.id === selectedConnId) ?? null,
    [connections, selectedConnId],
  );

  const schemasQuery = useSchemasQuery(selectedConnId || null);
  const schemas = React.useMemo(() => schemasQuery.data?.schemas ?? [], [schemasQuery.data]);

  const selectedSchema =
    activeTab.schema && schemas.some((s) => s.name === activeTab.schema)
      ? activeTab.schema
      : (selectedConn?.default_database ?? "");

  // Collect completion items strictly from already-cached explorer metadata (0 extra network calls).
  const completionData = React.useMemo<SqlCompletionMetadata>(() => {
    const schemaNames = schemas.map((s) => s.name);
    const tableNames: string[] = [];
    const columns: Array<{ table: string; name: string; type: string }> = [];
    if (selectedConnId) {
      for (const sc of schemaNames) {
        const tRes = queryClient.getQueryData<{ tables: TableSummary[] }>([
          "explorer",
          selectedConnId,
          "tables",
          sc,
        ]);
        if (tRes?.tables) {
          for (const tbl of tRes.tables) {
            tableNames.push(tbl.name);
            const mRes = queryClient.getQueryData<{ metadata: TableMetadata }>([
              "explorer",
              selectedConnId,
              "table-meta",
              sc,
              tbl.name,
            ]);
            if (mRes?.metadata?.columns) {
              for (const col of mRes.metadata.columns) {
                columns.push({ table: tbl.name, name: col.name, type: col.data_type });
              }
            }
          }
        }
      }
    }
    return { schemas: schemaNames, tables: tableNames, columns };
  }, [schemas, selectedConnId, queryClient]);

  const editorRef = React.useRef<SqlCodeEditorHandle | null>(null);
  const streamAbortsRef = React.useRef<Record<string, AbortController>>({});
  const explainAbortsRef = React.useRef<Record<string, AbortController>>({});
  const cancelNotesRef = React.useRef<Record<string, string>>({});
  const [settingsOpen, setSettingsOpen] = React.useState(false);
  const [actionWarning, setActionWarning] = React.useState("");
  const [cancelNotice, setCancelNotice] = React.useState("");
  const [writeBusy, setWriteBusy] = React.useState(false);
  const [txBusy, setTxBusy] = React.useState(false);
  const [writePreview, setWritePreview] = React.useState<WriteSQLPreviewResponse | null>(null);
  const [writePendingSql, setWritePendingSql] = React.useState("");
  const [writePendingTxId, setWritePendingTxId] = React.useState("");

  const canWrite = Boolean(selectedConn && !selectedConn.read_only && selectedConn.can_write);
  const hasOpenTx = activeTab.txSession?.status === "open";

  React.useEffect(() => {
    setWritePreview(null);
    setWritePendingSql("");
    setWritePendingTxId("");
  }, [activeTab.id]);

  React.useEffect(() => {
    if (activeTab.writeMode && selectedConn && !canWrite) {
      updateTab(activeTab.id, { writeMode: false, txSession: null });
    }
  }, [activeTab.id, activeTab.writeMode, canWrite, selectedConn, updateTab]);

  const stopTabRequests = React.useCallback((tabId: string) => {
    const stream = streamAbortsRef.current[tabId];
    const explain = explainAbortsRef.current[tabId];
    delete streamAbortsRef.current[tabId];
    delete explainAbortsRef.current[tabId];
    delete cancelNotesRef.current[tabId];
    if (stream) {
      stream.abort();
      const tab = useSqlWorkspaceStore.getState().tabs.find((candidate) => candidate.id === tabId);
      if (tab?.status === "queued" || tab?.status === "running") {
        updateTab(tabId, { status: "cancelled", cancelState: "local_stopped" });
      }
    }
    if (explain) {
      explain.abort();
      updateTab(tabId, { explaining: false });
    }
  }, [updateTab]);

  React.useEffect(() => {
    const streams = streamAbortsRef.current;
    const explains = explainAbortsRef.current;
    const cancellationNotes = cancelNotesRef.current;
    return () => {
      for (const id of new Set([...Object.keys(streams), ...Object.keys(explains), ...Object.keys(cancellationNotes)])) {
        stopTabRequests(id);
      }
    };
  }, [stopTabRequests]);

  const isRunning = activeTab.status === "queued" || activeTab.status === "running";
  const rowHeight = density === "compact" ? 32 : 38;

  const executeStatement = async (sqlText: string) => {
    const targetTabId = activeTab.id;
    const trimmed = sqlText.trim();
    setActionWarning("");
    setCancelNotice("");

    if (!selectedConnId) {
      setActionWarning("Select a database connection before running SQL.");
      return;
    }
    if (!trimmed) {
      setActionWarning("Enter a SQL statement before running.");
      return;
    }

    streamAbortsRef.current[targetTabId]?.abort();
    const ac = new AbortController();
    streamAbortsRef.current[targetTabId] = ac;
    delete cancelNotesRef.current[targetTabId];
    const isCurrent = () => !ac.signal.aborted && streamAbortsRef.current[targetTabId] === ac;

    updateTab(targetTabId, {
      connectionId: selectedConnId,
      schema: selectedSchema,
      lastExecutedSql: activeTab.sql,
      status: "queued",
      cancelState: "none",
      queryId: null,
      statementType: "",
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
    });

    try {
      const created = await createSqlQuery(
        selectedConnId,
        {
          sql: trimmed,
          schema: selectedSchema || undefined,
        },
        ac.signal,
      );

      if (!isCurrent()) return;
      updateTab(targetTabId, {
        queryId: created.query_id,
        status: "running",
        statementType: created.statement_type,
        limits: created.limits,
      });

      await streamSqlQuery(
        created.query_id,
        {
          onMeta: (meta) => {
            if (!isCurrent()) return;
            updateTab(targetTabId, {
              statementType: meta.statement_type,
              columns: meta.columns,
              limits: meta.limits,
            });
          },
          onRowsBatch: (batch, rowsSoFar, bytesSoFar) => {
            if (!isCurrent()) return;
            appendTabRows(targetTabId, batch, rowsSoFar, bytesSoFar);
          },
          onTerminal: (term) => {
            if (!isCurrent()) return;
            const explicitMsg = cancelNotesRef.current[targetTabId];
            updateTab(targetTabId, {
              status: term.status,
              cancelState: term.cancel_state,
              rowsReturned: term.rows_returned,
              bytesSent: term.bytes_sent,
              truncated: term.truncated,
              truncationReason: term.truncation_reason ?? "",
              durationMS: term.duration_ms,
              serverOwnershipVerified: term.server_ownership_verified,
              error:
                term.status === "failed"
                  ? term.error_message || "SQL execution failed."
                  : term.status === "cancelled" && explicitMsg
                    ? ""
                    : term.status === "cancelled"
                      ? term.error_message || "Query execution cancelled."
                      : "",
            });
            recordHistoryItem({
              id: created.query_id,
              connectionId: selectedConnId,
              schema: selectedSchema,
              preview: redactSqlPreview(trimmed),
              executedAt: new Date().toISOString(),
              status: term.status,
              durationMS: term.duration_ms,
            });
            announce(
              `Query ${term.status}: ${formatNumber(term.rows_returned)} rows in ${term.duration_ms} ms`,
            );
          },
          onError: (streamErr) => {
            if (!isCurrent()) return;
            updateTab(targetTabId, {
              status: "failed",
              error: streamErr.message,
            });
            announce(`Query stream error: ${streamErr.message}`);
          },
        },
        ac.signal,
      );
    } catch (err) {
      if (!isCurrent()) return;
      const message =
        err instanceof ApiClientError ? err.message : err instanceof Error ? err.message : "Failed to run SQL query.";
      updateTab(targetTabId, {
        status: "failed",
        error: message,
      });
      announce(`Query rejected: ${message}`);
    } finally {
      if (streamAbortsRef.current[targetTabId] === ac) {
        delete streamAbortsRef.current[targetTabId];
      }
    }
  };

  const handleToggleWriteMode = () => {
    setActionWarning("");
    if (activeTab.writeMode) {
      if (hasOpenTx) {
        setActionWarning("Commit or roll back the open transaction before switching back to read-only mode.");
        return;
      }
      updateTab(activeTab.id, { writeMode: false });
      announce("Switched SQL tab to read-only mode");
      return;
    }
    if (!canWrite) {
      setActionWarning("Write mode requires a write-enabled connection and write permission.");
      return;
    }
    updateTab(activeTab.id, { writeMode: true, error: "" });
    announce("Enabled opt-in write mode for this SQL tab");
  };

  const handleBeginTx = async () => {
    if (!selectedConnId || !canWrite) {
      return;
    }
    setActionWarning("");
    setTxBusy(true);
    try {
      const snap = await beginSqlTransaction(selectedConnId, {
        schema: selectedSchema || undefined,
      });
      updateTab(activeTab.id, {
        connectionId: selectedConnId,
        schema: selectedSchema,
        txSession: snap,
        error: "",
      });
      announce(`Started pinned transaction ${snap.tx_id.slice(0, 8)}`);
    } catch (err) {
      const msg = err instanceof ApiClientError ? err.message : "Failed to start pinned transaction.";
      setActionWarning(msg);
    } finally {
      setTxBusy(false);
    }
  };

  const handleFinishTx = async (commit: boolean) => {
    const tx = activeTab.txSession;
    if (!selectedConnId || !tx || tx.status !== "open") {
      return;
    }
    setActionWarning("");
    setTxBusy(true);
    try {
      const snap = commit
        ? await commitSqlTransaction(selectedConnId, tx.tx_id)
        : await rollbackSqlTransaction(selectedConnId, tx.tx_id);
      updateTab(activeTab.id, { txSession: snap, error: "" });
      announce(commit ? "Committed pinned transaction" : "Rolled back pinned transaction");
    } catch (err) {
      const msg =
        err instanceof ApiClientError
          ? err.message
          : commit
            ? "Failed to commit pinned transaction."
            : "Failed to roll back pinned transaction.";
      setActionWarning(msg);
      if (commit) {
        updateTab(activeTab.id, {
          txSession: { ...tx, status: "unknown" },
        });
      }
    } finally {
      setTxBusy(false);
    }
  };

  const handlePreviewWriteSQL = async (sqlText: string) => {
    const trimmed = sqlText.trim();
    setActionWarning("");
    setCancelNotice("");
    if (!selectedConnId || !canWrite) {
      setActionWarning("Select a write-enabled connection with write permissions.");
      return;
    }
    if (!trimmed) {
      setActionWarning("Enter a single DML or supported DDL statement to preview.");
      return;
    }
    const openTxId = activeTab.txSession?.status === "open" ? activeTab.txSession.tx_id : "";
    setWriteBusy(true);
    updateTab(activeTab.id, { error: "" });
    try {
      const res = await previewWriteSql(selectedConnId, {
        sql: trimmed,
        schema: selectedSchema || undefined,
        tx_id: openTxId || undefined,
      });
      setWritePendingSql(trimmed);
      setWritePendingTxId(openTxId);
      setWritePreview(res);
      announce(`Prepared ${res.statement_type} write preview`);
    } catch (err) {
      const msg = err instanceof ApiClientError ? err.message : "Failed to preview write SQL.";
      updateTab(activeTab.id, { error: msg });
      announce(`Write SQL preview rejected: ${msg}`);
    } finally {
      setWriteBusy(false);
    }
  };

  const handleConfirmWriteSQL = async () => {
    if (!writePreview || !selectedConnId) {
      return;
    }
    const pendingSql = writePendingSql;
    const pendingTxId = writePendingTxId;
    const token = writePreview.confirmation_token;
    setWriteBusy(true);
    try {
      const res = await executeWriteSql(selectedConnId, {
        sql: pendingSql,
        schema: selectedSchema || undefined,
        tx_id: pendingTxId || undefined,
        confirmation_token: token,
      });
      const currentTx = activeTab.txSession;
      let nextTx = currentTx;
      if (pendingTxId && currentTx && currentTx.tx_id === pendingTxId) {
        if (res.tx_state === "open") {
          nextTx = {
            ...currentTx,
            statement_count: currentTx.statement_count + 1,
            last_used_at: new Date().toISOString(),
          };
        } else if (res.tx_state !== "none") {
          nextTx = { ...currentTx, status: res.tx_state };
        }
      }
      updateTab(activeTab.id, {
        lastExecutedSql: activeTab.sql,
        lastWriteResult: res,
        txSession: nextTx,
        error: "",
      });
      setWritePreview(null);
      setWritePendingSql("");
      setWritePendingTxId("");
      if (res.is_ddl) {
        void queryClient.invalidateQueries({ queryKey: ["explorer", selectedConnId] });
      }
      if (res.status === "unknown") {
        announce("Write outcome unknown. Inspect target state before retrying.");
      } else {
        announce(
          `Executed ${res.statement_type}: ${formatNumber(res.affected_rows)} affected rows in ${res.duration_ms} ms`,
        );
      }
    } catch (err) {
      const msg = err instanceof ApiClientError ? err.message : "Failed to execute write SQL.";
      setWritePreview(null);
      setWritePendingSql("");
      setWritePendingTxId("");
      updateTab(activeTab.id, { error: msg });
      announce(`Write SQL execution failed: ${msg}`);
    } finally {
      setWriteBusy(false);
    }
  };

  const handleRunSelection = () => {
    const selected = editorRef.current?.getSelectedText() ?? "";
    if (!selected) {
      setActionWarning("Select SQL text in the editor first to run a selection.");
      return;
    }
    if (activeTab.writeMode) {
      void handlePreviewWriteSQL(selected);
      return;
    }
    void executeStatement(selected);
  };

  const handleCancelActive = async () => {
    const tabId = activeTab.id;
    const qid = activeTab.queryId;
    const stream = streamAbortsRef.current[tabId];
    if (!stream || cancelNotesRef.current[tabId]) return;

    setCancelNotice("Cancellation requested…");
    if (!qid) {
      stopTabRequests(tabId);
      setCancelNotice("Local query request stopped.");
      return;
    }

    cancelNotesRef.current[tabId] = qid;
    try {
      const res = await cancelSqlQuery(qid);
      if (cancelNotesRef.current[tabId] !== qid) return;
      stream.abort();
      setCancelNotice(res.message);
      updateTab(tabId, {
        status: res.status === "running" || res.status === "queued" ? "cancelled" : res.status,
        cancelState: res.cancel_state,
      });
      announce(res.message);
    } catch (err) {
      if (cancelNotesRef.current[tabId] !== qid) return;
      stream.abort();
      const msg = err instanceof ApiClientError ? err.message : "Local stream stopped. Remote status is unknown.";
      setCancelNotice(msg);
      updateTab(tabId, { status: "cancelled", cancelState: "unknown_outcome" });
    } finally {
      if (cancelNotesRef.current[tabId] === qid) {
        delete cancelNotesRef.current[tabId];
      }
    }
  };

  const handleExplain = async () => {
    setActionWarning("");
    const sel = editorRef.current?.getSelectedText() ?? "";
    const sqlText = (sel || activeTab.sql).trim();
    if (!selectedConnId || !sqlText) {
      setActionWarning("Select a connection and enter a SELECT or WITH query to explain.");
      return;
    }
    const tabId = activeTab.id;
    explainAbortsRef.current[tabId]?.abort();
    const controller = new AbortController();
    explainAbortsRef.current[tabId] = controller;
    updateTab(tabId, { explaining: true, explainError: "", explain: null });
    try {
      const res = await explainSqlQuery(selectedConnId, {
        sql: sqlText,
        schema: selectedSchema || undefined,
      }, controller.signal);
      if (controller.signal.aborted) return;
      updateTab(tabId, { explaining: false, explain: res });
      announce(`Generated EXPLAIN plan (${res.rows.length} steps)`);
    } catch (err) {
      if (controller.signal.aborted) return;
      const msg = err instanceof ApiClientError ? err.message : "Failed to run EXPLAIN.";
      updateTab(tabId, { explaining: false, explainError: msg });
    } finally {
      if (explainAbortsRef.current[tabId] === controller) {
        delete explainAbortsRef.current[tabId];
      }
    }
  };

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-5"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
              SQL workspace
            </h1>
            {activeTab.writeMode ? (
              <Badge tone="warning">
                <Unlock className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>Write mode</span>
              </Badge>
            ) : (
              <Badge tone="neutral">
                <Lock className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>Read-only mode</span>
              </Badge>
            )}
            {selectedConn?.is_production ? (
              <Badge tone="warning">
                <ShieldAlert className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>Production</span>
              </Badge>
            ) : null}
          </div>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            {activeTab.writeMode
              ? "Opt-in single-statement write mode with preview confirmation and bounded pinned transactions."
              : "Bounded single-statement read-only SQL execution with NDJSON streaming and explicit cancellation."}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2 shrink-0">
          {canWrite ? (
            <Button
              variant="secondary"
              size="sm"
              disabled={isRunning || writeBusy || txBusy}
              onClick={handleToggleWriteMode}
            >
              {activeTab.writeMode ? (
                <>
                  <Lock className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  <span>Switch to read-only</span>
                </>
              ) : (
                <>
                  <Unlock className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  <span>Enable write mode</span>
                </>
              )}
            </Button>
          ) : null}
          <Button
            variant="secondary"
            size="sm"
            onClick={() => setSettingsOpen(true)}
          >
            <History className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
            History &amp; drafts
          </Button>
        </div>
      </div>

      {connectionsQuery.isPending ? (
        <LoadingState label="Loading saved connections…" />
      ) : connections.length === 0 ? (
        <EmptyState
          icon={<TerminalSquare className="size-4 shrink-0" strokeWidth={1.5} />}
          title="No connections configured"
          description="Add a MySQL or MariaDB connection before running read-only SQL queries or inspecting execution plans."
          action={
            <Button variant="primary" onClick={() => navigate("/connections")}>
              Go to connections
            </Button>
          }
        />
      ) : (
        <div className="space-y-3">
          {/* Multi-tab SQL workspace switcher */}
          <div className="flex items-center gap-1.5 overflow-x-auto border-b border-line pb-1.5">
            <div role="tablist" aria-label="SQL query tabs" className="flex items-center gap-1">
              {tabs.map((tab) => {
                const selected = tab.id === activeTab.id;
                const dirty = isSqlTabDirty(tab);
                return (
                  <div
                    key={tab.id}
                    className={cn(
                      "flex items-center rounded-md border text-xs transition-[background-color,border-color] duration-150 ease-out",
                      selected
                        ? "border-accent bg-accent-tint text-accent-fg"
                        : "border-line bg-surface text-ink-secondary hover:bg-hover hover:text-ink",
                    )}
                  >
                    <button
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      onClick={() => setActiveTab(tab.id)}
                      className="flex h-8 items-center gap-1.5 px-2.5 font-medium cursor-pointer"
                    >
                      <span>{tab.title}</span>
                      {dirty ? (
                        <span
                          aria-label="Unsaved draft"
                          title="Modified SQL draft"
                          className="size-1.5 rounded-full bg-warning"
                        />
                      ) : null}
                    </button>
                    {tabs.length > 1 ? (
                      <button
                        type="button"
                        aria-label={`Close ${tab.title} SQL tab`}
                        onClick={() => { stopTabRequests(tab.id); closeTab(tab.id); }}
                        className="me-1 inline-flex size-6 items-center justify-center rounded text-ink-muted hover:bg-hover hover:text-ink cursor-pointer"
                      >
                        <X className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                      </button>
                    ) : null}
                  </div>
                );
              })}
            </div>

            <Button
              variant="ghost"
              size="sm"
              disabled={tabs.length >= 8}
              onClick={() =>
                addTab({
                  connectionId: selectedConnId || null,
                  schema: selectedSchema,
                  sql: "",
                })
              }
            >
              <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              New tab
            </Button>
          </div>

          {/* Connection, schema, and action toolbar */}
          <div className="flex flex-col gap-3 rounded-lg border border-line bg-surface p-3 lg:flex-row lg:items-end lg:justify-between">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:flex lg:items-end lg:gap-3 min-w-0">
              <div className="space-y-1 min-w-0">
                <Label htmlFor="sql-connection-select">Connection</Label>
                <Select
                  id="sql-connection-select"
                  value={selectedConnId}
                  disabled={hasOpenTx}
                  onChange={(e) =>
                    updateTab(activeTab.id, {
                      connectionId: e.target.value,
                      schema: "",
                      writeMode: false,
                      txSession: null,
                      lastWriteResult: null,
                    })
                  }
                  className="h-9 sm:min-w-48 text-base sm:text-xs"
                >
                  {connections.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name} ({c.dialect})
                    </option>
                  ))}
                </Select>
              </div>

              <div className="space-y-1 min-w-0">
                <Label htmlFor="sql-schema-select">Schema context</Label>
                <Select
                  id="sql-schema-select"
                  value={selectedSchema}
                  disabled={hasOpenTx}
                  onChange={(e) => updateTab(activeTab.id, { schema: e.target.value })}
                  className="h-9 sm:min-w-44 text-base sm:text-xs"
                >
                  <option value="">Default database</option>
                  {schemas.map((s) => (
                    <option key={s.name} value={s.name}>
                      {s.name}
                    </option>
                  ))}
                </Select>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2 shrink-0">
              {activeTab.writeMode ? (
                <>
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={writeBusy || txBusy}
                    onClick={() => void handlePreviewWriteSQL(activeTab.sql)}
                  >
                    <Play className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    {writeBusy ? "Previewing…" : "Preview write SQL"}
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={writeBusy || txBusy}
                    onClick={handleRunSelection}
                  >
                    Preview selection
                  </Button>
                </>
              ) : (
                <>
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={isRunning}
                    onClick={() => void executeStatement(activeTab.sql)}
                  >
                    <Play className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    Run query
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={isRunning}
                    onClick={handleRunSelection}
                  >
                    Run selection
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={!isRunning}
                    onClick={() => void handleCancelActive()}
                  >
                    <Square className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    Cancel
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={activeTab.explaining}
                    onClick={() => void handleExplain()}
                  >
                    <Sparkles className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    {activeTab.explaining ? "Explaining…" : "Explain"}
                  </Button>
                </>
              )}
            </div>
          </div>

          {activeTab.writeMode && canWrite ? (
            <section
              aria-label="Write mode and pinned transaction controls"
              className="rounded-lg border border-line bg-surface p-3 space-y-2.5"
            >
              <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <div className="min-w-0 space-y-0.5 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone="warning">Write mode active</Badge>
                    {selectedConn?.write_username ? (
                      <span className="font-mono text-ink-secondary">
                        Write user: <bdi>{selectedConn.write_username}</bdi>
                      </span>
                    ) : null}
                  </div>
                  <p className="text-ink-secondary">
                    Statements run against the separate write pool after explicit preview confirmation. Multi-statement scripts are disabled.
                  </p>
                </div>

                <div className="flex flex-wrap items-center gap-2 shrink-0">
                  {hasOpenTx ? (
                    <>
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={txBusy || writeBusy}
                        onClick={() => void handleFinishTx(true)}
                      >
                        <Check className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                        Commit transaction
                      </Button>
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={txBusy || writeBusy}
                        onClick={() => void handleFinishTx(false)}
                      >
                        <RotateCcw className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                        Rollback transaction
                      </Button>
                    </>
                  ) : (
                    <Button
                      variant="secondary"
                      size="sm"
                      disabled={txBusy || writeBusy}
                      onClick={() => void handleBeginTx()}
                    >
                      {txBusy ? "Starting…" : "Begin transaction"}
                    </Button>
                  )}
                </div>
              </div>

              {activeTab.txSession ? (
                <div
                  role="status"
                  className="rounded-md border border-line bg-subtle px-3 py-2 text-xs space-y-1"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge
                      tone={
                        activeTab.txSession.status === "open"
                          ? "info"
                          : activeTab.txSession.status === "committed"
                            ? "success"
                            : activeTab.txSession.status === "rolled_back"
                              ? "neutral"
                              : "warning"
                      }
                    >
                      Transaction {activeTab.txSession.status.replace("_", " ")}
                    </Badge>
                    <span className="font-mono text-ink-secondary">
                      ID <bdi>{activeTab.txSession.tx_id.slice(0, 8)}</bdi>
                    </span>
                    <span className="font-mono tabular-nums text-ink-secondary">
                      Statements: {formatNumber(activeTab.txSession.statement_count)}
                    </span>
                    {activeTab.txSession.status === "open" ? (
                      <span className="font-mono tabular-nums text-ink-muted">
                        Idle timeout: {formatTime(new Date(activeTab.txSession.idle_expires_at))}
                      </span>
                    ) : null}
                  </div>
                  {activeTab.txSession.status === "open" ? (
                    <p className="text-ink-secondary">
                      {activeTab.txSession.ddl_implicit_commit_warning} Connection and schema selection are locked until you commit or roll back.
                    </p>
                  ) : null}
                </div>
              ) : null}
            </section>
          ) : null}

          <SqlCodeEditor
            ref={editorRef}
            value={activeTab.sql}
            onChange={(val) => updateTab(activeTab.id, { sql: val })}
            onExecuteShortcut={() => {
              const sel = editorRef.current?.getSelectedText() ?? "";
              if (activeTab.writeMode) {
                void handlePreviewWriteSQL(sel || activeTab.sql);
                return;
              }
              void executeStatement(sel || activeTab.sql);
            }}
            completionData={completionData}
          />

          {actionWarning ? (
            <p role="alert" className="rounded-md border border-line bg-warning-bg px-3 py-2 text-xs text-warning-fg">
              {actionWarning}
            </p>
          ) : null}

          {cancelNotice ? (
            <p className="rounded-md border border-line bg-subtle px-3 py-2 text-xs text-ink-secondary">
              {cancelNotice}
            </p>
          ) : null}

          {/* Execution telemetry and status bar */}
          {activeTab.status !== "idle" ? (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 py-2 text-xs">
              <div className="flex flex-wrap items-center gap-2">
                <Badge
                  tone={
                    activeTab.status === "completed"
                      ? "success"
                      : activeTab.status === "truncated" || activeTab.status === "cancelled"
                        ? "warning"
                        : activeTab.status === "failed" || activeTab.status === "unknown"
                          ? "danger"
                          : "info"
                  }
                >
                  {activeTab.status === "running" || activeTab.status === "queued"
                    ? "Running stream"
                    : activeTab.status === "truncated"
                      ? "Truncated"
                      : activeTab.status === "cancelled"
                        ? "Cancelled"
                        : activeTab.status === "failed"
                          ? "Failed"
                          : activeTab.status === "unknown"
                            ? "Unknown outcome"
                            : "Completed"}
                </Badge>

                {activeTab.statementType ? (
                  <span className="font-mono text-ink-secondary">{activeTab.statementType}</span>
                ) : null}

                <span className="font-mono tabular-nums text-ink-secondary">
                  {formatNumber(activeTab.rowsReturned)} rows · {formatBytes(activeTab.bytesSent)} ·{" "}
                  {activeTab.durationMS} ms
                </span>

                {activeTab.cancelState !== "none" ? (
                  <Badge tone="neutral" className="font-mono">
                    {activeTab.cancelState}
                  </Badge>
                ) : null}
              </div>

              {activeTab.limits ? (
                <span className="font-mono text-[0.6875rem] tabular-nums text-ink-muted">
                  Cap {formatNumber(activeTab.limits.max_rows)} rows / {formatBytes(activeTab.limits.max_bytes)} /{" "}
                  {Math.round(activeTab.limits.timeout_ms / 1000)}s
                </span>
              ) : null}
            </div>
          ) : null}

          {activeTab.truncated ? (
            <div className="flex items-start gap-2 rounded-md border border-line bg-warning-bg px-3 py-2 text-xs text-warning-fg">
              <AlertTriangle className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              <span>
                Results truncated ({activeTab.truncationReason || "limit_reached"}). Refine your WHERE clause or LIMIT to view a narrower slice.
              </span>
            </div>
          ) : null}

          {activeTab.writeMode && activeTab.lastWriteResult ? (
            activeTab.lastWriteResult.status === "unknown" ? (
              <div
                role="alert"
                className="rounded-lg border border-line bg-warning-bg p-3 text-xs text-warning-fg space-y-1.5"
              >
                <div className="flex items-center gap-2 font-semibold">
                  <AlertTriangle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  <span>Write outcome unknown</span>
                </div>
                <p>
                  {activeTab.lastWriteResult.error_message ||
                    "The database connection timed out or dropped before returning confirmation."}
                </p>
                <p>
                  Do not retry automatically. Inspect the target table or transaction status before running the statement again.
                </p>
              </div>
            ) : (
              <div
                role="status"
                className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 py-2.5 text-xs"
              >
                <div className="flex flex-wrap items-center gap-2">
                  <Badge tone="success">Write executed</Badge>
                  <span className="font-mono text-ink">
                    {activeTab.lastWriteResult.statement_type}
                  </span>
                  <span className="font-mono tabular-nums text-ink-secondary">
                    {formatNumber(activeTab.lastWriteResult.affected_rows)} affected rows
                    {activeTab.lastWriteResult.last_insert_id !== undefined
                      ? ` · Last ID ${activeTab.lastWriteResult.last_insert_id}`
                      : ""}{" "}
                    · {activeTab.lastWriteResult.duration_ms} ms
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Badge tone="neutral" className="font-mono">
                    tx: {activeTab.lastWriteResult.tx_state}
                  </Badge>
                  {activeTab.lastWriteResult.implicit_commit_possible ? (
                    <span className="text-ink-muted">Implicit commit may have occurred</span>
                  ) : null}
                </div>
              </div>
            )
          ) : null}

          {activeTab.error ? (
            <ErrorState title="SQL query error" description={activeTab.error} />
          ) : null}

          {activeTab.explainError ? (
            <ErrorState title="Unable to run EXPLAIN" description={activeTab.explainError} />
          ) : null}

          {activeTab.explain ? <ExplainPanel explain={activeTab.explain} /> : null}

          {activeTab.columns.length > 0 ? (
            activeTab.rows.length > 0 ? (
              <SqlResultsGrid
                columns={activeTab.columns}
                rows={activeTab.rows}
                rowHeight={rowHeight}
                caption={`SQL results for ${activeTab.title}`}
              />
            ) : !isRunning ? (
              <EmptyState
                icon={<TerminalSquare className="size-4 shrink-0" strokeWidth={1.5} />}
                title="Query returned 0 rows"
                description="Statement completed with column definitions intact and zero matching records."
              />
            ) : (
              <LoadingState label="Streaming matching query rows…" />
            )
          ) : isRunning ? (
            <LoadingState label="Executing SQL query and awaiting metadata…" />
          ) : null}
        </div>
      )}

      <ModalDialog
        open={writePreview !== null}
        onClose={() => {
          if (!writeBusy) {
            setWritePreview(null);
          }
        }}
        title="Confirm write SQL statement"
        description="Review the target database, statement classification, and safety warnings before executing."
        size="lg"
      >
        {writePreview ? (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Badge tone={writePreview.is_ddl || writePreview.missing_where_warning ? "warning" : "info"}>
                {writePreview.statement_type}
              </Badge>
              <span className="text-ink-secondary">
                Target: <strong className="font-medium text-ink"><bdi>{writePreview.target}</bdi></strong>
              </span>
              {writePendingTxId ? (
                <Badge tone="info" className="font-mono">
                  tx {writePendingTxId.slice(0, 8)}
                </Badge>
              ) : null}
            </div>

            {writePreview.warnings.length > 0 ? (
              <div className="space-y-1.5">
                {writePreview.warnings.map((warning, idx) => (
                  <div
                    key={idx}
                    role="alert"
                    className="flex items-start gap-2 rounded-md border border-line bg-warning-bg px-3 py-2 text-xs text-warning-fg"
                  >
                    <AlertTriangle className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    <span>{warning}</span>
                  </div>
                ))}
              </div>
            ) : null}

            <div className="space-y-1">
              <p className="text-xs font-medium text-ink-secondary">Statement preview</p>
              <pre className="max-h-56 overflow-auto rounded-md border border-line bg-subtle p-3 font-mono text-xs text-ink whitespace-pre-wrap break-words">
                {writePreview.sql_preview}
              </pre>
            </div>

            <div className="flex flex-wrap justify-end gap-2">
              <Button
                variant="secondary"
                disabled={writeBusy}
                onClick={() => setWritePreview(null)}
              >
                Cancel
              </Button>
              <Button
                variant={writePreview.missing_where_warning || writePreview.is_ddl ? "destructive" : "primary"}
                disabled={writeBusy}
                onClick={() => void handleConfirmWriteSQL()}
              >
                {writeBusy ? "Executing…" : "Execute write SQL"}
              </Button>
            </div>
          </div>
        ) : null}
      </ModalDialog>

      <ModalDialog
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        title="Query history and draft persistence"
        description="SQL statements and drafts stay only in memory unless you opt in per browser account below."
        size="lg"
      >
        <div className="space-y-4">
          <div className="space-y-2 rounded-md border border-line bg-subtle p-3 text-xs">
            <label className="flex items-center gap-2 text-ink cursor-pointer">
              <input
                type="checkbox"
                checked={saveHistory}
                onChange={(e) => setPreferences({ saveHistory: e.target.checked })}
                className="size-4 rounded border-line-strong"
              />
              <span>Save redacted query previews in local browser history (opt-in, max 20 items)</span>
            </label>
            <label className="flex items-center gap-2 text-ink cursor-pointer">
              <input
                type="checkbox"
                checked={saveDrafts}
                onChange={(e) => setPreferences({ saveDrafts: e.target.checked })}
                className="size-4 rounded border-line-strong"
              />
              <span>Restore unsaved SQL tab drafts in this browser for your user account</span>
            </label>
          </div>

          <div className="flex items-center justify-between gap-2">
            <h3 className="text-xs font-semibold text-ink-secondary">
              Recent query previews ({history.length})
            </h3>
            <Button
              variant="secondary"
              size="sm"
              disabled={history.length === 0}
              onClick={clearHistory}
            >
              <Trash2 className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              Clear history
            </Button>
          </div>

          {history.length === 0 ? (
            <p className="text-xs text-ink-muted">
              {saveHistory
                ? "No executed queries recorded yet."
                : "Local query history is disabled by default."}
            </p>
          ) : (
            <ul className="max-h-60 divide-y divide-line overflow-y-auto rounded-md border border-line">
              {history.map((h) => (
                <li key={h.id} className="flex items-center justify-between gap-3 px-3 py-2 text-xs">
                  <div className="min-w-0 space-y-0.5">
                    <p className="truncate font-mono text-ink">
                      <bdi>{h.preview}</bdi>
                    </p>
                    <p className="font-mono text-[0.6875rem] text-ink-muted tabular-nums">
                      {h.status} · {h.durationMS} ms · {formatTime(new Date(h.executedAt))}
                    </p>
                  </div>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      updateTab(activeTab.id, { sql: h.preview });
                      setSettingsOpen(false);
                    }}
                  >
                    Load
                  </Button>
                </li>
              ))}
            </ul>
          )}

          <div className="flex justify-end">
            <Button variant="secondary" onClick={() => setSettingsOpen(false)}>
              Close
            </Button>
          </div>
        </div>
      </ModalDialog>
    </div>
  );
}
