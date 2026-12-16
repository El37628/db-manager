import * as React from "react";
import { RotateCcw, Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import type { ColumnDescriptor } from "@/lib/api/client";

export function ColumnVisibilityDialog({
  open,
  onClose,
  columns,
  hiddenColumns,
  onToggleColumn,
  onShowAll,
  onResetWidths,
}: {
  open: boolean;
  onClose: () => void;
  columns: ColumnDescriptor[];
  hiddenColumns: Record<string, boolean>;
  onToggleColumn: (colName: string) => void;
  onShowAll: () => void;
  onResetWidths: () => void;
}) {
  const [search, setSearch] = React.useState("");

  React.useEffect(() => {
    if (open) {
      setSearch("");
    }
  }, [open]);

  const visibleCount = columns.filter((c) => !hiddenColumns[c.name]).length;
  const filtered = columns.filter((c) =>
    search.trim() ? c.name.toLowerCase().includes(search.trim().toLowerCase()) : true,
  );

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title="Column visibility & layout"
      description="Choose which columns render in the grid or reset resized column widths."
      size="md"
    >
      <div className="space-y-4">
        <div className="relative flex items-center">
          <Search
            className="pointer-events-none absolute start-2.5 size-3.5 shrink-0 text-ink-muted"
            strokeWidth={1.5}
            aria-hidden="true"
          />
          <Input
            aria-label="Filter columns"
            type="search"
            value={search}
            placeholder="Filter columns by name…"
            className="ps-8"
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-secondary">
          <span className="font-mono tabular-nums">
            Showing {visibleCount} of {columns.length} columns
          </span>
          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" onClick={onShowAll}>
              Show all
            </Button>
            <Button variant="ghost" size="sm" onClick={onResetWidths}>
              <RotateCcw className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              Reset widths
            </Button>
          </div>
        </div>

        <ul className="max-h-64 space-y-1 overflow-y-auto rounded-md border border-line bg-subtle p-2 overscroll-contain-panel">
          {filtered.map((col) => {
            const visible = !hiddenColumns[col.name];
            const disableUncheck = visible && visibleCount <= 1;
            return (
              <li key={col.name}>
                <label className="flex items-center justify-between gap-2 rounded-md px-2 py-1.5 text-sm text-ink hover:bg-hover cursor-pointer">
                  <span className="flex min-w-0 items-center gap-2">
                    <input
                      type="checkbox"
                      checked={visible}
                      disabled={disableUncheck}
                      onChange={() => onToggleColumn(col.name)}
                      className="accent-accent"
                    />
                    <span className="truncate font-mono text-xs">
                      <bdi>{col.name}</bdi>
                    </span>
                  </span>
                  <span className="shrink-0 font-mono text-[0.6875rem] text-ink-muted">
                    {col.data_type}
                  </span>
                </label>
              </li>
            );
          })}
          {filtered.length === 0 ? (
            <li className="px-2 py-3 text-center text-xs text-ink-muted">
              No columns match your filter.
            </li>
          ) : null}
        </ul>

        <div className="flex justify-end">
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        </div>
      </div>
    </ModalDialog>
  );
}
