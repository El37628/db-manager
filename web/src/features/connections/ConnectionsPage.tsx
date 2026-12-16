import { Lock, Server } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/state-panel";
import { useDocumentTitle } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function ConnectionsPage() {
  useDocumentTitle("Connections");
  const navigate = useNavigate();
  const density = useWorkspaceStore((s) => s.density);

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            Connections
          </h1>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            Manage MySQL 8.0/8.4 and MariaDB 10.11/11.4 connection profiles with explicit network allowlists and TLS verification.
          </p>
        </div>
        <Badge tone="warning">
          <Lock className="size-3 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          <span>Activates in Phase 2</span>
        </Badge>
      </div>

      <EmptyState
        icon={<Server className="size-4 shrink-0" strokeWidth={1.5} />}
        title="No database connections configured"
        description="Connection creation and target database pooling are intentionally disabled in Phase 1 until Argon2id authentication, CSRF protection, and AES-GCM master-key encryption are active in Phase 2."
        action={
          <Button variant="primary" onClick={() => navigate("/settings")}>
            Inspect system readiness
          </Button>
        }
      />

      <Card>
        <CardHeader>
          <CardTitle>Connection security guarantees</CardTitle>
          <CardDescription>
            Safeguards enforced once connection management unlocks.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <ul className="grid grid-cols-1 gap-3 sm:grid-cols-3 text-xs leading-[1.5] text-ink-secondary">
            <li className="rounded-md border border-line bg-subtle p-3 space-y-1">
              <span className="block font-medium text-ink">Encrypted credentials</span>
              <span>Optional saved passwords encrypted with AES-GCM via external master key.</span>
            </li>
            <li className="rounded-md border border-line bg-subtle p-3 space-y-1">
              <span className="block font-medium text-ink">Verified TLS</span>
              <span>Certificate verification enabled by default; no permissive auth fallbacks.</span>
            </li>
            <li className="rounded-md border border-line bg-subtle p-3 space-y-1">
              <span className="block font-medium text-ink">Outbound allowlists</span>
              <span>Blocks loopback, cloud metadata, and unauthorized private hosts.</span>
            </li>
          </ul>
        </CardContent>
      </Card>
    </div>
  );
}
