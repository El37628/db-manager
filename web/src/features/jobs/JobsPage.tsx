import { useEffect, useRef, useState, type MouseEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlert, CircleCheck, Clock, Download, ListChecks, Square } from "lucide-react";
import { Badge, type BadgeProps } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { EmptyState, ErrorState, LoadingState } from "@/components/ui/state-panel";
import { ExportForm, ImportForm } from "@/features/jobs/TransferForms";
import { ApiClientError, jobPath, listJobs, requestJobCancellation, type JobList, type JobStatus, type JobView } from "@/lib/api/client";
import { useConnectionsQuery, useDocumentTitle } from "@/lib/api/queries";
import { formatBytes, formatNumber } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

const jobsKey = ["jobs", "list"] as const;
const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const kindLabels: Record<JobView["kind"], string> = {
  export_csv: "CSV export",
  export_jsonl: "JSON Lines export",
  export_sql: "SQL export",
  import_csv: "CSV import",
};
const statusLabels: Record<JobStatus, { label: string; icon: typeof Clock; tone: BadgeProps["tone"] }> = {
  queued: { label: "Queued", icon: Clock, tone: "neutral" },
  running: { label: "Running", icon: Clock, tone: "info" },
  completed: { label: "Completed", icon: CircleCheck, tone: "success" },
  failed: { label: "Failed", icon: CircleAlert, tone: "danger" },
  cancelled: { label: "Cancelled", icon: Square, tone: "neutral" },
  interrupted: { label: "Interrupted", icon: CircleAlert, tone: "warning" },
};

function isActive(job: JobView) {
  return job.status === "queued" || job.status === "running";
}

function useJobEvents(id: string | undefined) {
  const queryClient = useQueryClient();
  const announce = useWorkspaceStore((s) => s.announce);

  useEffect(() => {
    if (!id || typeof EventSource === "undefined") return;
    const events = new EventSource(jobPath(id, "/events"));
    let observing = true;

    async function onSnapshot(event: Event) {
      if (!(event instanceof MessageEvent) || typeof event.data !== "string") return;
      let snapshot: JobView;
      try {
        snapshot = JSON.parse(event.data) as JobView;
        if (snapshot.id !== id || !Object.hasOwn(statusLabels, snapshot.status)) return;
      } catch {
        return;
      }

      if (!isActive(snapshot)) {
        events.close();
        await queryClient.cancelQueries({ queryKey: jobsKey });
      }
      if (!observing) return;
      queryClient.setQueryData<JobList>(jobsKey, (old) => old && {
        ...old,
        jobs: old.jobs.map((job) => job.id === id ? snapshot : job),
      });
      if (!isActive(snapshot)) {
        announce(`${kindLabels[snapshot.kind]} ${statusLabels[snapshot.status].label.toLowerCase()}.`);
        void queryClient.invalidateQueries({ queryKey: jobsKey });
      }
    }

    events.addEventListener("job", onSnapshot);
    return () => {
      observing = false;
      events.close();
    };
  }, [id, queryClient, announce]);
}

function jobOptionsLabel(job: JobView) {
  switch (job.kind) {
    case "import_csv":
      return job.consistency === "partial" ? "Commit in batches" : "Single transaction";
    case "export_csv":
      return job.csv_mode === "spreadsheet" ? "Spreadsheet-safe CSV" : "Raw CSV";
    case "export_sql":
      return job.scope === "schema" ? "Table definition" : "Table definition and rows";
    default:
      return "All rows";
  }
}

