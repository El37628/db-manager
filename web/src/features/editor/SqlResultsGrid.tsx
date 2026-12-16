import * as React from "react";
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
  type ColumnDef,
} from "@tanstack/react-table";
import { useVirtualizer, type VirtualItem } from "@tanstack/react-virtual";
import { Copy } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import {
  CellPreview,
  VirtualGridCell,
  VirtualGridRow,
  VirtualHeaderRow,
} from "@/features/browse/grid-primitives";
import type { CellPayload, SqlColumnMeta } from "@/lib/api/client";
import {
  FALLBACK_VIEWPORT_RECT,
  observeGridViewportRect,
  useVirtualBoxMetrics,
} from "@/lib/dom/virtual-layout";
import { formatBytes } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

const HEADER_HEIGHT = 38;
const DEFAULT_COL_WIDTH = 175;

function defaultSqlColWidth(col: SqlColumnMeta): number {
  if (col.is_numeric) return 135;
  const dt = col.database_type.toLowerCase();
  if (dt.includes("date") || dt.includes("time")) return 195;
  if (dt.includes("json") || dt.includes("text")) return 235;
  return DEFAULT_COL_WIDTH;
}

function SqlResultHeaderCell({
  width,
  children,
}: {
  width: number;
  children: React.ReactNode;
}) {
  const cellRef = React.useRef<HTMLDivElement | null>(null);
  useVirtualBoxMetrics(cellRef, { width: `${width}px`, height: `${HEADER_HEIGHT}px` });
  return (
    <div
      ref={cellRef}
      role="columnheader"
      className="flex shrink-0 items-center gap-1.5 border-e border-line px-2.5 text-xs font-semibold text-ink select-none"
    >
      {children}
    </div>
  );
}

