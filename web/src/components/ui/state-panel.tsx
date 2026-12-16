import * as React from "react";
import { AlertCircle, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";

export function EmptyState({
  icon,
  title,
  description,
  action,
  className,
}: {
  icon: React.ReactNode;
  title: string;
  description: string;
  action?: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-col items-start gap-3 rounded-lg border border-line bg-surface p-5 text-start",
        className,
      )}
    >
      <div
        aria-hidden="true"
        className="flex size-9 shrink-0 items-center justify-center rounded-md border border-line bg-subtle text-ink-secondary"
      >
        {icon}
      </div>
      <div className="min-w-0 space-y-1">
        <h2 className="text-base font-semibold leading-[1.3] text-ink">{title}</h2>
        <p className="text-sm leading-[1.55] text-ink-secondary max-w-[65ch]">{description}</p>
      </div>
      {action ? <div className="pt-1">{action}</div> : null}
    </div>
  );
}

export function LoadingState({ label = "Loading workspace data…" }: { label?: string }) {
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex flex-col gap-3 rounded-lg border border-line bg-surface p-5"
    >
      <span className="text-sm font-medium text-ink-secondary">{label}</span>
      <Skeleton className="h-4 w-48" />
      <Skeleton className="h-4 w-full max-w-md" />
      <Skeleton className="h-4 w-64" />
    </div>
  );
}

export function ErrorState({
  title,
  description,
  requestId,
  onRetry,
}: {
  title: string;
  description: string;
  requestId?: string;
  onRetry?: () => void;
}) {
  return (
    <div
      role="alert"
      className="flex flex-col items-start gap-3 rounded-lg border border-line bg-surface p-5"
    >
      <div className="flex items-center gap-2 text-danger-fg">
        <AlertCircle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
        <h2 className="text-base font-semibold leading-[1.3]">{title}</h2>
      </div>
      <p className="text-sm leading-[1.55] text-ink-secondary max-w-[65ch]">{description}</p>
      {requestId ? (
        <p className="font-mono text-xs text-ink-muted tabular-nums break-all">
          Request ID: <bdi>{requestId}</bdi>
        </p>
      ) : null}
      {onRetry ? (
        <Button variant="secondary" size="sm" onClick={onRetry}>
          <RefreshCw className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          Retry check
        </Button>
      ) : null}
    </div>
  );
}
