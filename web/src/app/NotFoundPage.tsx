import { Compass } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/state-panel";
import { useDocumentTitle } from "@/lib/api/queries";

export function NotFoundPage() {
  useDocumentTitle("Page not found");
  const navigate = useNavigate();

  return (
    <div className="space-y-4">
      <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
        Page not found
      </h1>
      <EmptyState
        icon={<Compass className="size-4 shrink-0" strokeWidth={1.5} />}
        title="This workspace view does not exist"
        description="The address you opened does not match an active workspace route. Return to the main workspace to continue."
        action={
          <Button variant="primary" onClick={() => navigate("/")}>
            Return to workspace
          </Button>
        }
      />
    </div>
  );
}
