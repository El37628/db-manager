import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Outlet } from "react-router-dom";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import { LoginPage } from "@/features/auth/LoginPage";
import { SetupPage } from "@/features/auth/SetupPage";
import { ApiClientError } from "@/lib/api/client";
import { useAuthMeQuery, useAuthStatusQuery } from "@/lib/api/queries";
import { useSqlWorkspaceStore } from "@/stores/sql-workspace-store";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function AuthGate() {
  const queryClient = useQueryClient();
  const resetSessionUI = useWorkspaceStore((s) => s.resetSessionUI);
  const resetSqlSessionUI = useSqlWorkspaceStore((s) => s.resetSessionUI);
  const initSqlUserScope = useSqlWorkspaceStore((s) => s.initUserScope);
  const statusQuery = useAuthStatusQuery();
  const bootstrapped = statusQuery.data?.bootstrapped ?? false;
  const meQuery = useAuthMeQuery(Boolean(statusQuery.data?.bootstrapped));
  const currentUserId = meQuery.data?.user?.id ?? null;
  const isAuthenticated = Boolean(currentUserId);

  React.useEffect(() => {
    if (!isAuthenticated) {
      resetSessionUI();
      resetSqlSessionUI();
      queryClient.removeQueries({
        predicate: (q) => q.queryKey[0] !== "auth" && q.queryKey[0] !== "system",
      });
      return;
    }
    if (currentUserId) {
      initSqlUserScope(currentUserId);
    }
  }, [isAuthenticated, currentUserId, queryClient, resetSessionUI, resetSqlSessionUI, initSqlUserScope]);

  if (statusQuery.isPending) {
    return (
      <main id="main-content" className="flex min-h-dvh w-full items-center justify-center bg-canvas p-4">
        <div className="w-full max-w-md">
          <LoadingState label="Checking instance authentication status…" />
        </div>
      </main>
    );
  }

  if (statusQuery.isError) {
    return (
      <main id="main-content" className="flex min-h-dvh w-full items-center justify-center bg-canvas p-4">
        <div className="w-full max-w-md">
          <ErrorState
            title="Unable to verify authentication status"
            description={
              statusQuery.error instanceof ApiClientError
                ? statusQuery.error.message
                : "Could not reach /api/v1/auth/status. Check that the server is running and retry."
            }
            requestId={
              statusQuery.error instanceof ApiClientError ? statusQuery.error.requestId : undefined
            }
            onRetry={() => void statusQuery.refetch()}
          />
        </div>
      </main>
    );
  }

  if (!bootstrapped) {
    return <SetupPage />;
  }

  if (meQuery.isPending) {
    return (
      <main id="main-content" className="flex min-h-dvh w-full items-center justify-center bg-canvas p-4">
        <div className="w-full max-w-md">
          <LoadingState label="Verifying active session…" />
        </div>
      </main>
    );
  }

  if (meQuery.isError || !meQuery.data?.user) {
    return <LoginPage databaseServers={statusQuery.data?.database_servers} />;
  }

  return <Outlet />;
}