function JobItem({ job, connectionName, onCancel, cancelPending }: {
  job: JobView;
  connectionName?: string;
  onCancel: (job: JobView, event: MouseEvent<HTMLButtonElement>) => void;
  cancelPending: boolean;
}) {
  const status = job.cancel_requested && isActive(job)
    ? { label: "Cancellation requested", icon: Square, tone: "warning" as const }
    : statusLabels[job.status];
  const StatusIcon = status.icon;
  const importing = job.kind === "import_csv";

  return (
    <li className="min-w-0 space-y-3 rounded-lg border border-line bg-surface p-4">
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-1">
          <h3 className="text-sm font-semibold text-ink">{kindLabels[job.kind]}</h3>
          <p className="min-w-0 text-sm text-ink-secondary [overflow-wrap:anywhere]">
            {connectionName && <><bdi>{connectionName}</bdi><span aria-hidden="true"> / </span></>}
            <bdi>{job.schema}.{job.table}</bdi>
          </p>
        </div>
        <Badge tone={status.tone}>
          <StatusIcon className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          {status.label}
        </Badge>
      </div>
      <dl className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-secondary tabular-nums">
        <div className="flex gap-1"><dt>Rows processed</dt><dd className="font-medium text-ink">{formatNumber(job.processed_rows)}</dd></div>
        <div className="flex gap-1"><dt>Data processed</dt><dd className="font-medium text-ink">{formatBytes(job.processed_bytes)}</dd></div>
        {importing && <>
          <div className="flex gap-1"><dt>Committed</dt><dd className="font-medium text-ink">{formatNumber(job.committed_rows)}</dd></div>
          <div className="flex gap-1"><dt>Rejected</dt><dd className="font-medium text-ink">{formatNumber(job.rejected_rows)}</dd></div>
        </>}
      </dl>
      <p className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-ink-secondary">
        <span>{jobOptionsLabel(job)}</span>
        <time dateTime={job.created_at} className="tabular-nums">{dateTime.format(new Date(job.created_at))}</time>
      </p>
      {job.error_message && <p className="text-sm text-ink-secondary [overflow-wrap:anywhere]">{job.error_message}</p>}
      {isActive(job) && !job.cancel_requested && (
        <Button onClick={(event) => onCancel(job, event)} disabled={cancelPending} className="max-sm:min-h-11">
          <Square className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          Cancel job
        </Button>
      )}
      {job.download_available && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <a href={jobPath(job.id, "/download")} download
            className="inline-flex min-h-9 items-center gap-2 text-sm font-medium text-accent-fg underline underline-offset-4 max-sm:min-h-11">
            <Download className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
            {importing ? "Download row errors" : "Download export"}
          </a>
          {job.expires_at && <p className="text-xs text-ink-secondary tabular-nums">
            Expires <time dateTime={job.expires_at}>{dateTime.format(new Date(job.expires_at))}</time>
          </p>}
        </div>
      )}
      {!job.download_available && job.expires_at && <p className="text-xs text-ink-secondary">Download unavailable</p>}
    </li>
  );
}

