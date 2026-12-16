import { useId } from "react";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import type { JobTarget } from "@/lib/api/client";
import { useConnectionsQuery, useSchemasQuery, useTablesQuery } from "@/lib/api/queries";

export function TransferTargetFields({
  target,
  importing,
  error,
  onChange,
}: {
  target: JobTarget;
  importing: boolean;
  error?: string;
  onChange: (target: JobTarget) => void;
}) {
  const id = useId();
  const connectionQuery = useConnectionsQuery();
  const connections = connectionQuery.data?.filter((connection) => !importing || connection.can_write) ?? [];
  const current = connections.find((connection) => connection.id === target.connection_id);
  const connectionId = current?.id ?? null;
  const schemas = useSchemasQuery(connectionId);
  const tables = useTablesQuery(connectionId, target.schema, Boolean(connectionId));
  const availableTables = tables.data?.tables.filter(({ type, engine }) =>
    !importing || (type === "BASE TABLE" && engine.toLowerCase() === "innodb"),
  );
  const targetError = connectionQuery.isError ? "Connections could not load. Reopen this dialog to retry."
    : schemas.isError ? "Schemas could not load. Choose another connection or reopen this dialog."
    : tables.isError ? "Tables could not load. Choose another schema or reopen this dialog."
    : undefined;

  return (
    <div className="space-y-3">
      <div className="space-y-1">
        <Label htmlFor={`${id}-connection`}>Connection</Label>
        <Select id={`${id}-connection`} name="connection_id" value={connectionId ?? ""}
          aria-invalid={Boolean(error && !connectionId)} aria-describedby={error}
          onChange={(event) => onChange({ connection_id: event.target.value, schema: "", table: "" })}>
          <option value="">{connectionQuery.isPending ? "Loading connections…" : "Choose a connection"}</option>
          {connections.map((connection) => <option value={connection.id} key={connection.id}>{connection.name}</option>)}
        </Select>
      </div>
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div className="min-w-0 space-y-1">
          <Label htmlFor={`${id}-schema`}>Schema</Label>
          <Select id={`${id}-schema`} name="schema" value={target.schema} disabled={!connectionId || schemas.isFetching}
            aria-invalid={Boolean(error && !target.schema)} aria-describedby={error}
            onChange={(event) => onChange({ ...target, schema: event.target.value, table: "" })}>
            <option value="">{schemas.isFetching ? "Loading schemas…" : "Choose a schema"}</option>
            {schemas.data?.schemas.map(({ name }) => <option key={name} value={name}>{name}</option>)}
          </Select>
        </div>
        <div className="min-w-0 space-y-1">
          <Label htmlFor={`${id}-table`}>Table</Label>
          <Select id={`${id}-table`} name="table" value={target.table}
            disabled={!connectionId || !target.schema || tables.isFetching}
            aria-invalid={Boolean(error && !target.table)} aria-describedby={error}
            onChange={(event) => onChange({ ...target, table: event.target.value })}>
            <option value="">{tables.isFetching ? "Loading tables…" : "Choose a table"}</option>
            {availableTables?.map(({ name }) => <option key={name} value={name}>{name}</option>)}
          </Select>
        </div>
      </div>
      {targetError && <p role="alert" className="text-sm text-danger-fg">{targetError}</p>}
      {!targetError && connectionQuery.isSuccess && connections.length === 0 && (
        <p className="text-sm text-ink-secondary">
          {importing ? "CSV import requires a connection with write access." : "Add a connection before exporting a table."}
        </p>
      )}
    </div>
  );
}
