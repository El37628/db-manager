import { QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { NotFoundPage } from "@/app/NotFoundPage";
import { WorkspaceLayout } from "@/app/WorkspaceLayout";
import { AuthGate } from "@/features/auth/AuthGate";
import { ConnectionsPage } from "@/features/connections/ConnectionsPage";
import { SqlWorkspacePage } from "@/features/editor/SqlWorkspacePage";
import { TableStructurePage } from "@/features/explorer/TableStructurePage";
import { WorkspaceOverviewPage } from "@/features/explorer/WorkspaceOverviewPage";
import { JobsPage } from "@/features/jobs/JobsPage";
import { SettingsPage } from "@/features/settings/SettingsPage";
import { createAppQueryClient } from "@/lib/api/queries";

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<AuthGate />}>
        <Route element={<WorkspaceLayout />}>
          <Route index element={<WorkspaceOverviewPage />} />
          <Route path="connections" element={<ConnectionsPage />} />
          <Route
            path="connections/:connectionId/schemas/:schema/tables/:table"
            element={<TableStructurePage />}
          />
          <Route path="sql" element={<SqlWorkspacePage />} />
          <Route path="jobs" element={<JobsPage />} />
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
