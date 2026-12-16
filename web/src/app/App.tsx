import { lazy, Suspense } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { NotFoundPage } from "@/app/NotFoundPage";
import { WorkspaceLayout } from "@/app/WorkspaceLayout";
import { AuthGate } from "@/features/auth/AuthGate";
import { TableWorkspacePage } from "@/features/browse/TableWorkspacePage";
import { ConnectionsPage } from "@/features/connections/ConnectionsPage";
import { SqlWorkspacePage } from "@/features/editor/SqlWorkspacePage";
import { WorkspaceOverviewPage } from "@/features/explorer/WorkspaceOverviewPage";
import { LoadingState } from "@/components/ui/state-panel";
import { SettingsPage } from "@/features/settings/SettingsPage";
import { createAppQueryClient } from "@/lib/api/queries";

const JobsPage = lazy(() => import("@/features/jobs/JobsPage").then((module) => ({ default: module.JobsPage })));

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<AuthGate />}>
        <Route element={<WorkspaceLayout />}>
          <Route index element={<WorkspaceOverviewPage />} />
          <Route path="connections" element={<ConnectionsPage />} />
          <Route
            path="connections/:connectionId/schemas/:schema/tables/:table"
            element={<TableWorkspacePage />}
          />
          <Route path="sql" element={<SqlWorkspacePage />} />
          <Route path="jobs" element={<Suspense fallback={<LoadingState label="Loading jobs…" />}><JobsPage /></Suspense>} />
          <Route path="settings" element={<SettingsPage />} />
          <Route path="*" element={<NotFoundPage />} />
        </Route>
      </Route>
    </Routes>
  );
}

const defaultQueryClient = createAppQueryClient();

export function App() {
  return (
    <QueryClientProvider client={defaultQueryClient}>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
    </QueryClientProvider>
  );
}
