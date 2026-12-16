import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Eye, KeyRound, Pencil, Plus, RefreshCw, Table2, Trash2 } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import { SchemaOperationDialog } from "@/features/explorer/SchemaOperationDialog";
import {
  ApiClientError,
  fetchTableMetadata,
  type ColumnInfo,
  type SchemaOpType,
} from "@/lib/api/client";
import { useConnectionsQuery, useTableMetadataQuery } from "@/lib/api/queries";
import { formatBytes, formatNumber } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function TableStructurePage({ embedded = false }: { embedded?: boolean } = {}) {
  const { connectionId, schema, table } = useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const density = useWorkspaceStore((s) => s.density);
  const setActiveConnectionId = useWorkspaceStore((s) => s.setActiveConnectionId);
  const announce = useWorkspaceStore((s) => s.announce);

  const [refreshing, setRefreshing] = React.useState(false);
  const [ddlOp, setDdlOp] = React.useState<SchemaOpType | null>(null);
  const [ddlColumn, setDdlColumn] = React.useState<ColumnInfo | null>(null);
  const [ddlIndexName, setDdlIndexName] = React.useState<string>("");

  const connectionsQuery = useConnectionsQuery(true);
  const activeConn = React.useMemo(
    () => connectionsQuery.data?.find((c) => c.id === connectionId) ?? null,
    [connectionsQuery.data, connectionId],
  );
  const canWrite = Boolean(activeConn?.can_write && !activeConn.read_only);

  React.useEffect(() => {
    if (!embedded && connectionId) {
      setActiveConnectionId(connectionId);
    }
  }, [embedded, connectionId, setActiveConnectionId]);

  const docTitle = embedded
    ? undefined
    : table
      ? `${table} — Structure`
      : "Table structure";
  React.useEffect(() => {
    if (docTitle) {
      document.title = `${docTitle} — DB Manager`;
    }
  }, [docTitle]);

  const metaQuery = useTableMetadataQuery(connectionId, schema, table);

  const handleRefresh = async () => {
    if (!connectionId || !schema || !table) {
      return;
    }
    setRefreshing(true);
    try {
      const fresh = await fetchTableMetadata(connectionId, schema, table, true);
      queryClient.setQueryData(
        ["explorer", connectionId, "table-meta", schema, table],
        fresh,
      );
      announce(`Refreshed metadata for ${schema}.${table}`);
    } finally {
      setRefreshing(false);
    }
  };

  if (metaQuery.isPending) {
    return <LoadingState label="Loading table structure metadata…" />;
  }

  if (metaQuery.isError) {
    return (
      <ErrorState
        title="Unable to inspect table structure"
        description={
          metaQuery.error instanceof ApiClientError
            ? metaQuery.error.message
            : "Failed to query table metadata from the database."
        }
        requestId={
          metaQuery.error instanceof ApiClientError ? metaQuery.error.requestId : undefined
        }
        onRetry={() => void metaQuery.refetch()}
      />
    );
  }

  const meta = metaQuery.data.metadata;
  const isView = meta.table.type.toUpperCase().includes("VIEW");

  const handleDDLApplied = async (appliedOp: SchemaOpType, targetTable: string) => {
    if (!connectionId || !schema) {
      return;
    }
    if (appliedOp === "drop_table") {
      await queryClient.cancelQueries({
        queryKey: ["explorer", connectionId, "table-meta", schema],
      });
      queryClient.removeQueries({
        queryKey: ["explorer", connectionId, "table-meta", schema],
      });
      navigate("/connections");
      void queryClient.invalidateQueries({ queryKey: ["explorer", connectionId, "tables", schema] });
      return;
    }
    await queryClient.invalidateQueries({ queryKey: ["explorer", connectionId, "tables", schema] });
    if (appliedOp === "create_table" && targetTable) {
      navigate(
        `/connections/${encodeURIComponent(connectionId)}/schemas/${encodeURIComponent(schema)}/tables/${encodeURIComponent(targetTable)}?view=structure`,
      );
      return;
    }
    await queryClient.invalidateQueries({ queryKey: ["explorer", connectionId, "table-meta", schema] });
    await handleRefresh();
  };

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      {!embedded ? (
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
                <bdi>{meta.schema}</bdi>.<bdi>{meta.table.name}</bdi>
              </h1>
              <Badge tone="neutral">
                {isView ? (
                  <Eye className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                ) : (
                  <Table2 className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                )}
                <span>{isView ? "View" : "Base table"}</span>
              </Badge>
            </div>
            {meta.table.comment ? (
              <p className="text-sm text-ink-secondary max-w-[68ch]">
                <bdi>{meta.table.comment}</bdi>
              </p>
            ) : null}
          </div>

          <Button
            variant="primary"
            size="sm"
            disabled={refreshing}
            onClick={() => void handleRefresh()}
          >
            <RefreshCw
              className={refreshing ? "size-3.5 shrink-0 animate-spin" : "size-3.5 shrink-0"}
              strokeWidth={1.5}
              aria-hidden="true"
            />
            Refresh metadata
          </Button>
        </div>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>Storage & row estimate</CardTitle>
          <CardDescription>
            Metadata comes from information_schema without running exact COUNT(*) table scans.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <dl className="grid grid-cols-2 gap-3 rounded-md border border-line bg-subtle p-3 sm:grid-cols-5">
            <div className="min-w-0 space-y-1">
              <dt className="text-xs text-ink-secondary">Engine</dt>
              <dd className="font-mono text-sm font-medium text-ink">
                {meta.table.engine || "—"}
              </dd>
            </div>
            <div className="min-w-0 space-y-1">
              <dt className="text-xs text-ink-secondary">Collation</dt>
              <dd className="font-mono text-sm font-medium text-ink [overflow-wrap:anywhere]">
                {meta.table.collation || "—"}
              </dd>
            </div>
            <div className="min-w-0 space-y-1">
              <dt className="flex items-center gap-1.5 text-xs text-ink-secondary">
                <span>Rows</span>
                <Badge tone="info">Estimated</Badge>
              </dt>
              <dd className="font-mono text-sm font-medium text-ink tabular-nums">
                {meta.table.estimated_rows !== null
                  ? formatNumber(meta.table.estimated_rows)
                  : "Not reported"}
              </dd>
            </div>
            <div className="min-w-0 space-y-1">
              <dt className="text-xs text-ink-secondary">Data size</dt>
              <dd className="font-mono text-sm font-medium text-ink tabular-nums">
                {formatBytes(meta.table.data_bytes)}
              </dd>
            </div>
            <div className="min-w-0 space-y-1">
              <dt className="text-xs text-ink-secondary">Index size</dt>
              <dd className="font-mono text-sm font-medium text-ink tabular-nums">
                {formatBytes(meta.table.index_bytes)}
              </dd>
            </div>
          </dl>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="space-y-1">
              <CardTitle>Columns</CardTitle>
              <CardDescription>
                {formatNumber(meta.columns.length)} defined columns ordered by ordinal position.
              </CardDescription>
            </div>
            {canWrite && !isView ? (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setDdlColumn(null);
                    setDdlOp("create_table");
                  }}
                >
                  <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  Create table
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setDdlColumn(null);
                    setDdlOp("add_column");
                  }}
                >
                  <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  Add column
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setDdlColumn(null);
                    setDdlOp("drop_table");
                  }}
                >
                  <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                  Drop table
                </Button>
              </div>
            ) : null}
          </div>
        </CardHeader>
        <CardContent>
          <div
            tabIndex={0}
            role="region"
            aria-label="Columns"
            className="w-full max-w-full overflow-x-auto rounded-md border border-line"
          >
            <table className="w-full border-collapse text-start text-xs">
              <thead className="bg-subtle text-ink-secondary border-b border-line">
                <tr>
                  <th scope="col" className="px-3 py-2 text-start font-medium">#</th>
                  <th scope="col" className="px-3 py-2 text-start font-medium">Name</th>
                  <th scope="col" className="px-3 py-2 text-start font-medium">Type</th>
                  <th scope="col" className="px-3 py-2 text-start font-medium">Nullability</th>
                  <th scope="col" className="px-3 py-2 text-start font-medium">Default</th>
                  <th scope="col" className="px-3 py-2 text-start font-medium">Key & extra</th>
                  {canWrite && !isView ? (
                    <th scope="col" className="px-3 py-2 text-end font-medium">Actions</th>
                  ) : null}
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {meta.columns.map((col) => (
                  <tr key={col.ordinal} className="hover:bg-hover">
                    <td className="px-3 py-2 font-mono text-ink-muted tabular-nums">
                      {col.ordinal}
                    </td>
                    <td className="px-3 py-2 font-mono font-medium text-ink">
                      <bdi>{col.name}</bdi>
                    </td>
                    <td className="px-3 py-2 font-mono text-ink-secondary">
                      <bdi>{col.column_type}</bdi>
                    </td>
                    <td className="px-3 py-2">
                      <Badge tone={col.nullable ? "neutral" : "info"}>
                        <span>{col.nullable ? "NULL" : "NOT NULL"}</span>
                      </Badge>
                    </td>
                    <td className="px-3 py-2 font-mono text-ink-secondary">
                      {col.default_value === null ? (
                        <span className="text-ink-muted italic">NULL</span>
                      ) : (
                        <bdi>{col.default_value}</bdi>
                      )}
                    </td>
                    <td className="px-3 py-2 font-mono text-ink-secondary">
                      {[col.key, col.extra].filter(Boolean).join(" ") || "—"}
                    </td>
                    {canWrite && !isView ? (
                      <td className="px-3 py-2 text-end">
                        <div className="inline-flex items-center gap-1">
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Modify column ${col.name}`}
                            onClick={() => {
                              setDdlColumn(col);
                              setDdlOp("modify_column");
                            }}
                          >
                            <Pencil className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            Modify
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Drop column ${col.name}`}
                            onClick={() => {
                              setDdlColumn(col);
                              setDdlOp("drop_column");
                            }}
                          >
                            <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                            Drop
                          </Button>
                        </div>
                      </td>
                    ) : null}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="space-y-1">
                <CardTitle>Indexes & keys</CardTitle>
                <CardDescription>
                  Primary and secondary index definitions used by query planning.
                </CardDescription>
              </div>
              {canWrite && !isView ? (
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => {
                    setDdlIndexName("");
                    setDdlOp("create_index");
                  }}
                >
                  <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  Create index
                </Button>
              ) : null}
            </div>
          </CardHeader>
          <CardContent>
            {meta.indexes.length === 0 ? (
              <p className="text-sm text-ink-secondary">No indexes defined on this object.</p>
            ) : (
              <div
                tabIndex={0}
                role="region"
                aria-label="Indexes and keys"
                className="w-full max-w-full overflow-x-auto rounded-md border border-line"
              >
                <table className="w-full border-collapse text-start text-xs">
                  <thead className="bg-subtle text-ink-secondary border-b border-line">
                    <tr>
                      <th scope="col" className="px-3 py-2 text-start font-medium">Name</th>
                      <th scope="col" className="px-3 py-2 text-start font-medium">Scope</th>
                      <th scope="col" className="px-3 py-2 text-start font-medium">Columns</th>
                      {canWrite && !isView ? (
                        <th scope="col" className="px-3 py-2 text-end font-medium">Action</th>
                      ) : null}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line">
                    {meta.indexes.map((idx) => (
                      <tr key={idx.name}>
                        <td className="px-3 py-2 font-mono font-medium text-ink">
                          <span className="inline-flex items-center gap-1.5">
                            {idx.is_primary ? (
                              <KeyRound className="size-3.5 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
                            ) : null}
                            <bdi>{idx.name}</bdi>
                          </span>
                        </td>
                        <td className="px-3 py-2">
                          <Badge tone={idx.is_primary ? "info" : idx.is_unique ? "success" : "neutral"}>
                            <span>
                              {idx.is_primary ? "Primary" : idx.is_unique ? "Unique" : idx.index_type || "Index"}
                            </span>
                          </Badge>
                        </td>
                        <td className="px-3 py-2 font-mono text-ink-secondary">
                          <bdi>{idx.columns.join(", ")}</bdi>
                        </td>
                        {canWrite && !isView ? (
                          <td className="px-3 py-2 text-end">
                            <Button
                              variant="ghost"
                              size="sm"
                              aria-label={`Drop index ${idx.name}`}
                              onClick={() => {
                                setDdlIndexName(idx.name);
                                setDdlOp("drop_index");
                              }}
                            >
                              <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                              Drop
                            </Button>
                          </td>
                        ) : null}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Foreign keys</CardTitle>
            <CardDescription>
              Referential integrity constraints across tables.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {meta.foreign_keys.length === 0 ? (
              <p className="text-sm text-ink-secondary">No foreign keys defined on this object.</p>
            ) : (
              <div
                tabIndex={0}
                role="region"
                aria-label="Foreign keys"
                className="w-full max-w-full overflow-x-auto rounded-md border border-line"
              >
                <table className="w-full border-collapse text-start text-xs">
                  <thead className="bg-subtle text-ink-secondary border-b border-line">
                    <tr>
                      <th scope="col" className="px-3 py-2 text-start font-medium">Constraint</th>
                      <th scope="col" className="px-3 py-2 text-start font-medium">Mapping</th>
                      <th scope="col" className="px-3 py-2 text-start font-medium">Rules</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line">
                    {meta.foreign_keys.map((fk) => (
                      <tr key={fk.name}>
                        <td className="px-3 py-2 font-mono font-medium text-ink">
                          <bdi>{fk.name}</bdi>
                        </td>
                        <td className="px-3 py-2 font-mono text-ink-secondary">
                          <bdi>({fk.columns.join(", ")})</bdi> →{" "}
                          <bdi>
                            {fk.referenced_table}({fk.referenced_columns.join(", ")})
                          </bdi>
                        </td>
                        <td className="px-3 py-2 font-mono text-ink-muted">
                          ON UPDATE {fk.update_rule} / ON DELETE {fk.delete_rule}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      {connectionId && schema && table && ddlOp ? (
        <SchemaOperationDialog
          open={ddlOp !== null}
          operation={ddlOp}
          connectionId={connectionId}
          schema={schema}
          table={table}
          existingColumns={meta.columns}
          initialColumn={ddlColumn}
          initialIndexName={ddlIndexName}
          onClose={() => {
            setDdlOp(null);
            setDdlColumn(null);
            setDdlIndexName("");
          }}
          onApplied={(op, tgt) => void handleDDLApplied(op, tgt)}
        />
      ) : null}
    </div>
  );
}
