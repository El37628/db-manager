import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Copy,
  Eye,
  Hash,
  Info,
  Pencil,
  Plus,
  RefreshCw,
  Shield,
  ShieldAlert,
  SlidersHorizontal,
  Table2,
  Trash2,
} from "lucide-react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { EmptyState, ErrorState, LoadingState } from "@/components/ui/state-panel";
import {
  CellInspectorDialog,
  type InspectedCellTarget,
} from "@/features/browse/CellInspectorDialog";
import { ColumnVisibilityDialog } from "@/features/browse/ColumnVisibilityDialog";
import { FilterBar } from "@/features/browse/FilterBar";
import { browsePageCache } from "@/features/browse/page-cache";
import { RowDeleteDialog } from "@/features/browse/RowDeleteDialog";
import { RowEditorDialog } from "@/features/browse/RowEditorDialog";
import {
  TableDataGrid,
  type SelectedCellInfo,
} from "@/features/browse/TableDataGrid";
import { TableStructurePage } from "@/features/explorer/TableStructurePage";
import {
  ApiClientError,
  browseTablePage,
  countTableRows,
  fetchTableMetadata,
  type BrowseCountResponse,
  type BrowsePageResponse,
  type FilterCondition,
  type RowPayload,
  type SortSpec,
} from "@/lib/api/client";
import { useConnectionsQuery, useDocumentTitle, useTableMetadataQuery } from "@/lib/api/queries";
import { formatBytes, formatNumber } from "@/lib/formatters/format";
import { cn } from "@/lib/utils";
import { buildTableTabId, useWorkspaceStore } from "@/stores/workspace-store";

const PAGE_SIZE_OPTIONS = [50, 100, 250, 500, 1000] as const;

export function TableWorkspacePage() {
  const { connectionId = "", schema = "", table = "" } = useParams();
  const tabId = buildTableTabId(connectionId, schema, table);
  return (
    <TableWorkspaceInner
      key={tabId}
      connectionId={connectionId}
      schema={schema}
      table={table}
      tabId={tabId}
    />
  );
}