export function SqlResultsGrid({
  columns,
  rows,
  rowHeight,
  caption,
}: {
  columns: SqlColumnMeta[];
  rows: CellPayload[][];
  rowHeight: number;
  caption: string;
}) {
  const announce = useWorkspaceStore((s) => s.announce);
  const scrollRef = React.useRef<HTMLDivElement | null>(null);
  const canvasRef = React.useRef<HTMLDivElement | null>(null);

  const [selectedCell, setSelectedCell] = React.useState<{
    rowIndex: number;
    col: SqlColumnMeta;
    cell: CellPayload;
    row: CellPayload[];
  } | null>(null);
  const [inspectOpen, setInspectOpen] = React.useState(false);

  // Key columns strictly by ordinal (`col_<ordinal>`) so duplicate column names never collide.
  const tableCols = React.useMemo<Array<ColumnDef<CellPayload[]>>>(
    () =>
      columns.map((col, idx) => ({
        id: `col_${col.ordinal}_${idx}`,
        accessorFn: (row) => row[idx],
        header: () => (
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="truncate font-mono">
              <bdi>{col.name || `col_${col.ordinal}`}</bdi>
            </span>
            {col.database_type ? (
              <span className="shrink-0 font-mono text-[0.6875rem] font-normal text-ink-muted">
                {col.database_type.toLowerCase()}
              </span>
            ) : null}
          </span>
        ),
        cell: (info) => {
          const val = info.getValue() as CellPayload | undefined;
          return val ? <CellPreview cell={val} /> : null;
        },
        meta: { col, colIndex: idx },
      })),
    [columns],
  );

  const table = useReactTable({
    data: rows,
    columns: tableCols,
    getCoreRowModel: getCoreRowModel(),
  });

  const visibleCols = table.getVisibleLeafColumns();
  const tableRows = table.getRowModel().rows;
  const colWidths = React.useMemo(
    () =>
      visibleCols.map((vc) => {
        const meta = vc.columnDef.meta as { col: SqlColumnMeta } | undefined;
        return meta?.col ? defaultSqlColWidth(meta.col) : DEFAULT_COL_WIDTH;
      }),
    [visibleCols],
  );
  const totalWidth = React.useMemo(
    () => colWidths.reduce((acc, w) => acc + w, 0),
    [colWidths],
  );

  const rowVirtualizer = useVirtualizer({
    count: tableRows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowHeight,
    overscan: 6,
    initialRect: FALLBACK_VIEWPORT_RECT,
    observeElementRect: observeGridViewportRect,
  });

  const colVirtualizer = useVirtualizer({
    horizontal: true,
    count: visibleCols.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (i) => colWidths[i] ?? DEFAULT_COL_WIDTH,
    overscan: 3,
    initialRect: FALLBACK_VIEWPORT_RECT,
    observeElementRect: observeGridViewportRect,
  });

  React.useEffect(() => {
    colVirtualizer.measure();
  }, [colWidths, colVirtualizer]);

  const vRows = rowVirtualizer.getVirtualItems();
  const vCols: VirtualItem[] = colVirtualizer.getVirtualItems();
  const leftPad = vCols.length > 0 ? vCols[0]!.start : 0;
  const rightPad =
    vCols.length > 0 ? Math.max(0, totalWidth - vCols[vCols.length - 1]!.end) : 0;
  const totalHeight = HEADER_HEIGHT + rowVirtualizer.getTotalSize();

  useVirtualBoxMetrics(canvasRef, {
    width: `${Math.max(totalWidth, 280)}px`,
    height: `${totalHeight}px`,
  });

  const headerGroup = table.getHeaderGroups()[0];

  const handleCopyCell = async () => {
    if (!selectedCell || !navigator.clipboard) return;
    const c = selectedCell.cell;
    const txt = c.is_null ? "NULL" : c.is_binary ? (c.binary_base64 ?? "") : (c.text ?? "");
    await navigator.clipboard.writeText(txt);
    announce(`Copied ${selectedCell.col.name}`);
  };

  return (
    <div className="space-y-2.5">
      {selectedCell ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-line bg-subtle px-3 py-1.5 text-xs">
          <span className="font-mono text-ink-secondary tabular-nums">
            Row {selectedCell.rowIndex + 1} · Col {selectedCell.col.ordinal + 1} (
            <bdi>{selectedCell.col.name}</bdi>)
          </span>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="ghost" size="sm" onClick={() => setInspectOpen(true)}>
              Inspect preview
            </Button>
            <Button variant="ghost" size="sm" onClick={() => void handleCopyCell()}>
              <Copy className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              Copy cell
            </Button>
          </div>
        </div>
      ) : null}

      <div
        ref={scrollRef}
        tabIndex={0}
        role="grid"
        aria-label={caption}
        aria-rowcount={tableRows.length + 1}
        aria-colcount={visibleCols.length}
        className="relative h-[24rem] min-h-[14rem] max-h-[60dvh] w-full max-w-full overflow-auto rounded-lg border border-line bg-surface overscroll-contain-panel focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <div ref={canvasRef} className="relative">
          {headerGroup ? (
            <VirtualHeaderRow
              headerHeight={HEADER_HEIGHT}
              totalWidth={totalWidth}
              leftPad={leftPad}
              rightPad={rightPad}
            >
              {vCols.map((vCol) => {
                const leaf = visibleCols[vCol.index];
                const header = headerGroup.headers.find((h) => h.column.id === leaf?.id);
                if (!leaf || !header) {
                  return null;
                }
                return (
                  <SqlResultHeaderCell
                    key={leaf.id}
                    width={colWidths[vCol.index] ?? DEFAULT_COL_WIDTH}
                  >
                    {flexRender(header.column.columnDef.header, header.getContext())}
                  </SqlResultHeaderCell>
                );
              })}
            </VirtualHeaderRow>
          ) : null}

          {vRows.map((vRow) => {
            const rowModel = tableRows[vRow.index];
            if (!rowModel) {
              return null;
            }
            const rawRow = rowModel.original;
            const rowCells = rowModel.getVisibleCells();
            return (
              <VirtualGridRow
                key={rowModel.id}
                topOffset={HEADER_HEIGHT + vRow.start}
                height={rowHeight}
                totalWidth={totalWidth}
                leftPad={leftPad}
                rightPad={rightPad}
              >
                {vCols.map((vCol) => {
                  const cellModel = rowCells[vCol.index];
                  const meta = cellModel?.column.columnDef.meta as
                    | { col: SqlColumnMeta; colIndex: number }
                    | undefined;
                  if (!cellModel || !meta) {
                    return null;
                  }
                  const cellPayload = rawRow[meta.colIndex];
                  if (!cellPayload) {
                    return null;
                  }
                  const isSelected =
                    selectedCell?.rowIndex === vRow.index &&
                    selectedCell.col.ordinal === meta.col.ordinal;
                  return (
                    <VirtualGridCell
                      key={cellModel.id}
                      width={colWidths[vCol.index] ?? DEFAULT_COL_WIDTH}
                      height={rowHeight}
                      selected={isSelected}
                      ariaLabel={`${meta.col.name} (${meta.col.ordinal + 1}) row ${vRow.index + 1}`}
                      onClick={() =>
                        setSelectedCell({
                          rowIndex: vRow.index,
                          col: meta.col,
                          cell: cellPayload,
                          row: rawRow,
                        })
                      }
                    >
                      {flexRender(cellModel.column.columnDef.cell, cellModel.getContext())}
                    </VirtualGridCell>
                  );
                })}
              </VirtualGridRow>
            );
          })}
        </div>
      </div>

      <ModalDialog
        open={inspectOpen && Boolean(selectedCell)}
        onClose={() => setInspectOpen(false)}
        title={selectedCell ? `Result cell — ${selectedCell.col.name}` : "Result cell"}
        description={
          selectedCell
            ? `${selectedCell.col.database_type || "unknown"} · Column ${selectedCell.col.ordinal + 1} · ${formatBytes(selectedCell.cell.byte_length)}`
            : undefined
        }
        size="lg"
      >
        {selectedCell ? (
          <div className="space-y-3">
            {selectedCell.cell.truncated ? (
              <p className="text-xs text-ink-secondary">
                Preview capped at {formatBytes(selectedCell.cell.text?.length ?? selectedCell.cell.byte_length)} during streaming to bound browser memory.
              </p>
            ) : null}
            <pre className="max-h-72 overflow-auto rounded-md border border-line bg-subtle p-3 font-mono text-xs leading-[1.5] text-ink whitespace-pre-wrap [overflow-wrap:anywhere]">
              {selectedCell.cell.is_null
                ? "NULL"
                : selectedCell.cell.is_binary
                  ? selectedCell.cell.binary_base64 ?? ""
                  : selectedCell.cell.text ?? ""}
            </pre>
            <div className="flex justify-end gap-2">
              <Button variant="secondary" onClick={() => setInspectOpen(false)}>
                Close
              </Button>
            </div>
          </div>
        ) : null}
      </ModalDialog>
    </div>
  );
}
