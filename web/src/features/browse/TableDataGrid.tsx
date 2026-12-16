import * as React from "react";
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
  type ColumnDef,
  type VisibilityState,
} from "@tanstack/react-table";
import {
  observeElementRect,
  useVirtualizer,
  type Rect,
  type VirtualItem,
  type Virtualizer,
} from "@tanstack/react-virtual";
import { ArrowDown, ArrowUp, ArrowUpDown, KeyRound } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import type {
  CellPayload,
  ColumnDescriptor,
  RowPayload,
  SortSpec,
} from "@/lib/api/client";
import { useVirtualBoxMetrics } from "@/lib/dom/virtual-layout";
import { formatBytes } from "@/lib/formatters/format";
import { cn } from "@/lib/utils";

const HEADER_HEIGHT = 38;
const DEFAULT_COL_WIDTH = 170;
const MIN_COL_WIDTH = 84;
const MAX_COL_WIDTH = 560;
const FALLBACK_VIEWPORT_RECT: Rect = { width: 1200, height: 480 };

function observeGridViewportRect(
  instance: Virtualizer<HTMLDivElement, Element>,
  cb: (rect: Rect) => void,
) {
  return observeElementRect(instance, (rect) => {
    if (rect.width === 0 && rect.height === 0) {
      cb(FALLBACK_VIEWPORT_RECT);
      return;
    }
    cb(rect);
  });
}

export interface SelectedCellInfo {
  rowIndex: number;
  column: ColumnDescriptor;
  cell: CellPayload;
  row: RowPayload;
}

function defaultColumnWidth(col: ColumnDescriptor): number {
  if (col.is_primary_key || col.is_numeric) return 140;
  if (col.data_type === "timestamp" || col.data_type === "datetime") return 190;
  if (col.data_type === "json" || col.data_type.includes("text")) return 240;
  return DEFAULT_COL_WIDTH;
}

function renderCellPreview(cell: CellPayload) {
  if (cell.is_null) {
    return (
      <Badge tone="neutral" className="font-mono text-[0.6875rem]">
        NULL
      </Badge>
    );
  }
  if (cell.is_binary) {
    return (
      <Badge tone="warning" className="font-mono text-[0.6875rem]">
        Binary · {formatBytes(cell.byte_length)}
      </Badge>
    );
  }
  const txt = cell.text ?? "";
  if (txt === "") {
    return <span className="font-mono text-xs italic text-ink-muted">(empty)</span>;
  }
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <span className="truncate font-mono text-xs tabular-nums text-ink">
        <bdi>{txt}</bdi>
      </span>
      {cell.truncated ? (
        <Badge tone="info" className="shrink-0 text-[0.6875rem]">
          Truncated
        </Badge>
      ) : null}
    </span>
  );
}

function VirtualHeaderRow({
  totalWidth,
  leftPad,
  rightPad,
  children,
}: {
  totalWidth: number;
  leftPad: number;
  rightPad: number;
  children: React.ReactNode;
}) {
  const rowRef = React.useRef<HTMLDivElement | null>(null);
  const leftRef = React.useRef<HTMLDivElement | null>(null);
  const rightRef = React.useRef<HTMLDivElement | null>(null);

  useVirtualBoxMetrics(rowRef, { width: `${totalWidth}px`, height: `${HEADER_HEIGHT}px` });
  useVirtualBoxMetrics(leftRef, { width: `${leftPad}px` });
  useVirtualBoxMetrics(rightRef, { width: `${rightPad}px` });

  return (
    <div
      ref={rowRef}
      role="row"
      className="sticky top-0 z-20 flex border-b border-line bg-subtle text-xs font-medium text-ink-secondary"
    >
      <div ref={leftRef} className="shrink-0" aria-hidden="true" />
      {children}
      <div ref={rightRef} className="shrink-0" aria-hidden="true" />
    </div>
  );
}

