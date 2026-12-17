import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  FolderTree,
  Pencil,
  Plus,
  Server,
  Shield,
  ShieldAlert,
  Trash2,
  Users,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ModalDialog } from "@/components/ui/dialog";
import { EmptyState, ErrorState, LoadingState } from "@/components/ui/state-panel";
import { ConnectionFormDialog } from "@/features/connections/ConnectionFormDialog";
import { ConnectionGrantsDialog } from "@/features/connections/ConnectionGrantsDialog";
import {
  ApiClientError,
  checkConnection,
  createConnection,
  deleteConnection,
  updateConnection,
  type ConnectionDiagnostic,
  type ConnectionProfileView,
  type SaveConnectionPayload,
} from "@/lib/api/client";
import {
  CONNECTIONS_QUERY_KEY,
  useAuthMeQuery,
  useConnectionsQuery,
  useDocumentTitle,
} from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

interface DiagnosticState {
  loading: boolean;
  mode?: "read" | "write";
  result?: ConnectionDiagnostic;
  error?: string;
  requestId?: string;
}

export function ConnectionsPage() {
  useDocumentTitle("Connections");
  const queryClient = useQueryClient();
  const density = useWorkspaceStore((s) => s.density);
  const activeConnectionId = useWorkspaceStore((s) => s.activeConnectionId);
  const setActiveConnectionId = useWorkspaceStore((s) => s.setActiveConnectionId);
  const setMobileNavOpen = useWorkspaceStore((s) => s.setMobileNavOpen);
  const announce = useWorkspaceStore((s) => s.announce);

  const meQuery = useAuthMeQuery(true);
  const isAdmin = meQuery.data?.user.role === "admin";
  const connectionsQuery = useConnectionsQuery(true);

  const [formOpen, setFormOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<ConnectionProfileView | null>(null);
  const [grantsTarget, setGrantsTarget] = React.useState<ConnectionProfileView | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<ConnectionProfileView | null>(null);
  const [deleting, setDeleting] = React.useState(false);
  const [deleteError, setDeleteError] = React.useState<string | null>(null);
  const [diagnostics, setDiagnostics] = React.useState<Record<string, DiagnosticState>>({});

  const addBtnRef = React.useRef<HTMLButtonElement | null>(null);

  const handleSave = async (payload: SaveConnectionPayload, existingId?: string) => {
    if (existingId) {
      await updateConnection(existingId, payload);
      await queryClient.invalidateQueries({ queryKey: CONNECTIONS_QUERY_KEY });
      announce(`Connection ${payload.name} updated`);
    } else {
      const created = await createConnection(payload);
      await queryClient.invalidateQueries({ queryKey: CONNECTIONS_QUERY_KEY });
      setActiveConnectionId(created.id);
      announce(`Connection ${created.name} created`);
    }
  };

  const handleTest = async (conn: ConnectionProfileView, mode: "read" | "write" = "read") => {
    setDiagnostics((prev) => ({
      ...prev,
      [conn.id]: { loading: true, mode },
    }));
    try {
      const result = await checkConnection(conn.id, mode);
      setDiagnostics((prev) => ({
        ...prev,
        [conn.id]: { loading: false, mode, result },
      }));
      announce(
        `Connection ${conn.name} (${mode}) verified (${result.dialect} ${result.version})`,
      );
    } catch (err) {
      const msg =
        err instanceof ApiClientError
          ? err.message
          : "Unable to verify connection. Check network connectivity and server status.";
      const requestId = err instanceof ApiClientError ? err.requestId : undefined;
      setDiagnostics((prev) => ({
        ...prev,
        [conn.id]: { loading: false, mode, error: msg, requestId },
      }));
      announce(`Connection check failed for ${conn.name}`);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) {
      return;
    }
    setDeleting(true);
    setDeleteError(null);
    try {
      await deleteConnection(deleteTarget.id);
      if (activeConnectionId === deleteTarget.id) {
        setActiveConnectionId(null);
      }
      announce(`Connection ${deleteTarget.name} deleted`);
      setDeleteTarget(null);
      await queryClient.invalidateQueries({ queryKey: CONNECTIONS_QUERY_KEY });
    } catch (err) {
      setDeleteError(
        err instanceof ApiClientError
          ? err.message
          : "Unable to delete connection profile.",
      );
    } finally {
      setDeleting(false);
    }
  };

  const connections = connectionsQuery.data ?? [];

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            Connections
          </h1>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            Manage authorized MySQL and MariaDB profiles, run live connectivity diagnostics, and select an active target for schema exploration.
          </p>
        </div>

        {isAdmin && connections.length > 0 ? (
          <Button
            ref={addBtnRef}
            variant="primary"
            onClick={() => {
              setEditing(null);
              setFormOpen(true);
            }}
          >
            <Plus className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
            Add connection
          </Button>
        ) : null}
      </div>

      {connectionsQuery.isPending ? (
        <LoadingState label="Loading authorized connection profiles…" />
      ) : connectionsQuery.isError ? (
        <ErrorState
          title="Unable to load connections"
          description={
            connectionsQuery.error instanceof ApiClientError
              ? connectionsQuery.error.message
              : "Could not retrieve connection profiles from the server."
          }
          requestId={
            connectionsQuery.error instanceof ApiClientError
              ? connectionsQuery.error.requestId
              : undefined
          }
          onRetry={() => void connectionsQuery.refetch()}
        />
      ) : connections.length === 0 ? (
        <EmptyState
          icon={<Server className="size-4 shrink-0" strokeWidth={1.5} />}
          title="No database connections available"
          description={
            isAdmin
              ? "Add a MySQL 8.0/8.4 or MariaDB 10.11/11.4 connection profile to inspect schemas and table metadata."
              : "No database connections have been granted to your account. Ask an administrator to assign access."
          }
          action={
            isAdmin ? (
              <Button
                ref={addBtnRef}
                variant="primary"
                onClick={() => {
                  setEditing(null);
                  setFormOpen(true);
                }}
              >
                <Plus className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                Add connection
              </Button>
            ) : undefined
          }
        />
      ) : (
        <div className="grid grid-cols-1 gap-4">
          {connections.map((conn) => {
            const diag = diagnostics[conn.id];
            const isSelected = activeConnectionId === conn.id;
            return (
              <Card key={conn.id}>
                <CardHeader className="gap-3">
                  <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                    <div className="min-w-0 flex-1 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <CardTitle>
                          <bdi>{conn.name}</bdi>
                        </CardTitle>
                        <Badge tone="info">
                          <span>{conn.dialect === "mariadb" ? "MariaDB" : "MySQL"}</span>
                        </Badge>
                        {conn.read_only ? (
                          <Badge tone="success">
                            <Shield className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            <span>Read-only</span>
                          </Badge>
                        ) : conn.can_write ? (
                          <Badge tone="warning">
                            <ShieldAlert className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            <span>Write-enabled</span>
                          </Badge>
                        ) : (
                          <Badge tone="warning">
                            <ShieldAlert className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            <span>{conn.write_username ? "Read-only for role" : "Write user unset"}</span>
                          </Badge>
                        )}
                        {conn.is_production ? (
                          <Badge tone="danger">
                            <AlertTriangle className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            <span>Production</span>
                          </Badge>
                        ) : null}
                      </div>
                      <CardDescription>
                        <span className="font-mono text-xs tabular-nums break-all">
                          <bdi>{conn.username}</bdi>@<bdi>{conn.host}:{conn.port}</bdi>
                          {conn.default_database ? (
                            <>
                              /<bdi>{conn.default_database}</bdi>
                            </>
                          ) : null}
                        </span>
                        {" — "}
                        <span>TLS: {conn.tls_mode}</span>
                        {!conn.read_only && conn.write_username ? (
                          <>
                            {" · Write identity: "}
                            <span className="font-mono text-xs text-ink">
                              <bdi>{conn.write_username}</bdi>
                            </span>
                            {!conn.has_write_password && conn.write_username !== conn.username ? (
                              <span className="text-warning-fg"> (no write password saved)</span>
                            ) : null}
                          </>
                        ) : null}
                      </CardDescription>
                    </div>

                    <div className="flex min-w-0 flex-wrap items-center gap-2 lg:justify-end">
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => {
                          setActiveConnectionId(conn.id);
                          announce(`Active explorer connection set to ${conn.name}`);
                          if (window.innerWidth < 1024) {
                            setMobileNavOpen(true);
                          }
                        }}
                      >
                        <FolderTree className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                        {isSelected ? "Active in explorer" : "Explore schemas"}
                      </Button>

                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={Boolean(diag?.loading)}
                        onClick={() => void handleTest(conn, "read")}
                      >
                        <Activity className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                        {diag?.loading ? "Testing…" : "Test connection"}
                      </Button>

                      {isAdmin && conn.can_write ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={Boolean(diag?.loading)}
                          onClick={() => void handleTest(conn, "write")}
                        >
                          <ShieldAlert className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                          Test write
                        </Button>
                      ) : null}

                      {isAdmin ? (
                        <>
                          <Button
                            variant="secondary"
                            size="sm"
                            aria-label={`Access grants for ${conn.name}`}
                            onClick={() => setGrantsTarget(conn)}
                          >
                            <Users className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            Access grants
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Edit ${conn.name}`}
                            onClick={() => {
                              setEditing(conn);
                              setFormOpen(true);
                            }}
                          >
                            <Pencil className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            Edit
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Delete ${conn.name}`}
                            onClick={() => {
                              setDeleteError(null);
                              setDeleteTarget(conn);
                            }}
                          >
                            <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                            Delete
                          </Button>
                        </>
                      ) : null}
                    </div>
                  </div>
                </CardHeader>

                {diag && !diag.loading ? (
                  <CardContent>
                    {diag.result ? (
                      <div className="rounded-md border border-line bg-subtle p-3 space-y-2">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <span className="flex items-center gap-1.5 text-xs font-medium text-success-fg">
                            <CheckCircle2 className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            <span>
                              {diag.mode === "write"
                                ? "Connected cleanly (write identity)"
                                : "Connected cleanly"}
                            </span>
                          </span>
                          <span className="font-mono text-xs text-ink-secondary tabular-nums">
                            {diag.result.latency_ms} ms
                          </span>
                        </div>
                        <dl className="grid grid-cols-1 gap-2 text-xs sm:grid-cols-3">
                          <div>
                            <dt className="text-ink-secondary">Server version</dt>
                            <dd className="font-mono text-ink break-words">
                              <bdi>{diag.result.version}</bdi>
                            </dd>
                          </div>
                          <div>
                            <dt className="text-ink-secondary">Dialect</dt>
                            <dd className="font-mono text-ink">{diag.result.dialect}</dd>
                          </div>
                          <div>
                            <dt className="text-ink-secondary">Capabilities</dt>
                            <dd className="text-ink">
                              {diag.result.capabilities.SupportsMaxExecutionTime
                                ? "MAX_EXECUTION_TIME, KILL QUERY"
                                : "KILL QUERY, estimated rows"}
                            </dd>
                          </div>
                        </dl>
                      </div>
                    ) : diag.error ? (
                      <div
                        role="alert"
                        className="rounded-md border border-line bg-danger-bg p-3 text-danger-fg space-y-1"
                      >
                        <p className="text-xs font-medium">{diag.error}</p>
                        {diag.requestId ? (
                          <p className="font-mono text-xs tabular-nums">
                            Request ID: <bdi>{diag.requestId}</bdi>
                          </p>
                        ) : null}
                      </div>
                    ) : null}
                  </CardContent>
                ) : null}
              </Card>
            );
          })}
        </div>
      )}

      <ConnectionFormDialog
        open={formOpen}
        onClose={() => setFormOpen(false)}
        editing={editing}
        returnFocusTo={addBtnRef}
        onSave={handleSave}
      />

      <ConnectionGrantsDialog
        connection={grantsTarget}
        open={Boolean(grantsTarget)}
        onClose={() => setGrantsTarget(null)}
      />

      <ModalDialog
        open={Boolean(deleteTarget)}
        onClose={() => setDeleteTarget(null)}
        title={deleteTarget ? `Delete “${deleteTarget.name}”?` : "Delete connection"}
        description="Saved credentials and user grants for this connection profile will be permanently removed. Your target database server will not be altered."
        size="sm"
      >
        <div className="space-y-4">
          {deleteError ? (
            <p role="alert" className="text-sm text-danger-fg">
              {deleteError}
            </p>
          ) : null}
          <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
            <Button variant="secondary" onClick={() => setDeleteTarget(null)}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              disabled={deleting}
              onClick={() => void handleConfirmDelete()}
            >
              {deleting ? "Deleting…" : "Delete connection"}
            </Button>
          </div>
        </div>
      </ModalDialog>
    </div>
  );
}
