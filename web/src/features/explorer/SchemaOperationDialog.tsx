import * as React from "react";
import { AlertTriangle, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import {
  ApiClientError,
  applySchemaOp,
  previewSchemaOp,
  type ColumnInfo,
  type ColumnSpecPayload,
  type SchemaOpRequestPayload,
  type SchemaOpType,
  type SchemaPreviewResponse,
} from "@/lib/api/client";
import { useWorkspaceStore } from "@/stores/workspace-store";

const DATA_TYPES = [
  "BIGINT",
  "INT",
  "SMALLINT",
  "TINYINT",
  "DECIMAL",
  "VARCHAR",
  "CHAR",
  "TEXT",
  "MEDIUMTEXT",
  "BOOLEAN",
  "DATE",
  "DATETIME",
  "TIMESTAMP",
  "JSON",
  "VARBINARY",
  "BLOB",
] as const;

function emptyColSpec(): ColumnSpecPayload {
  return {
    name: "",
    data_type: "VARCHAR",
    length: 64,
    precision: 12,
    scale: 2,
    unsigned: false,
    nullable: true,
    default_mode: "none",
    default_value: "",
    auto_increment: false,
    primary_key: false,
    comment: "",
  };
}

function columnInfoToSpec(col: ColumnInfo): ColumnSpecPayload {
  const dt = col.data_type.toUpperCase();
  return {
    name: col.name,
    data_type: DATA_TYPES.includes(dt as (typeof DATA_TYPES)[number]) ? dt : "VARCHAR",
    length: 120,
    precision: 12,
    scale: 2,
    unsigned: col.column_type.toLowerCase().includes("unsigned"),
    nullable: col.nullable,
    default_mode: col.default_value !== null ? "literal" : col.nullable ? "null" : "none",
    default_value: col.default_value ?? "",
    auto_increment: col.extra.toLowerCase().includes("auto_increment"),
    primary_key: col.key === "PRI",
    comment: col.comment ?? "",
  };
}

export function SchemaOperationDialog({
  open,
  operation,
  connectionId,
  schema,
  table,
  existingColumns,
  initialColumn,
  initialIndexName,
  onClose,
  onApplied,
}: {
  open: boolean;
  operation: SchemaOpType;
  connectionId: string;
  schema: string;
  table: string;
  existingColumns: ColumnInfo[];
  initialColumn?: ColumnInfo | null;
  initialIndexName?: string;
  onClose: () => void;
  onApplied: (op: SchemaOpType, targetTable: string) => void;
}) {
  const announce = useWorkspaceStore((s) => s.announce);
  const [targetTable, setTargetTable] = React.useState(table);
  const [columns, setColumns] = React.useState<ColumnSpecPayload[]>([]);
  const [colSpec, setColSpec] = React.useState<ColumnSpecPayload>(emptyColSpec());
  const [indexName, setIndexName] = React.useState("");
  const [indexColumn, setIndexColumn] = React.useState("");
  const [indexUnique, setIndexUnique] = React.useState(false);

  const [preview, setPreview] = React.useState<SchemaPreviewResponse | null>(null);
  const [confirmText, setConfirmText] = React.useState("");
  const [loading, setLoading] = React.useState(false);
  const [applying, setApplying] = React.useState(false);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    if (!open) {
      return;
    }
    setPreview(null);
    setConfirmText("");
    setError("");
    setTargetTable(operation === "create_table" ? "" : table);

    if (operation === "create_table") {
      setColumns([
        {
          name: "id",
          data_type: "BIGINT",
          unsigned: true,
          nullable: false,
          default_mode: "none",
          auto_increment: true,
          primary_key: true,
        },
        {
          name: "label",
          data_type: "VARCHAR",
          length: 120,
          nullable: false,
          default_mode: "none",
        },
      ]);
    } else if (operation === "modify_column" && initialColumn) {
      setColSpec(columnInfoToSpec(initialColumn));
    } else if (operation === "add_column") {
      setColSpec(emptyColSpec());
    } else if (operation === "drop_column" && initialColumn) {
      setColSpec({ ...emptyColSpec(), name: initialColumn.name });
    } else if (operation === "create_index") {
      setIndexName("");
      setIndexColumn(existingColumns[0]?.name ?? "");
      setIndexUnique(false);
    } else if (operation === "drop_index") {
      setIndexName(initialIndexName ?? "");
    }
  }, [open, operation, table, existingColumns, initialColumn, initialIndexName]);

  const buildRequestPayload = (): SchemaOpRequestPayload => {
    const cleanTbl = targetTable.trim();
    switch (operation) {
      case "create_table":
        return { schema, table: cleanTbl, operation, engine: "InnoDB", columns };
      case "add_column":
      case "modify_column":
        return { schema, table: cleanTbl, operation, column: colSpec };
      case "drop_column":
        return { schema, table: cleanTbl, operation, column_name: colSpec.name };
      case "create_index":
        return {
          schema,
          table: cleanTbl,
          operation,
          index_name: indexName.trim(),
          index_columns: indexColumn ? [indexColumn] : [],
          unique: indexUnique,
        };
      case "drop_index":
        return { schema, table: cleanTbl, operation, index_name: indexName.trim() };
      case "drop_table":
      default:
        return { schema, table: cleanTbl, operation };
    }
  };

  const handlePreview = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setLoading(true);
    setError("");
    try {
      const res = await previewSchemaOp(connectionId, buildRequestPayload());
      setPreview(res);
      setConfirmText("");
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "Unable to generate DDL preview.",
      );
    } finally {
      setLoading(false);
    }
  };

  const handleApply = async () => {
    if (!preview) {
      return;
    }
    if (confirmText.trim() !== preview.required_confirmation_text) {
      setError(
        `Enter ${preview.required_confirmation_text} exactly to execute this DDL change.`,
      );
      return;
    }
    setApplying(true);
    setError("");
    try {
      await applySchemaOp(connectionId, {
        ...buildRequestPayload(),
        confirmation_token: preview.confirmation_token,
        confirmation_text: confirmText.trim(),
      });
      announce(`Applied ${operation} on ${preview.target}`);
      onApplied(operation, targetTable.trim());
      onClose();
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "DDL execution failed.",
      );
    } finally {
      setApplying(false);
    }
  };

  const titleByOp: Record<SchemaOpType, string> = {
    create_table: `Create table in ${schema}`,
    drop_table: `Drop table ${schema}.${table}`,
    add_column: `Add column to ${schema}.${table}`,
    modify_column: `Modify column on ${schema}.${table}`,
    drop_column: `Drop column from ${schema}.${table}`,
    create_index: `Create index on ${schema}.${table}`,
    drop_index: `Drop index from ${schema}.${table}`,
  };

  const singleSpec = colSpec;
  const setSingleSpec = (patch: Partial<ColumnSpecPayload>) => {
    setPreview(null);
    setColSpec((prev) => ({ ...prev, ...patch }));
  };

  const needsLength = (dt: string) => dt === "VARCHAR" || dt === "CHAR" || dt === "VARBINARY";

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={titleByOp[operation]}
      description="All MySQL and MariaDB schema operations execute with an implicit commit and automatically invalidate cached explorer metadata."
      size="lg"
    >
      <form onSubmit={(e) => void handlePreview(e)} noValidate className="space-y-4">
        {error ? (
          <p role="alert" className="rounded-md border border-line bg-danger-bg px-3 py-2 text-xs text-danger-fg">
            {error}
          </p>
        ) : null}

        {operation === "create_table" ? (
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="ddl-create-table-name">New table name</Label>
              <Input
                id="ddl-create-table-name"
                value={targetTable}
                onChange={(e) => {
                  setPreview(null);
                  setTargetTable(e.target.value);
                }}
                placeholder="e.g. p5_disposable_items"
                className="font-mono text-xs"
              />
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-ink">Columns</span>
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setPreview(null);
                    setColumns((prev) => [...prev, emptyColSpec()]);
                  }}
                >
                  <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  Add column row
                </Button>
              </div>
              <div className="max-h-56 space-y-2 overflow-y-auto overscroll-contain-panel">
                {columns.map((c, idx) => (
                  <div
                    key={idx}
                    className="grid grid-cols-1 gap-2 rounded-md border border-line bg-subtle p-2.5 sm:grid-cols-12 sm:items-end"
                  >
                    <div className="sm:col-span-4 space-y-1">
                      <Label htmlFor={`ddl-col-name-${idx}`} className="text-[0.6875rem]">
                        Column name
                      </Label>
                      <Input
                        id={`ddl-col-name-${idx}`}
                        value={c.name}
                        onChange={(e) => {
                          setPreview(null);
                          setColumns((prev) =>
                            prev.map((item, i) =>
                              i === idx ? { ...item, name: e.target.value } : item,
                            ),
                          );
                        }}
                        className="h-8 font-mono text-xs"
                      />
                    </div>
                    <div className="sm:col-span-3 space-y-1">
                      <Label htmlFor={`ddl-col-type-${idx}`} className="text-[0.6875rem]">
                        Type
                      </Label>
                      <Select
                        id={`ddl-col-type-${idx}`}
                        value={c.data_type}
                        onChange={(e) => {
                          setPreview(null);
                          const dt = e.target.value;
                          setColumns((prev) =>
                            prev.map((item, i) =>
                              i === idx
                                ? {
                                    ...item,
                                    data_type: dt,
                                    length: needsLength(dt) ? (item.length || 64) : undefined,
                                    auto_increment: false,
                                  }
                                : item,
                            ),
                          );
                        }}
                        className="h-8 text-xs font-mono"
                      >
                        {DATA_TYPES.map((dt) => (
                          <option key={dt} value={dt}>
                            {dt}
                          </option>
                        ))}
                      </Select>
                    </div>
                    <div className="sm:col-span-2 space-y-1">
                      <Label htmlFor={`ddl-col-len-${idx}`} className="text-[0.6875rem]">
                        Length
                      </Label>
                      <Input
                        id={`ddl-col-len-${idx}`}
                        type="number"
                        disabled={!needsLength(c.data_type)}
                        value={needsLength(c.data_type) ? String(c.length ?? 64) : ""}
                        onChange={(e) => {
                          setPreview(null);
                          const parsed = Number.parseInt(e.target.value, 10) || 64;
                          setColumns((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, length: parsed } : item)),
                          );
                        }}
                        className="h-8 font-mono text-xs"
                      />
                    </div>
                    <div className="flex flex-wrap items-center gap-2 sm:col-span-3 sm:justify-end">
                      <label className="flex items-center gap-1 text-[0.6875rem] text-ink cursor-pointer">
                        <input
                          type="checkbox"
                          checked={c.nullable}
                          onChange={(e) => {
                            setPreview(null);
                            setColumns((prev) =>
                              prev.map((item, i) =>
                                i === idx ? { ...item, nullable: e.target.checked } : item,
                              ),
                            );
                          }}
                          className="accent-accent"
                        />
                        <span>Null</span>
                      </label>
                      <label className="flex items-center gap-1 text-[0.6875rem] text-ink cursor-pointer">
                        <input
                          type="checkbox"
                          checked={Boolean(c.primary_key)}
                          onChange={(e) => {
                            setPreview(null);
                            setColumns((prev) =>
                              prev.map((item, i) =>
                                i === idx
                                  ? {
                                      ...item,
                                      primary_key: e.target.checked,
                                      nullable: e.target.checked ? false : item.nullable,
                                    }
                                  : item,
                              ),
                            );
                          }}
                          className="accent-accent"
                        />
                        <span>PK</span>
                      </label>
                      {columns.length > 1 ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          aria-label={`Remove column ${idx + 1}`}
                          onClick={() => {
                            setPreview(null);
                            setColumns((prev) => prev.filter((_, i) => i !== idx));
                          }}
                        >
                          <Trash2 className="size-3.5 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                        </Button>
                      ) : null}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          </div>
        ) : null}

        {operation === "add_column" || operation === "modify_column" ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="ddl-single-col-name">Column name</Label>
              <Input
                id="ddl-single-col-name"
                disabled={operation === "modify_column"}
                value={singleSpec.name}
                onChange={(e) => setSingleSpec({ name: e.target.value })}
                placeholder="e.g. audit_note"
                className="font-mono text-xs"
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="ddl-single-col-type">Data type</Label>
              <Select
                id="ddl-single-col-type"
                value={singleSpec.data_type}
                onChange={(e) =>
                  setSingleSpec({
                    data_type: e.target.value,
                    length: needsLength(e.target.value) ? (singleSpec.length || 64) : undefined,
                  })
                }
                className="font-mono text-xs"
              >
                {DATA_TYPES.map((dt) => (
                  <option key={dt} value={dt}>
                    {dt}
                  </option>
                ))}
              </Select>
            </div>

            {needsLength(singleSpec.data_type) ? (
              <div className="space-y-1.5">
                <Label htmlFor="ddl-single-col-length">Length</Label>
                <Input
                  id="ddl-single-col-length"
                  type="number"
                  value={String(singleSpec.length ?? 64)}
                  onChange={(e) =>
                    setSingleSpec({ length: Number.parseInt(e.target.value, 10) || 64 })
                  }
                  className="font-mono text-xs"
                />
              </div>
            ) : null}

            <div className="flex items-center gap-4 pt-5">
              <label className="flex items-center gap-2 text-xs text-ink cursor-pointer">
                <input
                  type="checkbox"
                  checked={singleSpec.nullable}
                  onChange={(e) => setSingleSpec({ nullable: e.target.checked })}
                  className="accent-accent"
                />
                <span>Nullable (NULL)</span>
              </label>
            </div>
          </div>
        ) : null}

        {operation === "create_index" ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="ddl-index-name">Index name</Label>
              <Input
                id="ddl-index-name"
                value={indexName}
                onChange={(e) => {
                  setPreview(null);
                  setIndexName(e.target.value);
                }}
                placeholder="e.g. idx_label"
                className="font-mono text-xs"
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="ddl-index-col">Target column</Label>
              <Select
                id="ddl-index-col"
                value={indexColumn}
                onChange={(e) => {
                  setPreview(null);
                  setIndexColumn(e.target.value);
                }}
                className="font-mono text-xs"
              >
                {existingColumns.map((c) => (
                  <option key={c.name} value={c.name}>
                    {c.name}
                  </option>
                ))}
              </Select>
            </div>

            <label className="flex items-center gap-2 text-xs text-ink cursor-pointer">
              <input
                type="checkbox"
                checked={indexUnique}
                onChange={(e) => {
                  setPreview(null);
                  setIndexUnique(e.target.checked);
                }}
                className="accent-accent"
              />
              <span>Create UNIQUE index</span>
            </label>
          </div>
        ) : null}

        {preview ? (
          <div className="space-y-3 rounded-md border border-line bg-subtle p-3 text-xs">
            <div className="space-y-1">
              <p className="font-medium text-ink">Generated DDL preview</p>
              <pre className="overflow-x-auto rounded border border-line bg-surface p-2 font-mono text-[0.75rem] text-ink">
                {preview.sql_preview}
              </pre>
            </div>

            <div className="space-y-1 text-ink-secondary">
              <p>
                Before: <span className="font-mono text-ink">{preview.structure_diff.before_summary}</span>
              </p>
              <p>
                After: <span className="font-mono text-ink">{preview.structure_diff.after_summary}</span>
              </p>
            </div>

            {preview.warnings.map((w) => (
              <p key={w} className="flex items-start gap-1.5 text-warning-fg">
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>{w}</span>
              </p>
            ))}

            <div className="space-y-1.5 pt-1">
              <Label htmlFor="ddl-confirm-target">
                Confirm target (<span className="font-mono">{preview.required_confirmation_text}</span>)
              </Label>
              <Input
                id="ddl-confirm-target"
                value={confirmText}
                onChange={(e) => setConfirmText(e.target.value)}
                placeholder={preview.required_confirmation_text}
                className="font-mono text-xs"
              />
            </div>
          </div>
        ) : null}

        <div className="flex flex-col-reverse gap-2 pt-2 sm:flex-row sm:justify-end">
          <Button type="button" variant="secondary" onClick={onClose}>
            Cancel
          </Button>
          {!preview ? (
            <Button type="submit" variant="primary" disabled={loading}>
              {loading ? "Generating preview…" : "Preview DDL"}
            </Button>
          ) : (
            <Button
              type="button"
              variant={
                operation === "drop_table" || operation === "drop_column" || operation === "drop_index"
                  ? "destructive"
                  : "primary"
              }
              disabled={applying}
              onClick={() => void handleApply()}
            >
              {applying
                ? "Applying DDL…"
                : operation === "drop_table"
                  ? "Drop table"
                  : "Apply schema change"}
            </Button>
          )}
        </div>
      </form>
    </ModalDialog>
  );
}