export function JobsPage() {
  useDocumentTitle("Jobs");
  const density = useWorkspaceStore((s) => s.density);
  const announce = useWorkspaceStore((s) => s.announce);
  const queryClient = useQueryClient();
  const connections = useConnectionsQuery();
  const query = useQuery({
    queryKey: jobsKey,
    queryFn: ({ signal }) => listJobs(signal),
    refetchInterval: ({ state }) => {
      if (state.data?.jobs.some(isActive)) return 5000;
      if (state.data?.jobs.some((job) => job.download_available)) return 30_000;
      return false;
    },
  });
  const rows = query.data?.jobs ?? [];
  useJobEvents(rows.find(isActive)?.id);

  const exportTrigger = useRef<HTMLButtonElement>(null);
  const importTrigger = useRef<HTMLButtonElement>(null);
  const cancellationTrigger = useRef<HTMLButtonElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [dialog, setDialog] = useState<"export" | "import">();
  const [cancelJob, setCancelJob] = useState<JobView>();
  const [cancelling, setCancelling] = useState(false);
  const [cancelError, setCancelError] = useState("");

  function onQueued(job: JobView) {
    setDialog(undefined);
    announce(`${kindLabels[job.kind]} queued.`);
    queryClient.setQueryData<JobList>(jobsKey, (old) => old && {
      ...old,
      jobs: [job, ...old.jobs.filter((existing) => existing.id !== job.id)],
    });
    void queryClient.invalidateQueries({ queryKey: jobsKey });
  }

  function openCancel(job: JobView, event: MouseEvent<HTMLButtonElement>) {
    cancellationTrigger.current = event.currentTarget;
    setCancelError("");
    setCancelJob(job);
  }

  async function confirmCancel() {
    if (!cancelJob || cancelling) return;
    setCancelling(true);
    try {
      const snapshot = await requestJobCancellation(cancelJob.id);
      queryClient.setQueryData<JobList>(jobsKey, (old) => old && {
        ...old,
        jobs: old.jobs.map((job) => job.id === snapshot.id ? snapshot : job),
      });
      setCancelJob(undefined);
      announce(snapshot.status === "cancelled" ? "Job cancelled." : "Job status updated.");
      heading.current?.focus();
      void queryClient.invalidateQueries({ queryKey: jobsKey });
    } catch (error) {
      setCancelError(error instanceof ApiClientError ? error.message : "Cancellation could not be sent. Refresh jobs and try again.");
    } finally {
      setCancelling(false);
    }
  }

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex min-w-0 flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 space-y-1">
          <h1 ref={heading} tabIndex={-1} className="text-balance text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            Background jobs
          </h1>
          <p className="max-w-[68ch] text-pretty text-sm leading-[1.55] text-ink-secondary">
            Transfer table data and track progress while you work in other tabs.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button ref={exportTrigger} onClick={() => setDialog("export")} variant={dialog ? "secondary" : "primary"} className="max-sm:min-h-11">New export</Button>
          <Button ref={importTrigger} onClick={() => setDialog("import")} className="max-sm:min-h-11">New import</Button>
        </div>
      </div>

      {query.isPending ? <LoadingState label="Loading jobs…" />
        : query.isError && !query.data ? <ErrorState title="Jobs could not load" description="Retry to see your recent transfers." onRetry={() => void query.refetch()} />
        : rows.length === 0 ? <EmptyState
          icon={<ListChecks className="size-4 shrink-0" strokeWidth={1.5} />}
          title="No jobs yet"
          description="Start an export or import to track the transfer here."
        /> : (
          <section aria-labelledby="recent-jobs" className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 id="recent-jobs" className="text-base font-semibold leading-[1.3]">Recent jobs</h2>
              <Button size="sm" onClick={() => void query.refetch()} className="max-sm:min-h-11">Refresh jobs</Button>
            </div>
            {query.isError && <p role="alert" className="text-sm text-danger-fg">Jobs could not refresh. Retry to see the latest progress.</p>}
            <ul className="space-y-2">
              {rows.map((job) => <JobItem key={job.id} job={job} onCancel={openCancel}
                connectionName={connections.data?.find(({ id }) => id === job.connection_id)?.name}
                cancelPending={cancelling && cancelJob?.id === job.id} />)}
            </ul>
          </section>
        )}

      <ModalDialog open={dialog === "export"} returnFocusTo={exportTrigger} onClose={() => setDialog(undefined)}
        title="Export table" description="Choose a table and a download format. Exports include all rows in the selected table.">
        <ExportForm onQueued={onQueued} />
      </ModalDialog>
      <ModalDialog open={dialog === "import"} returnFocusTo={importTrigger} onClose={() => setDialog(undefined)}
        title="Import CSV" description="Preview a CSV file and map its fields to a table before importing." size="lg">
        <ImportForm uploadLimit={query.data?.upload_limit} onQueued={onQueued} />
      </ModalDialog>
      <ModalDialog open={Boolean(cancelJob)} returnFocusTo={cancellationTrigger}
        onClose={() => { if (!cancelling) setCancelJob(undefined); }} title="Cancel job" size="sm">
        {cancelJob && <div className="space-y-4">
          <p className="text-sm text-ink-secondary [overflow-wrap:anywhere]">
            Stop the {kindLabels[cancelJob.kind].toLowerCase()} for <bdi>{cancelJob.schema}.{cancelJob.table}</bdi>.
            {cancelJob.kind === "import_csv" && " Rows already committed will remain in the table."}
          </p>
          {cancelError && <p role="alert" className="text-sm text-danger-fg">{cancelError}</p>}
          <div className="flex flex-wrap gap-2">
            <Button className="max-sm:min-h-11" disabled={cancelling} onClick={() => setCancelJob(undefined)}>Keep job running</Button>
            <Button className="max-sm:min-h-11" variant="destructive" disabled={cancelling} onClick={() => void confirmCancel()}>
              {cancelling ? "Requesting cancellation…" : "Cancel job"}
            </Button>
          </div>
        </div>}
      </ModalDialog>
    </div>
  );
}
