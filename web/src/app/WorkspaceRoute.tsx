import { Component, Suspense, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";

export class WorkspaceRoute extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    if (this.state.failed) {
      return (
        <div className="space-y-3">
          <ErrorState title="Workspace view could not load" description="Reload the page to load the current version." />
          <Button onClick={() => window.location.reload()}>Reload workspace</Button>
        </div>
      );
    }

    return (
      <Suspense fallback={<LoadingState label="Loading workspace view…" />}>
        {this.props.children}
      </Suspense>
    );
  }
}
