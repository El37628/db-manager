import { lazy } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { NotFoundPage } from "@/app/NotFoundPage";
import { WorkspaceLayout } from "@/app/WorkspaceLayout";
import { AuthGate } from "@/features/auth/AuthGate";
import { WorkspaceOverviewPage } from "@/features/explorer/WorkspaceOverviewPage";
import { createAppQueryClient } from "@/lib/api/queries";

const TableWorkspacePage = lazy(() => import("@/features/browse/TableWorkspacePage").then((module) => ({ default: module.TableWorkspacePage })));
const ConnectionsPage = lazy(() => import("@/features/connections/ConnectionsPage").then((module) => ({ default: module.ConnectionsPage })));
const SqlWorkspacePage = lazy(() => import("@/features/editor/SqlWorkspacePage").then((module) => ({ default: module.SqlWorkspacePage })));
const SettingsPage = lazy(() => import("@/features/settings/SettingsPage").then((module) => ({ default: module.SettingsPage })));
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
