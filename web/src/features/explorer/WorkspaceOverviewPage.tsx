import {
  ArrowRight,
  CheckCircle2,
  Clock,
  RefreshCw,
  Server,
  ShieldCheck,
} from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import { ApiClientError } from "@/lib/api/client";
import {
  useAuthMeQuery,
  useConnectionsQuery,
  useDocumentTitle,
  useHealthQuery,
  useReadinessQuery,
} from "@/lib/api/queries";
import { formatNumber } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

interface PhaseModule {
  phase: string;
  name: string;
  scope: string;
}

const PHASE_MODULES: PhaseModule[] = [
  {
    phase: "Phase 1",
    name: "Foundation & workspace shell",
    scope: "Embedded React SPA, typed config, redacted logging, internal SQLite migrations",
  },
  {
    phase: "Phase 2",
    name: "Authentication & connections",
    scope: "Argon2id sign-in, encrypted connection profiles, verified TLS, lazy schema tree",
  },
  {
    phase: "Phase 3",
    name: "Table browser",
    scope: "Keyset pagination, virtualized data grid, bounded cell previews, explicit counts",
  },
  {
    phase: "Phase 4",
    name: "SQL workspace",
    scope: "SQL editor, bounded single-statement execution, cancellation",
  },
  {
    phase: "Phase 5",
    name: "Record editing & schema ops",
    scope: "Separate write identity, optimistic concurrency checks, target-bound confirmations",
  },
  {
    phase: "Phase 6",
    name: "Import & export jobs",
    scope: "Streaming CSV/JSONL/SQL exports, mapped CSV imports, SSE progress tracking",
  },
  {
    phase: "Phase 7",
    name: "Operational readiness",
    scope: "Administrator diagnostics, bounded request admission and on-demand workspace views",
  },
  {
    phase: "Phase 8",
    name: "Release hardening",
    scope: "Deployment controls, container packaging and application state recovery",
  },
];

