import * as React from "react";
import { Filter, Plus, Trash2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import type { ColumnDescriptor, FilterCondition, FilterOperator } from "@/lib/api/client";

const OPERATORS: Array<{ value: FilterOperator; label: string; allowBinary: boolean; needsValue: boolean }> = [
  { value: "eq", label: "Equals (=)", allowBinary: true, needsValue: true },
  { value: "neq", label: "Not equal (<>)", allowBinary: true, needsValue: true },
  { value: "lt", label: "Less than (<)", allowBinary: true, needsValue: true },
  { value: "lte", label: "At most (<=)", allowBinary: true, needsValue: true },
  { value: "gt", label: "Greater than (>)", allowBinary: true, needsValue: true },
  { value: "gte", label: "At least (>=)", allowBinary: true, needsValue: true },
  { value: "contains", label: "Contains", allowBinary: false, needsValue: true },
  { value: "starts_with", label: "Starts with", allowBinary: false, needsValue: true },
  { value: "in", label: "In list (comma-separated)", allowBinary: true, needsValue: true },
  { value: "is_null", label: "Is NULL", allowBinary: true, needsValue: false },
  { value: "is_not_null", label: "Is not NULL", allowBinary: true, needsValue: false },
];

export interface DraftFilterRow {
  id: string;
  column: string;
  operator: FilterOperator;
  value: string;
}

export function FilterBar({
  columns,
  activeFilters,
  onApply,
}: {
  columns: ColumnDescriptor[];
  activeFilters: FilterCondition[];
  onApply: (next: FilterCondition[]) => void;
}) {
  const defaultColumn = columns[0]?.name ?? "";
  const [drafts, setDrafts] = React.useState<DraftFilterRow[]>(() =>
    activeFilters.map((f, idx) => ({
      id: `init-${idx}`,
      column: f.column,
      operator: f.operator,
      value: f.operator === "in" ? (f.values ?? []).join(", ") : f.value,
    })),
  );
  const [errorMsg, setErrorMsg] = React.useState<string>("");

  React.useEffect(() => {
    setDrafts(
      activeFilters.map((f, idx) => ({
        id: `sync-${idx}-${f.column}`,
        column: f.column,
        operator: f.operator,
        value: f.operator === "in" ? (f.values ?? []).join(", ") : f.value,
      })),
    );
  }, [activeFilters]);

  const colMap = React.useMemo(() => {
    const m = new Map<string, ColumnDescriptor>();
    for (const c of columns) {
      m.set(c.name, c);
    }
    return m;
  }, [columns]);

  const handleAddRow = () => {
    if (!defaultColumn || drafts.length >= 16) {
      return;
    }
    setDrafts((prev) => [
      ...prev,
      {
        id: `draft-${Date.now()}-${prev.length}`,
        column: defaultColumn,
        operator: "eq",
        value: "",
      },
    ]);
  };

  const handleRemoveRow = (id: string) => {
    setErrorMsg("");
    setDrafts((prev) => prev.filter((d) => d.id !== id));
  };

  const handleClearAll = () => {
    setErrorMsg("");
    setDrafts([]);
    onApply([]);
  };

  const handleSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setErrorMsg("");
    const out: FilterCondition[] = [];

    for (const d of drafts) {
      const colInfo = colMap.get(d.column);
      if (!colInfo) {
        setErrorMsg(`Select a valid column for each filter row.`);
        return;
      }
      const opMeta = OPERATORS.find((o) => o.value === d.operator);
      if (!opMeta) {
        setErrorMsg(`Choose a valid operator.`);
        return;
      }
      if (colInfo.is_binary && !opMeta.allowBinary) {
        setErrorMsg(`Text pattern operator cannot be applied to binary column "${colInfo.name}".`);
        return;
      }
      if (d.operator === "in") {
        const vals = d.value
          .split(",")
          .map((v) => v.trim())
          .filter(Boolean);
        if (vals.length === 0) {
          setErrorMsg(`Enter at least one value for "${colInfo.name}" IN filter.`);
          return;
        }
        out.push({ column: colInfo.name, operator: "in", value: "", values: vals });
      } else if (!opMeta.needsValue) {
        out.push({ column: colInfo.name, operator: d.operator, value: "" });
      } else {
        out.push({ column: colInfo.name, operator: d.operator, value: d.value });
      }
    }

    onApply(out);
  };

  return (
    <form onSubmit={handleSubmit} className="rounded-lg border border-line bg-surface p-3 space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 text-xs font-medium text-ink-secondary">
          <Filter className="size-3.5 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
          <span>Filter rows</span>
          {activeFilters.length > 0 ? (
            <span className="font-mono text-ink-muted tabular-nums">({activeFilters.length} active)</span>
          ) : null}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={columns.length === 0 || drafts.length >= 16}
            onClick={handleAddRow}
          >
            <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
            Add filter
          </Button>
          {(drafts.length > 0 || activeFilters.length > 0) ? (
            <>
              <Button type="button" variant="ghost" size="sm" onClick={handleClearAll}>
                <X className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                Clear filters
              </Button>
              <Button type="submit" variant="secondary" size="sm">
                Apply filters
              </Button>
            </>
          ) : null}
        </div>
      </div>

      {errorMsg ? (
        <p role="alert" className="text-xs text-danger-fg">
          {errorMsg}
        </p>
      ) : null}

      {drafts.length > 0 ? (
        <div className="space-y-2">
          {drafts.map((row, idx) => {
            const colInfo = colMap.get(row.column);
            const availableOps = OPERATORS.filter((o) => !colInfo?.is_binary || o.allowBinary);
            const opMeta = availableOps.find((o) => o.value === row.operator) ?? availableOps[0];
            const needsVal = opMeta?.needsValue ?? true;

            return (
              <div
                key={row.id}
                className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1.1fr)_minmax(0,1.1fr)_minmax(0,1.6fr)_auto] items-center"
              >
                <Select
                  aria-label={`Filter ${idx + 1} column`}
                  value={row.column}
                  onChange={(e) => {
                    const nextColName = e.target.value;
                    const nextCol = colMap.get(nextColName);
                    setDrafts((prev) =>
                      prev.map((item) => {
                        if (item.id !== row.id) return item;
                        const nextOp =
                          nextCol?.is_binary &&
                          (item.operator === "contains" || item.operator === "starts_with")
                            ? "eq"
                            : item.operator;
                        return { ...item, column: nextColName, operator: nextOp };
                      }),
                    );
                  }}
                >
                  {columns.map((c) => (
                    <option key={c.name} value={c.name}>
                      {c.name}
                    </option>
                  ))}
                </Select>

                <Select
                  aria-label={`Filter ${idx + 1} operator`}
                  value={row.operator}
                  onChange={(e) => {
                    const op = e.target.value as FilterOperator;
                    setDrafts((prev) =>
                      prev.map((item) => (item.id === row.id ? { ...item, operator: op } : item)),
                    );
                  }}
                >
                  {availableOps.map((o) => (
                    <option key={o.value} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </Select>

                {needsVal ? (
                  <Input
                    aria-label={`Filter ${idx + 1} value`}
                    type="text"
                    value={row.value}
                    placeholder={row.operator === "in" ? "e.g. paid, pending" : "Filter value…"}
                    onChange={(e) => {
                      const val = e.target.value;
                      setDrafts((prev) =>
                        prev.map((item) => (item.id === row.id ? { ...item, value: val } : item)),
                      );
                    }}
                  />
                ) : (
                  <span className="px-2 text-xs text-ink-muted">No value required</span>
                )}

                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={`Remove filter ${idx + 1}`}
                  onClick={() => handleRemoveRow(row.id)}
                >
                  <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                </Button>
              </div>
            );
          })}
        </div>
      ) : null}
    </form>
  );
}