function VirtualHeaderCell({
  width,
  col,
  sortDir,
  onToggleSort,
  onResizeDelta,
  children,
}: {
  width: number;
  col: ColumnDescriptor;
  sortDir?: "asc" | "desc";
  onToggleSort: () => void;
  onResizeDelta: (nextWidth: number) => void;
  children: React.ReactNode;
}) {
  const cellRef = React.useRef<HTMLDivElement | null>(null);
  useVirtualBoxMetrics(cellRef, { width: `${width}px`, height: `${HEADER_HEIGHT}px` });

  const startResize = (event: React.PointerEvent<HTMLButtonElement>) => {
    event.preventDefault();
    event.stopPropagation();
    const startX = event.clientX;
    const startWidth = width;

    const onMove = (ev: PointerEvent) => {
      const clamped = Math.max(MIN_COL_WIDTH, Math.min(MAX_COL_WIDTH, startWidth + (ev.clientX - startX)));
      onResizeDelta(clamped);
    };
    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
  };

  return (
    <div
      ref={cellRef}
      role="columnheader"
      aria-sort={sortDir === "asc" ? "ascending" : sortDir === "desc" ? "descending" : "none"}
      className="relative flex shrink-0 items-center border-e border-line px-2.5 select-none"
    >
      <button
        type="button"
        onClick={onToggleSort}
        className="flex min-w-0 flex-1 items-center gap-1.5 py-1 text-start text-xs font-semibold text-ink hover:text-accent-fg cursor-pointer"
        aria-label={`Sort by ${col.name}`}
      >
        {children}
      </button>
      <button
        type="button"
        aria-label={`Resize ${col.name} column`}
        onPointerDown={startResize}
        onKeyDown={(e) => {
          if (e.key === "ArrowLeft") {
            e.preventDefault();
            onResizeDelta(Math.max(MIN_COL_WIDTH, width - 16));
          } else if (e.key === "ArrowRight") {
            e.preventDefault();
            onResizeDelta(Math.min(MAX_COL_WIDTH, width + 16));
          }
        }}
        className="ms-1 h-5 w-2 shrink-0 cursor-col-resize rounded-sm hover:bg-accent-tint focus-visible:bg-accent-tint"
      />
    </div>
  );
}

function VirtualGridRow({
  topOffset,
  height,
  totalWidth,
  leftPad,
  rightPad,
  children,
}: {
  topOffset: number;
  height: number;
  totalWidth: number;
  leftPad: number;
  rightPad: number;
  children: React.ReactNode;
}) {
  const rowRef = React.useRef<HTMLDivElement | null>(null);
  const leftRef = React.useRef<HTMLDivElement | null>(null);
  const rightRef = React.useRef<HTMLDivElement | null>(null);

  useVirtualBoxMetrics(rowRef, {
    width: `${totalWidth}px`,
    height: `${height}px`,
    transform: `translate3d(0, ${topOffset}px, 0)`,
  });
  useVirtualBoxMetrics(leftRef, { width: `${leftPad}px` });
  useVirtualBoxMetrics(rightRef, { width: `${rightPad}px` });

  return (
    <div
      ref={rowRef}
      role="row"
      className="absolute top-0 start-0 flex items-stretch border-b border-line bg-surface hover:bg-hover transition-[background-color] duration-150 ease-out"
    >
      <div ref={leftRef} className="shrink-0" aria-hidden="true" />
      {children}
      <div ref={rightRef} className="shrink-0" aria-hidden="true" />
    </div>
  );
}

function VirtualGridCell({
  width,
  height,
  selected,
  onClick,
  ariaLabel,
  children,
}: {
  width: number;
  height: number;
  selected: boolean;
  onClick: () => void;
  ariaLabel: string;
  children: React.ReactNode;
}) {
  const cellRef = React.useRef<HTMLDivElement | null>(null);
  useVirtualBoxMetrics(cellRef, { width: `${width}px`, height: `${height}px` });

  return (
    <div ref={cellRef} role="gridcell" className="flex shrink-0 border-e border-line">
      <button
        type="button"
        onClick={onClick}
        aria-label={ariaLabel}
        aria-pressed={selected}
        className={cn(
          "flex h-full w-full min-w-0 items-center px-2.5 text-start cursor-pointer transition-[background-color] duration-150 ease-out",
          selected ? "bg-accent-tint ring-1 ring-inset ring-accent" : "hover:bg-hover",
        )}
      >
        {children}
      </button>
    </div>
  );
}