export function WorkspaceOverviewPage() {
  useDocumentTitle("Workspace");
  const navigate = useNavigate();
  const announce = useWorkspaceStore((s) => s.announce);
  const density = useWorkspaceStore((s) => s.density);

  const meQuery = useAuthMeQuery(true);
  const connectionsQuery = useConnectionsQuery(true);
  const healthQuery = useHealthQuery();
  const readinessQuery = useReadinessQuery();

  const handleRefresh = async () => {
    await Promise.all([healthQuery.refetch(), readinessQuery.refetch()]);
    announce("System readiness status refreshed");
  };

  const isLoading = healthQuery.isPending || readinessQuery.isPending;
  const firstError = healthQuery.error ?? readinessQuery.error;
  const isFetching = healthQuery.isFetching || readinessQuery.isFetching;

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1.5">
          <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            Database workspace
          </h1>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            Signed in as <bdi className="font-medium text-ink">{meQuery.data?.user.username ?? "operator"}</bdi> ({meQuery.data?.user.role ?? "viewer"}). Manage MySQL and MariaDB profiles and explore schema metadata safely without automatic row counts.
          </p>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button variant="primary" onClick={() => navigate("/connections")}>
            Open connections
            <ArrowRight className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          </Button>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader className="gap-3">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
              <div className="min-w-0 space-y-1">
                <CardTitle>Backend readiness</CardTitle>
                <CardDescription>
                  Live probe against internal SQLite storage and embedded Go HTTP endpoints.
                </CardDescription>
              </div>
              <Button
                variant="secondary"
                size="sm"
                onClick={handleRefresh}
                disabled={isFetching}
              >
                <RefreshCw
                  className={isFetching ? "size-3.5 shrink-0 animate-spin" : "size-3.5 shrink-0"}
                  strokeWidth={1.5}
                  aria-hidden="true"
                />
                Refresh status
              </Button>
            </div>
          </CardHeader>
          <CardContent>
            {isLoading ? (
              <LoadingState label="Checking backend health and SQLite readiness…" />
            ) : firstError ? (
              <ErrorState
                title="Unable to verify backend readiness"
                description={
                  firstError instanceof ApiClientError
                    ? firstError.message
                    : "The server did not respond to the readiness probe. Confirm the Go process is running and retry."
                }
                requestId={firstError instanceof ApiClientError ? firstError.requestId : undefined}
                onRetry={handleRefresh}
              />
            ) : (
              <dl className="grid grid-cols-2 gap-3 rounded-md border border-line bg-subtle p-3 sm:grid-cols-4">
                <div className="min-w-0 space-y-1">
                  <dt className="text-xs text-ink-secondary">Process</dt>
                  <dd className="flex items-center gap-1.5 text-sm font-medium text-ink">
                    <CheckCircle2
                      className="size-4 shrink-0 text-success-fg"
                      strokeWidth={1.5}
                      aria-hidden="true"
                    />
                    <span>{healthQuery.data?.status === "ok" ? "Healthy" : "Unknown"}</span>
                  </dd>
                </div>
                <div className="min-w-0 space-y-1">
                  <dt className="text-xs text-ink-secondary">Internal SQLite</dt>
                  <dd className="text-sm font-medium text-ink">
                    {readinessQuery.data?.storage === "ok" ? "Ready" : "Unavailable"}
                  </dd>
                </div>
                <div className="min-w-0 space-y-1">
                  <dt className="text-xs text-ink-secondary">Connections</dt>
                  <dd className="font-mono text-sm font-medium text-ink tabular-nums">
                    {connectionsQuery.data ? formatNumber(connectionsQuery.data.length) : "—"}
                  </dd>
                </div>
                <div className="min-w-0 space-y-1">
                  <dt className="text-xs text-ink-secondary">Active phase</dt>
                  <dd className="font-mono text-sm font-medium text-ink tabular-nums">
                    {healthQuery.data?.phase ?? "—"}
                  </dd>
                </div>
              </dl>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Production safety posture</CardTitle>
            <CardDescription>
              Authentication, outbound allowlists, and privileges-aware schema discovery are enforced server-side.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex items-start gap-3 rounded-md border border-line bg-subtle p-3">
              <ShieldCheck
                className="mt-0.5 size-4 shrink-0 text-success-fg"
                strokeWidth={1.5}
                aria-hidden="true"
              />
              <div className="min-w-0 space-y-1">
                <p className="text-sm font-medium text-ink">Authenticated & CSRF-protected API</p>
                <p className="text-xs leading-[1.5] text-ink-secondary">
                  Server-side sessions, AES-GCM credential encryption, and outbound network policies isolate target database access.
                </p>
              </div>
            </div>
            <div className="flex items-start gap-3 rounded-md border border-line bg-subtle p-3">
              <Server
                className="mt-0.5 size-4 shrink-0 text-ink-secondary"
                strokeWidth={1.5}
                aria-hidden="true"
              />
              <div className="min-w-0 space-y-1">
                <p className="text-sm font-medium text-ink">Zero automatic full-table counts</p>
                <p className="text-xs leading-[1.5] text-ink-secondary">
                  Schema exploration reads information_schema metadata only without scanning table contents.
                </p>
              </div>
            </div>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Implementation rollout</CardTitle>
          <CardDescription>
            The running server reports which phases are available.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <ul className="divide-y divide-line rounded-md border border-line">
            {PHASE_MODULES.map((mod, index) => (
              <li
                key={mod.phase}
                className="flex flex-col gap-2 p-3 sm:flex-row sm:items-center sm:justify-between"
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-xs font-medium text-ink-secondary tabular-nums">
                      {mod.phase}
                    </span>
                    <span className="text-sm font-medium text-ink">{mod.name}</span>
                  </div>
                  <p className="text-xs leading-[1.5] text-ink-secondary">{mod.scope}</p>
                </div>
                {(healthQuery.data?.phase ?? 0) > index ? (
                  <Badge tone="success">
                    <CheckCircle2 className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    <span>Active</span>
                  </Badge>
                ) : (
                  <Badge tone="neutral">
                    <Clock className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    <span>Scheduled</span>
                  </Badge>
                )}
              </li>
            ))}
          </ul>
        </CardContent>
      </Card>
    </div>
  );
}
