import { ListChecks, Lock } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/state-panel";
import { useDocumentTitle } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function JobsPage() {
  useDocumentTitle("Jobs");
  const navigate = useNavigate();
  const density = useWorkspaceStore((s) => s.density);

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            Background jobs
          </h1>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            Monitor bounded CSV, JSON Lines, and SQL exports alongside batched CSV imports without blocking interactive browsing.
          </p>
        </div>
        <Badge tone="warning">
          <Lock className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          <span>Activates in Phase 6</span>
        </Badge>
      </div>

      <EmptyState
        icon={<ListChecks className="size-4 shrink-0" strokeWidth={1.5} />}
        title="No background jobs queued"
        description="Bounded export spools, import pipelines, and SSE progress streams activate in Phase 6 using dedicated non-interactive connection pools."
        action={
          <Button variant="primary" onClick={() => navigate("/")}>
            Return to workspace
          </Button>
        }
      />
    </div>
  );
}
