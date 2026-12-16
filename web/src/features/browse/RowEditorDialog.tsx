import * as React from "react";
import { AlertCircle, Eye, Lock, RefreshCw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import {
  ApiClientError,
  fetchBrowseCell,
  insertTableRow,
  previewRowMutation,
  updateTableRow,
  type CellInputPayload,
  type CellPayload,
  type ColumnDescriptor,
  type ColumnInfo,
  type RowMutationPreviewResponse,
  type RowPayload,
} from "@/lib/api/client";
import { formatBytes } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

interface EditableField {
  name: string;
  dataType: string;
  columnType: string;
  nullable: boolean;
  isBinary: boolean;
  isPrimaryKey: boolean;
  isAutoIncrement: boolean;
  isGenerated: boolean;
  mode: "value" | "null" | "default";
  value: string;
  encoding: "text" | "base64";
  truncatedLocked: boolean;
  byteLength: number;
  dirty: boolean;
  originalInput?: CellInputPayload;
}

function toIdentityInputs(
  rowKey: Record<string, string>,
  cols: ColumnDescriptor[],
): Record<string, CellInputPayload> {
  const byName = new Map(cols.map((c) => [c.name, c]));
  const out: Record<string, CellInputPayload> = {};
  for (const [k, v] of Object.entries(rowKey)) {
    const col = byName.get(k);
    out[k] = {
      mode: "value",
      value: v,
      encoding: col?.is_binary ? "base64" : "text",
    };
  }
  return out;
}

function isComputedGeneratedExtra(extra?: string): boolean {
  if (!extra) {
    return false;
  }
  // Strip MySQL 8+ expression-default marker so DEFAULT CURRENT_TIMESTAMP columns stay editable.
  const cleaned = extra.toUpperCase().replaceAll("DEFAULT_GENERATED", "");
  return cleaned.includes("GENERATED");
}

function buildFieldsForInsert(
  columns: ColumnInfo[],
  descriptors: ColumnDescriptor[],
): EditableField[] {
  const pkSet = new Set(descriptors.filter((d) => d.is_primary_key).map((d) => d.name));
  const binSet = new Set(descriptors.filter((d) => d.is_binary).map((d) => d.name));
  return columns
    .filter((c) => !isComputedGeneratedExtra(c.extra))
    .map((c) => {
      const autoInc = c.extra.toLowerCase().includes("auto_increment");
      let mode: "value" | "null" | "default" = "value";
      let value = c.default_value ?? "";
      if (autoInc || c.default_value !== null) {
        mode = "default";
        value = "";
      } else if (c.nullable) {
        mode = "null";
        value = "";
      }
      return {
        name: c.name,
        dataType: c.data_type,
        columnType: c.column_type,
        nullable: c.nullable,
        isBinary: binSet.has(c.name),
        isPrimaryKey: pkSet.has(c.name) || c.key === "PRI",
        isAutoIncrement: autoInc,
        isGenerated: false,
        mode,
        value,
        encoding: binSet.has(c.name) ? "base64" : "text",
        truncatedLocked: false,
        byteLength: 0,
        dirty: true,
      };
    });
}

function buildFieldsForEdit(
  columns: ColumnDescriptor[],
  metaCols: ColumnInfo[],
  row: RowPayload,
): EditableField[] {
  const metaMap = new Map(metaCols.map((m) => [m.name, m]));
  return columns.map((col, idx) => {
    const cell: CellPayload = row.cells[idx] ?? {
      is_null: true,
      is_binary: col.is_binary,
      truncated: false,
      byte_length: 0,
    };
    const meta = metaMap.get(col.name);
    const isGen = isComputedGeneratedExtra(meta?.extra);
    const autoInc = Boolean(meta?.extra.toLowerCase().includes("auto_increment"));

    const originalInput: CellInputPayload | undefined = cell.truncated
      ? undefined
      : cell.is_null
        ? { mode: "null", value: "", encoding: col.is_binary ? "base64" : "text" }
        : {
            mode: "value",
            value: col.is_binary ? (cell.binary_base64 ?? "") : (cell.text ?? ""),
            encoding: col.is_binary ? "base64" : "text",
          };

    return {
      name: col.name,
      dataType: col.data_type,
      columnType: col.column_type,
      nullable: col.nullable,
      isBinary: col.is_binary,
      isPrimaryKey: col.is_primary_key,
      isAutoIncrement: autoInc,
      isGenerated: isGen,
      mode: cell.is_null ? "null" : "value",
      value: cell.is_null
        ? ""
        : col.is_binary
          ? (cell.binary_base64 ?? "")
          : (cell.text ?? ""),
      encoding: col.is_binary ? "base64" : "text",
      truncatedLocked: cell.truncated,
      byteLength: cell.byte_length,
      dirty: false,
      originalInput,
    };
  });
}

export function RowEditorDialog({
  open,
  mode,
  connectionId,
  schema,
  table,
  columns,
  metaColumns,
  row,
  onClose,
  onCompleted,
  onReloadRequested,
}: {
  open: boolean;
  mode: "insert" | "edit";
  connectionId: string;
  schema: string;
  table: string;
  columns: ColumnDescriptor[];
  metaColumns: ColumnInfo[];
  row: RowPayload | null;
  onClose: () => void;
  onCompleted: () => void;
  onReloadRequested: () => void;
}) {
  const announce = useWorkspaceStore((s) => s.announce);
  const [fields, setFields] = React.useState<EditableField[]>([]);
  const [preview, setPreview] = React.useState<RowMutationPreviewResponse | null>(null);
  const [loadingPreview, setLoadingPreview] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [loadingColName, setLoadingColName] = React.useState<string | null>(null);
  const [error, setError] = React.useState("");
  const [conflictCols, setConflictCols] = React.useState<string[]>([]);

  React.useEffect(() => {
    if (!open) {
      return;
    }
    setPreview(null);
    setError("");
    setConflictCols([]);
    if (mode === "edit" && row) {
      setFields(buildFieldsForEdit(columns, metaColumns, row));
    } else {
      setFields(buildFieldsForInsert(metaColumns, columns));
    }
  }, [open, mode, row, columns, metaColumns]);

  const updateField = (name: string, patch: Partial<EditableField>) => {
    setPreview(null);
    setError("");
    setConflictCols([]);
    setFields((prev) =>
      prev.map((f) => (f.name === name ? { ...f, ...patch, dirty: true } : f)),
    );
  };

  const handleLoadFullCell = async (colName: string) => {
    if (!row?.row_key) {
      return;
    }
    setLoadingColName(colName);
    setError("");
    try {
      const res = await fetchBrowseCell(connectionId, {
        schema,
        table,
        column: colName,
        row_key: row.row_key,
      });
      const fullInput: CellInputPayload = res.cell.is_null
        ? { mode: "null", value: "", encoding: res.cell.is_binary ? "base64" : "text" }
        : {
            mode: "value",
            value: res.cell.is_binary ? (res.cell.binary_base64 ?? "") : (res.cell.text ?? ""),
            encoding: res.cell.is_binary ? "base64" : "text",
          };
      setFields((prev) =>
        prev.map((f) =>
          f.name === colName
            ? {
                ...f,
                mode: fullInput.mode,
                value: fullInput.value,
                truncatedLocked: false,
                dirty: false,
                originalInput: fullInput,
              }
            : f,
        ),
      );
      announce(`Loaded full value for ${colName}`);
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : `Unable to load full value for ${colName}.`,
      );
    } finally {
      setLoadingColName(null);
    }
  };

  const buildPayloads = () => {
    const values: Record<string, CellInputPayload> = {};
    const originalValues: Record<string, CellInputPayload> = {};
    for (const f of fields) {
      if (f.isGenerated || f.truncatedLocked) {
        continue;
      }
      if (f.originalInput) {
        originalValues[f.name] = f.originalInput;
      }
      if (mode === "insert" || f.dirty) {
        values[f.name] = {
          mode: f.mode,
          value: f.mode === "value" ? f.value : "",
          encoding: f.encoding,
        };
      }
    }
    const identity = row?.row_key ? toIdentityInputs(row.row_key, columns) : {};
    return { values, originalValues, identity };
  };

  const handlePreview = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const { values, originalValues, identity } = buildPayloads();
    if (Object.keys(values).length === 0) {
      setError(
        mode === "edit"
          ? "Modify at least one column value before previewing an update."
          : "Specify values or defaults for the new row.",
      );
      return;
    }
    setLoadingPreview(true);
    setError("");
    setConflictCols([]);
    try {
      const res = await previewRowMutation(connectionId, {
        schema,
        table,
        operation: mode === "insert" ? "insert" : "update",
        values,
        identity: mode === "edit" ? identity : undefined,
        original_values: mode === "edit" ? originalValues : undefined,
      });
      setPreview(res);
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "Unable to validate mutation preview.",
      );
    } finally {
      setLoadingPreview(false);
    }
  };

  const handleApply = async () => {
    const { values, originalValues, identity } = buildPayloads();
    setSaving(true);
    setError("");
    setConflictCols([]);
    try {
      if (mode === "insert") {
        await insertTableRow(connectionId, { schema, table, values });
        announce(`Inserted row into ${schema}.${table}`);
      } else {
        await updateTableRow(connectionId, {
          schema,
          table,
          identity,
          original_values: originalValues,
          values,
        });
        announce(`Updated row in ${schema}.${table}`);
      }
      onCompleted();
      onClose();
    } catch (err) {
      if (err instanceof ApiClientError) {
        setError(err.message);
        if (err.conflictColumns) {
          setConflictCols(err.conflictColumns);
        }
      } else {
        setError("Mutation failed before commit confirmation.");
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={mode === "insert" ? `Insert row — ${schema}.${table}` : `Edit row — ${schema}.${table}`}
      description={
        mode === "insert"
          ? "Explicitly choose Value, NULL, or DEFAULT per column. SQL previews execute via parameterized statements on the write connection."
          : "Updates verify loaded original column values under FOR UPDATE and never overwrite concurrent modifications silently."
      }
      size="lg"
    >
      <form onSubmit={(e) => void handlePreview(e)} noValidate className="space-y-4">
        {error ? (
          <div
            role="alert"
            className="rounded-md border border-line bg-danger-bg p-3 text-danger-fg space-y-2"
          >
            <div className="flex items-start gap-2 text-xs font-medium">
              <AlertCircle className="mt-0.5 size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              <div className="min-w-0 space-y-1">
                <p>{error}</p>
                {conflictCols.length > 0 ? (
                  <p className="font-mono">
                    Conflicting columns: {conflictCols.join(", ")}
                  </p>
                ) : null}
              </div>
            </div>
            {conflictCols.length > 0 || error.toLowerCase().includes("conflict") || error.toLowerCase().includes("reload") ? (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => {
                  onReloadRequested();
                  onClose();
                }}
              >
                <RefreshCw className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                Reload latest rows
              </Button>
            ) : null}
          </div>
        ) : null}

        <div className="max-h-72 space-y-3 overflow-y-auto pe-1 overscroll-contain-panel">
          {fields.map((f) => {
            const modeId = `row-col-mode-${f.name}`;
            const valId = `row-col-val-${f.name}`;
            return (
              <div
                key={f.name}
                className="rounded-md border border-line bg-surface p-3 space-y-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <Label htmlFor={valId} className="font-mono text-xs font-semibold">
                      <bdi>{f.name}</bdi>
                    </Label>
                    <span className="font-mono text-[0.6875rem] text-ink-muted">
                      {f.columnType || f.dataType}
                    </span>
                    {f.isPrimaryKey ? <Badge tone="info">PK</Badge> : null}
                    {f.isAutoIncrement ? <Badge tone="neutral">AUTO_INCREMENT</Badge> : null}
                    {f.isGenerated ? <Badge tone="neutral">GENERATED</Badge> : null}
                    {f.isBinary ? <Badge tone="neutral">base64</Badge> : null}
                  </div>

                  {!f.isGenerated && !f.truncatedLocked ? (
                    <div className="flex items-center gap-1.5">
                      <Label htmlFor={modeId} className="sr-only">
                        Value mode for {f.name}
                      </Label>
                      <Select
                        id={modeId}
                        value={f.mode}
                        onChange={(e) =>
                          updateField(f.name, {
                            mode: e.target.value as "value" | "null" | "default",
                          })
                        }
                        className="h-7 w-28 text-xs"
                      >
                        <option value="value">Value</option>
                        {f.nullable || f.isAutoIncrement ? (
                          <option value="null">NULL</option>
                        ) : null}
                        <option value="default">DEFAULT</option>
                      </Select>
                    </div>
                  ) : null}
                </div>

                {f.isGenerated ? (
                  <p className="text-xs text-ink-muted">
                    Generated column is computed by the database and read-only.
                  </p>
                ) : f.truncatedLocked ? (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded border border-line bg-warning-bg px-2.5 py-2 text-xs text-warning-fg">
                    <span className="flex items-center gap-1.5">
                      <Lock className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                      <span>
                        Truncated preview ({formatBytes(f.byteLength)}) — load the full cell before editing to prevent data loss.
                      </span>
                    </span>
                    <Button
                      type="button"
                      variant="secondary"
                      size="sm"
                      disabled={loadingColName === f.name}
                      onClick={() => void handleLoadFullCell(f.name)}
                    >
                      <Eye className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                      {loadingColName === f.name ? "Loading…" : "Load full value"}
                    </Button>
                  </div>
                ) : f.mode === "value" ? (
                  <Input
                    id={valId}
                    value={f.value}
                    onChange={(e) => updateField(f.name, { value: e.target.value })}
                    placeholder={f.isBinary ? "Base64 bytes" : "Enter column value"}
                    className="font-mono text-xs"
                  />
                ) : (
                  <p id={valId} className="font-mono text-xs italic text-ink-muted">
                    {f.mode === "null" ? "SQL NULL will be written" : "Database DEFAULT will be applied"}
                  </p>
                )}
              </div>
            );
          })}
        </div>

        {preview ? (
          <div className="space-y-2 rounded-md border border-line bg-subtle p-3 text-xs">
            <p className="font-medium text-ink">Parameterized SQL preview</p>
            <pre className="overflow-x-auto rounded border border-line bg-surface p-2 font-mono text-[0.75rem] text-ink">
              {preview.sql_preview}
            </pre>
            {preview.warnings.map((w) => (
              <p key={w} className="text-warning-fg">
                {w}
              </p>
            ))}
          </div>
        ) : null}

        <div className="flex flex-col-reverse gap-2 pt-2 sm:flex-row sm:justify-end">
          <Button type="button" variant="secondary" onClick={onClose}>
            Cancel
          </Button>
          {!preview ? (
            <Button type="submit" variant="primary" disabled={loadingPreview}>
              {loadingPreview ? "Preparing preview…" : "Preview SQL"}
            </Button>
          ) : (
            <Button
              type="button"
              variant="primary"
              disabled={saving}
              onClick={() => void handleApply()}
            >
              {saving
                ? "Applying…"
                : mode === "insert"
                  ? "Insert row"
                  : "Apply update"}
            </Button>
          )}
        </div>
      </form>
    </ModalDialog>
  );
}