function TableWorkspaceInner({
  connectionId,
  schema,
  table,
  tabId,
}: {
  connectionId: string;
  schema: string;
  table: string;
  tabId: string;
}) {
  const [searchParams, setSearchParams] = useSearchParams();
  const queryClient = useQueryClient();

  const density = useWorkspaceStore((s) => s.density);
  const setActiveConnectionId = useWorkspaceStore((s) => s.setActiveConnectionId);
  const openTableTab = useWorkspaceStore((s) => s.openTableTab);
  const announce = useWorkspaceStore((s) => s.announce);

  const activeView = searchParams.get("view") === "structure" ? "structure" : "data";

  useDocumentTitle(table ? `${table} — ${activeView === "structure" ? "Structure" : "Browse"}` : "Table");

  React.useEffect(() => {
    if (connectionId && schema && table) {
      setActiveConnectionId(connectionId);
      openTableTab({ connectionId, schema, table });
    }
  }, [connectionId, schema, table, setActiveConnectionId, openTableTab]);

  const [pageSize, setPageSize] = React.useState<number>(100);
  const [sort, setSort] = React.useState<SortSpec[]>([]);
  const [filters, setFilters] = React.useState<FilterCondition[]>([]);
  const [cursor, setCursor] = React.useState<string>("");
  const [direction, setDirection] = React.useState<"next" | "prev">("next");
  const [reloadNonce, setReloadNonce] = React.useState(0);

  const [hiddenColumns, setHiddenColumns] = React.useState<Record<string, boolean>>({});
  const [columnWidths, setColumnWidths] = React.useState<Record<string, number>>({});
  const [columnsDialogOpen, setColumnsDialogOpen] = React.useState(false);

  const [pageData, setPageData] = React.useState<BrowsePageResponse | null>(null);
  const [loadingPage, setLoadingPage] = React.useState(false);
  const [pageError, setPageError] = React.useState<ApiClientError | Error | null>(null);

  const [selectedCell, setSelectedCell] = React.useState<SelectedCellInfo | null>(null);
  const [inspectTarget, setInspectTarget] = React.useState<InspectedCellTarget | null>(null);
  const [rowEditMode, setRowEditMode] = React.useState<"insert" | "edit" | null>(null);
  const [editTargetRow, setEditTargetRow] = React.useState<RowPayload | null>(null);
  const [deleteTargetRow, setDeleteTargetRow] = React.useState<RowPayload | null>(null);

  const [countResult, setCountResult] = React.useState<BrowseCountResponse | null>(null);
  const [counting, setCounting] = React.useState(false);
  const [countError, setCountError] = React.useState<string>("");
  const [refreshingMeta, setRefreshingMeta] = React.useState(false);

  const connectionsQuery = useConnectionsQuery(true);
  const activeConn = React.useMemo(
    () => connectionsQuery.data?.find((c) => c.id === connectionId) ?? null,
    [connectionsQuery.data, connectionId],
  );
  const metaQuery = useTableMetadataQuery(connectionId, schema, table);

  React.useEffect(() => {
    if (!connectionId || !schema || !table || activeView !== "data") {
      return;
    }

    const reqPayload = {
      schema,
      table,
      page_size: pageSize,
      sort,
      filters,
      cursor: cursor || undefined,
      direction: cursor ? direction : undefined,
    };
    const cacheKey = JSON.stringify(reqPayload);

    if (reloadNonce === 0) {
      const cached = browsePageCache.get(tabId, cacheKey);
      if (cached) {
        setPageData(cached);
        setPageError(null);
        setLoadingPage(false);
        return;
      }
    }

    const ac = new AbortController();
    setLoadingPage(true);
    setPageError(null);
    setSelectedCell(null);

    browseTablePage(connectionId, reqPayload, ac.signal)
      .then((res) => {
        browsePageCache.set(tabId, cacheKey, res);
        setPageData(res);
        setLoadingPage(false);
      })
      .catch((err: unknown) => {
        if (ac.signal.aborted) {
          return;
        }
        setPageError(err instanceof Error ? err : new Error("Failed to browse table data"));
        setLoadingPage(false);
      });

    return () => ac.abort();
  }, [
    connectionId,
    schema,
    table,
    activeView,
    tabId,
    pageSize,
    sort,
    filters,
    cursor,
    direction,
    reloadNonce,
  ]);

  const handleToggleSort = (columnName: string) => {
    setCursor("");
    setDirection("next");
    setSort((prev) => {
      const existing = prev.find((s) => s.column === columnName);
      if (!existing) {
        return [{ column: columnName, direction: "asc" }];
      }
      if (existing.direction === "asc") {
        return [{ column: columnName, direction: "desc" }];
      }
      return [];
    });
  };

  const handleApplyFilters = (next: FilterCondition[]) => {
    setCursor("");
    setDirection("next");
    setCountResult(null);
    setCountError("");
    setFilters(next);
  };

  const handleRefresh = async () => {
    if (!connectionId || !schema || !table) {
      return;
    }
    if (activeView === "structure") {
      setRefreshingMeta(true);
      try {
        const fresh = await fetchTableMetadata(connectionId, schema, table, true);
        queryClient.setQueryData(
          ["explorer", connectionId, "table-meta", schema, table],
          fresh,
        );
        announce(`Refreshed structure for ${schema}.${table}`);
      } finally {
        setRefreshingMeta(false);
      }
      return;
    }
    browsePageCache.evictTab(tabId);
    setReloadNonce((n) => n + 1);
    announce(`Refreshed rows for ${schema}.${table}`);
  };

  const handleExactCount = async () => {
    if (!connectionId || !schema || !table) {
      return;
    }
    setCounting(true);
    setCountError("");
    try {
      const res = await countTableRows(connectionId, {
        schema,
        table,
        mode: "exact",
        filters,
      });
      setCountResult(res);
      announce(
        res.count !== null
          ? `Exact row count is ${formatNumber(res.count)}`
          : "Exact row count unavailable",
      );
    } catch (err) {
      setCountError(
        err instanceof ApiClientError
          ? err.message
          : "Exact row count failed or timed out.",
      );
    } finally {
      setCounting(false);
    }
  };

  const handleCopyCell = async () => {
    if (!selectedCell || !navigator.clipboard) {
      return;
    }
    const c = selectedCell.cell;
    const text = c.is_null ? "NULL" : c.is_binary ? (c.binary_base64 ?? "") : (c.text ?? "");
    await navigator.clipboard.writeText(text);
    announce(`Copied ${selectedCell.column.name}`);
  };

  const handleCopyRowJSON = async () => {
    if (!selectedCell || !pageData || !navigator.clipboard) {
      return;
    }
    const record: Record<string, string | null> = {};
    pageData.columns.forEach((col, idx) => {
      const c = selectedCell.row.cells[idx];
      if (!c || c.is_null) {
        record[col.name] = null;
      } else if (c.is_binary) {
        record[col.name] = c.binary_base64 ?? "";
      } else {
        record[col.name] = c.text ?? "";
      }
    });
    await navigator.clipboard.writeText(JSON.stringify(record, null, 2));
    announce(`Copied row ${selectedCell.rowIndex + 1} as JSON`);
  };

  const isView = Boolean(metaQuery.data?.metadata.table.type.toUpperCase().includes("VIEW"));
  const canWrite = Boolean(activeConn?.can_write && !activeConn.read_only);
  const hasReliableKey = Boolean(
    pageData?.pagination.keyset_supported && (pageData.pagination.key_columns?.length ?? 0) > 0,
  );
  const canEditSelectedRow = Boolean(
    canWrite && !isView && hasReliableKey && selectedCell?.row.row_key,
  );

  const triggerReloadAfterMutation = (clearCursor = false) => {
    browsePageCache.evictTab(tabId);
    setSelectedCell(null);
    setCountResult(null);
    if (clearCursor) {
      setCursor("");
      setDirection("next");
    }
    setReloadNonce((n) => n + 1);
  };
  const rowHeight = density === "compact" ? 32 : 38;
  const visibleColumnCount = pageData
    ? pageData.columns.filter((c) => !hiddenColumns[c.name]).length
    : 0;

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-5"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1.5">
          <Link
            to="/connections"
            className="inline-flex items-center gap-1.5 text-xs font-medium text-accent-fg hover:underline"
          >
            <ArrowLeft className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
            <span>Back to connections</span>
          </Link>
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink [overflow-wrap:anywhere]">
              <bdi>{schema}</bdi>.<bdi>{table}</bdi>
            </h1>
            <Badge tone="neutral">
              {isView ? (
                <Eye className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              ) : (
                <Table2 className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              )}
              <span>{isView ? "View" : "Base table"}</span>
            </Badge>
            {activeConn ? (
              <Badge tone={canWrite ? "warning" : "success"}>
                {canWrite ? (
                  <ShieldAlert className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                ) : (
                  <Shield className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                )}
                <span>{canWrite ? "Write-enabled" : "Read-only"}</span>
              </Badge>
            ) : null}
            {activeConn?.is_production ? (
              <Badge tone="danger">
                <AlertTriangle className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>Production</span>
              </Badge>
            ) : null}
            {!isView && pageData && !pageData.pagination.keyset_supported ? (
              <Badge tone="neutral">Keyless table — read-only</Badge>
            ) : null}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 shrink-0">
          <div
            role="group"
            aria-label="Table view mode"
            className="inline-flex rounded-md border border-line bg-surface p-0.5"
          >
            <button
              type="button"
              aria-pressed={activeView === "data"}
              onClick={() => setSearchParams({}, { replace: true })}
              className={cn(
                "h-8 rounded px-3 text-xs font-medium cursor-pointer transition-[background-color,color] duration-150 ease-out",
                activeView === "data"
                  ? "bg-accent-tint text-accent-fg"
                  : "text-ink-secondary hover:bg-hover hover:text-ink",
              )}
            >
              Data
            </button>
            <button
              type="button"
              aria-pressed={activeView === "structure"}
              onClick={() => setSearchParams({ view: "structure" }, { replace: true })}
              className={cn(
                "h-8 rounded px-3 text-xs font-medium cursor-pointer transition-[background-color,color] duration-150 ease-out",
                activeView === "structure"
                  ? "bg-accent-tint text-accent-fg"
                  : "text-ink-secondary hover:bg-hover hover:text-ink",
              )}
            >
              Structure
            </button>
          </div>

          <Button
            variant="primary"
            size="sm"
            disabled={activeView === "data" ? loadingPage : refreshingMeta}
            onClick={() => void handleRefresh()}
          >
            <RefreshCw
              className={
                (activeView === "data" ? loadingPage : refreshingMeta)
                  ? "size-3.5 shrink-0 animate-spin"
                  : "size-3.5 shrink-0"
              }
              strokeWidth={1.5}
              aria-hidden="true"
            />
            {activeView === "data" ? "Refresh data" : "Refresh metadata"}
          </Button>
        </div>
      </div>

      {activeView === "structure" ? (
        <TableStructurePage embedded={true} />
      ) : (
        <div className="space-y-4">
          <FilterBar
            columns={pageData?.columns ?? []}
            activeFilters={filters}
            onApply={handleApplyFilters}
          />

          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 py-2">
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex items-center gap-2">
                <Label htmlFor="browse-page-size" className="text-xs text-ink-secondary">
                  Rows per page
                </Label>
                <Select
                  id="browse-page-size"
                  value={String(pageSize)}
                  onChange={(e) => {
                    setCursor("");
                    setDirection("next");
                    setPageSize(Number(e.target.value) || 100);
                  }}
                  className="h-8 w-24 text-xs font-mono tabular-nums"
                >
                  {PAGE_SIZE_OPTIONS.map((sz) => (
                    <option key={sz} value={String(sz)}>
                      {sz}
                    </option>
                  ))}
                </Select>
              </div>

              {pageData ? (
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => setColumnsDialogOpen(true)}
                >
                  <SlidersHorizontal className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  Columns ({visibleColumnCount}/{pageData.columns.length})
                </Button>
              ) : null}

              {canWrite && !isView ? (
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={!metaQuery.data}
                  onClick={() => {
                    setEditTargetRow(null);
                    setRowEditMode("insert");
                  }}
                >
                  <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  Insert row
                </Button>
              ) : null}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {countResult && countResult.count !== null ? (
                <Badge tone="success" className="font-mono tabular-nums">
                  Exact: {formatNumber(countResult.count)} rows ({countResult.duration_ms} ms)
                </Badge>
              ) : pageData?.estimated_rows !== null && pageData?.estimated_rows !== undefined ? (
                <Badge tone="info" className="font-mono tabular-nums">
                  Estimated ~{formatNumber(pageData.estimated_rows)} rows
                </Badge>
              ) : (
                <Badge tone="neutral">Estimate unavailable</Badge>
              )}

              <Button
                variant="secondary"
                size="sm"
                disabled={counting || loadingPage}
                onClick={() => void handleExactCount()}
              >
                <Hash className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                {counting ? "Counting…" : "Count exact rows"}
              </Button>
            </div>
          </div>

          {countError ? (
            <p role="alert" className="rounded-md border border-line bg-danger-bg px-3 py-2 text-xs text-danger-fg">
              {countError}
            </p>
          ) : null}

          {pageData?.pagination.warning ? (
            <div className="flex items-start gap-2 rounded-md border border-line bg-warning-bg px-3 py-2 text-xs text-warning-fg">
              <AlertTriangle className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              <span>{pageData.pagination.warning}</span>
            </div>
          ) : null}

          {pageData?.payload_truncated ? (
            <div className="flex items-start gap-2 rounded-md border border-line bg-accent-tint px-3 py-2 text-xs text-accent-fg">
              <Info className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              <span>
                Page capped at {formatBytes(pageData.payload_bytes)} to protect browser memory. Advance to the next page for remaining rows.
              </span>
            </div>
          ) : null}

          {loadingPage && !pageData ? (
            <LoadingState label={`Loading rows from ${schema}.${table}…`} />
          ) : pageError ? (
            <ErrorState
              title="Unable to load table rows"
              description={pageError.message}
              requestId={pageError instanceof ApiClientError ? pageError.requestId : undefined}
              onRetry={() => setReloadNonce((n) => n + 1)}
            />
          ) : pageData && pageData.rows.length === 0 ? (
            filters.length > 0 ? (
              <EmptyState
                icon={<Table2 className="size-4" strokeWidth={1.5} />}
                title="No rows match your filters"
                description="Adjust or clear your active filter conditions to see matching records."
                action={
                  <Button variant="secondary" size="sm" onClick={() => handleApplyFilters([])}>
                    Clear filters
                  </Button>
                }
              />
            ) : (
              <EmptyState
                icon={<Table2 className="size-4" strokeWidth={1.5} />}
                title="Table has no rows"
                description={`Query succeeded with 0 stored records in ${schema}.${table}.`}
              />
            )
          ) : pageData ? (
            <div className="space-y-3">
              {selectedCell ? (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-line bg-subtle px-3 py-1.5 text-xs">
                  <span className="font-mono text-ink-secondary tabular-nums">
                    Row {selectedCell.rowIndex + 1} · <bdi>{selectedCell.column.name}</bdi> (
                    {selectedCell.column.data_type})
                  </span>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() =>
                        setInspectTarget({
                          column: selectedCell.column,
                          preview: selectedCell.cell,
                          rowKey: selectedCell.row.row_key,
                        })
                      }
                    >
                      Inspect cell
                    </Button>
                    <Button variant="ghost" size="sm" onClick={() => void handleCopyCell()}>
                      <Copy className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                      Copy cell
                    </Button>
                    <Button variant="ghost" size="sm" onClick={() => void handleCopyRowJSON()}>
                      <Copy className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                      Copy row JSON
                    </Button>
                    {canEditSelectedRow ? (
                      <>
                        <Button
                          variant="secondary"
                          size="sm"
                          onClick={() => {
                            setEditTargetRow(selectedCell.row);
                            setRowEditMode("edit");
                          }}
                        >
                          <Pencil className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                          Edit row
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => setDeleteTargetRow(selectedCell.row)}
                        >
                          <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                          Delete row
                        </Button>
                      </>
                    ) : null}
                  </div>
                </div>
              ) : null}

              <TableDataGrid
                columns={pageData.columns}
                rows={pageData.rows}
                sort={sort}
                onToggleSort={handleToggleSort}
                hiddenColumns={hiddenColumns}
                columnWidths={columnWidths}
                onResizeColumn={(colName, width) =>
                  setColumnWidths((prev) => ({ ...prev, [colName]: width }))
                }
                rowHeight={rowHeight}
                selectedCell={selectedCell}
                onSelectCell={setSelectedCell}
                onInspectCell={(info) =>
                  setInspectTarget({
                    column: info.column,
                    preview: info.cell,
                    rowKey: info.row.row_key,
                  })
                }
                caption={`Data grid for ${schema}.${table}`}
              />

              <div className="flex flex-col gap-2 rounded-lg border border-line bg-surface px-3 py-2 text-xs sm:flex-row sm:items-center sm:justify-between">
                <div className="flex flex-wrap items-center gap-2 text-ink-secondary">
                  <Badge tone={pageData.pagination.strategy === "keyset" ? "success" : "warning"}>
                    {pageData.pagination.strategy === "keyset"
                      ? pageData.pagination.sort_indexed
                        ? "Keyset (indexed)"
                        : "Keyset (composite)"
                      : "Offset fallback"}
                  </Badge>
                  <span className="font-mono tabular-nums">
                    {formatNumber(pageData.rows.length)} rows · {formatBytes(pageData.payload_bytes)} ·{" "}
                    {pageData.duration_ms} ms
                  </span>
                  {pageData.pagination.strategy === "offset" ? (
                    <span className="font-mono text-ink-muted tabular-nums">
                      Offset {formatNumber(pageData.pagination.offset)} / max{" "}
                      {formatNumber(pageData.pagination.max_offset)}
                    </span>
                  ) : null}
                </div>

                <div className="flex items-center gap-2">
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={!pageData.pagination.has_prev || loadingPage}
                    onClick={() => {
                      if (!pageData.pagination.prev_cursor) return;
                      setDirection("prev");
                      setCursor(pageData.pagination.prev_cursor);
                    }}
                  >
                    <ChevronLeft className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    Previous
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={!pageData.pagination.has_next || loadingPage}
                    onClick={() => {
                      if (!pageData.pagination.next_cursor) return;
                      setDirection("next");
                      setCursor(pageData.pagination.next_cursor);
                    }}
                  >
                    Next
                    <ChevronRight className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  </Button>
                </div>
              </div>
            </div>
          ) : null}

          {pageData ? (
            <ColumnVisibilityDialog
              open={columnsDialogOpen}
              onClose={() => setColumnsDialogOpen(false)}
              columns={pageData.columns}
              hiddenColumns={hiddenColumns}
              onToggleColumn={(colName) =>
                setHiddenColumns((prev) => ({ ...prev, [colName]: !prev[colName] }))
              }
              onShowAll={() => setHiddenColumns({})}
              onResetWidths={() => setColumnWidths({})}
            />
          ) : null}

          <CellInspectorDialog
            open={Boolean(inspectTarget)}
            onClose={() => setInspectTarget(null)}
            connectionId={connectionId}
            schema={schema}
            table={table}
            target={inspectTarget}
          />

          <RowEditorDialog
            open={rowEditMode !== null}
            mode={rowEditMode ?? "insert"}
            connectionId={connectionId}
            schema={schema}
            table={table}
            columns={pageData?.columns ?? []}
            metaColumns={metaQuery.data?.metadata.columns ?? []}
            row={editTargetRow}
            onClose={() => {
              setRowEditMode(null);
              setEditTargetRow(null);
            }}
            onCompleted={() =>
              triggerReloadAfterMutation(rowEditMode === "insert")
            }
            onReloadRequested={() => triggerReloadAfterMutation(false)}
          />

          <RowDeleteDialog
            open={Boolean(deleteTargetRow)}
            connectionId={connectionId}
            schema={schema}
            table={table}
            columns={pageData?.columns ?? []}
            row={deleteTargetRow}
            onClose={() => setDeleteTargetRow(null)}
            onDeleted={() => triggerReloadAfterMutation(false)}
            onReloadRequested={() => triggerReloadAfterMutation(false)}
          />
        </div>
      )}
    </div>
  );
}