export function TableDataGrid({
  columns,
  rows,
  sort,
  onToggleSort,
  hiddenColumns,
  columnWidths,
  onResizeColumn,
  rowHeight,
  selectedCell,
  onSelectCell,
  onInspectCell,
  caption,
}: {
  columns: ColumnDescriptor[];
  rows: RowPayload[];
  sort: SortSpec[];
  onToggleSort: (columnName: string) => void;
  hiddenColumns: Record<string, boolean>;
  columnWidths: Record<string, number>;
  onResizeColumn: (colName: string, width: number) => void;
  rowHeight: number;
  selectedCell: SelectedCellInfo | null;
  onSelectCell: (info: SelectedCellInfo) => void;
  onInspectCell: (info: SelectedCellInfo) => void;
  caption: string;
}) {
  const scrollRef = React.useRef<HTMLDivElement | null>(null);
  const canvasRef = React.useRef<HTMLDivElement | null>(null);

  const columnVisibility = React.useMemo<VisibilityState>(() => {
    const vis: VisibilityState = {};
    for (const c of columns) {
      vis[c.name] = !hiddenColumns[c.name];
    }
    return vis;
  }, [columns, hiddenColumns]);

  const sortLookup = React.useMemo(() => {
    const m = new Map<string, "asc" | "desc">();
    for (const s of sort) {
      m.set(s.column, s.direction);
    }
    return m;
  }, [sort]);

  const tableCols = React.useMemo<Array<ColumnDef<RowPayload>>>(
    () =>
      columns.map((col, idx) => ({
        id: col.name,
        accessorFn: (row) => row.cells[idx],
        header: () => {
          const dir = sortLookup.get(col.name);
          return (
            <>
              {col.is_primary_key ? (
                <KeyRound className="size-3 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
              ) : null}
              <span className="truncate font-mono">
                <bdi>{col.name}</bdi>
              </span>
              {dir === "asc" ? (
                <ArrowUp className="ms-auto size-3 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
              ) : dir === "desc" ? (
                <ArrowDown className="ms-auto size-3 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
              ) : (
                <ArrowUpDown className="ms-auto size-3 shrink-0 text-ink-muted" strokeWidth={1.5} aria-hidden="true" />
              )}
            </>
          );
        },
        cell: (info) => {
          const cellPayload = info.getValue() as CellPayload | undefined;
          return cellPayload ? renderCellPreview(cellPayload) : null;
        },
        meta: { descriptor: col, colIndex: idx },
      })),
    [columns, sortLookup],
  );

  const table = useReactTable({
    data: rows,
    columns: tableCols,
    state: { columnVisibility },
    getCoreRowModel: getCoreRowModel(),
    manualSorting: true,
  });

  const visibleLeafCols = table.getVisibleLeafColumns();
  const tableRows = table.getRowModel().rows;

  const colWidthList = React.useMemo(
    () =>
      visibleLeafCols.map((vc) => {
        const meta = vc.columnDef.meta as { descriptor: ColumnDescriptor } | undefined;
        const desc = meta?.descriptor;
        return columnWidths[vc.id] ?? (desc ? defaultColumnWidth(desc) : DEFAULT_COL_WIDTH);
      }),
    [visibleLeafCols, columnWidths],
  );

  const totalWidth = React.useMemo(
    () => colWidthList.reduce((acc, w) => acc + w, 0),
    [colWidthList],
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
    count: visibleLeafCols.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => colWidthList[index] ?? DEFAULT_COL_WIDTH,
    overscan: 3,
    initialRect: FALLBACK_VIEWPORT_RECT,
    observeElementRect: observeGridViewportRect,
  });

  React.useEffect(() => {
    colVirtualizer.measure();
  }, [colWidthList, colVirtualizer]);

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

  return (
    <div
      ref={scrollRef}
      tabIndex={0}
      role="grid"
      aria-label={caption}
      aria-rowcount={tableRows.length + 1}
      aria-colcount={visibleLeafCols.length}
      className="relative h-[28rem] min-h-[16rem] max-h-[65dvh] w-full max-w-full overflow-auto rounded-lg border border-line bg-surface overscroll-contain-panel focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
    >
      <div ref={canvasRef} className="relative">
        {headerGroup ? (
          <VirtualHeaderRow totalWidth={totalWidth} leftPad={leftPad} rightPad={rightPad}>
            {vCols.map((vCol) => {
              const leaf = visibleLeafCols[vCol.index];
              const header = headerGroup.headers.find((h) => h.column.id === leaf?.id);
              const meta = leaf?.columnDef.meta as { descriptor: ColumnDescriptor } | undefined;
              if (!leaf || !header || !meta) {
                return null;
              }
              const w = colWidthList[vCol.index] ?? DEFAULT_COL_WIDTH;
              return (
                <VirtualHeaderCell
                  key={leaf.id}
                  width={w}
                  col={meta.descriptor}
                  sortDir={sortLookup.get(meta.descriptor.name)}
                  onToggleSort={() => onToggleSort(meta.descriptor.name)}
                  onResizeDelta={(nextW) => onResizeColumn(meta.descriptor.name, nextW)}
                >
                  {flexRender(header.column.columnDef.header, header.getContext())}
                </VirtualHeaderCell>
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
                  | { descriptor: ColumnDescriptor; colIndex: number }
                  | undefined;
                if (!cellModel || !meta) {
                  return null;
                }
                const cellPayload = rawRow.cells[meta.colIndex];
                if (!cellPayload) {
                  return null;
                }
                const w = colWidthList[vCol.index] ?? DEFAULT_COL_WIDTH;
                const isSelected =
                  selectedCell?.rowIndex === vRow.index &&
                  selectedCell.column.name === meta.descriptor.name;
                const info: SelectedCellInfo = {
                  rowIndex: vRow.index,
                  column: meta.descriptor,
                  cell: cellPayload,
                  row: rawRow,
                };
                return (
                  <VirtualGridCell
                    key={cellModel.id}
                    width={w}
                    height={rowHeight}
                    selected={isSelected}
                    ariaLabel={`${meta.descriptor.name} row ${vRow.index + 1}`}
                    onClick={() => {
                      onSelectCell(info);
                      if (cellPayload.truncated || cellPayload.is_binary) {
                        onInspectCell(info);
                      }
                    }}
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
  );
}
