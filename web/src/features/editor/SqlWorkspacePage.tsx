import { Lock, TerminalSquare } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/state-panel";
import { useDocumentTitle } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function SqlWorkspacePage() {
  useDocumentTitle("SQL Workspace");
  const navigate = useNavigate();
  const density = useWorkspaceStore((s) => s.density);

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            SQL workspace
          </h1>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            Bounded single-statement SQL execution with streaming NDJSON results and explicit cancellation.
          </p>
        </div>
        <Badge tone="warning">
          <Lock className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          <span>Activates in Phase 4</span>
        </Badge>
      </div>

      <EmptyState
        icon={<TerminalSquare className="size-4 shrink-0" strokeWidth={1.5} />}
        title="SQL editor not yet enabled"
        description="Lazy-loaded Monaco editing, dialect-aware completion, and least-privileged query execution become available in Phase 4 after database authentication and pools are verified."
        action={
          <Button variant="primary" onClick={() => navigate("/")}>
            Return to workspace
          </Button>
        }
      />
    </div>
  );
}
