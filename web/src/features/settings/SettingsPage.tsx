import { CheckCircle2, RefreshCw, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import { AdminAccessPanel } from "@/features/settings/AdminAccessPanel";
import { ApiClientError } from "@/lib/api/client";
import { useAuthMeQuery, useDocumentTitle, useHealthQuery, useReadinessQuery } from "@/lib/api/queries";
import type { ThemePreference } from "@/lib/theme";
import { cn } from "@/lib/utils";
import { type DensityMode, useWorkspaceStore } from "@/stores/workspace-store";

const THEME_OPTIONS: Array<{ value: ThemePreference; label: string; hint: string }> = [
  { value: "light", label: "Light", hint: "High-clarity slate surface for bright rooms" },
  { value: "dark", label: "Dark", hint: "Low-glare dark workspace for extended sessions" },
  { value: "system", label: "System", hint: "Follow operating system color preference" },
];

const DENSITY_OPTIONS: Array<{ value: DensityMode; label: string; hint: string }> = [
  { value: "comfortable", label: "Comfortable", hint: "Balanced workspace spacing and control height" },
  { value: "compact", label: "Compact", hint: "Tighter padding for dense multi-panel views" },
];

export function SettingsPage() {
  useDocumentTitle("Settings");

  const themePreference = useWorkspaceStore((s) => s.themePreference);
  const density = useWorkspaceStore((s) => s.density);
  const setThemePreference = useWorkspaceStore((s) => s.setThemePreference);
  const setDensity = useWorkspaceStore((s) => s.setDensity);
  const resetLayout = useWorkspaceStore((s) => s.resetLayout);
  const announce = useWorkspaceStore((s) => s.announce);

  const meQuery = useAuthMeQuery(true);
  const healthQuery = useHealthQuery();
  const readinessQuery = useReadinessQuery();

  const handleRefresh = async () => {
    await Promise.all([healthQuery.refetch(), readinessQuery.refetch()]);
    announce("API diagnostics refreshed");
  };

  const isLoading = healthQuery.isPending || readinessQuery.isPending;
  const firstError = healthQuery.error ?? readinessQuery.error;
  const isFetching = healthQuery.isFetching || readinessQuery.isFetching;

  return (
    <div className={density === "compact" ? "space-y-4" : "space-y-6"}>
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-1">
          <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
            Settings
          </h1>
          <p className="text-sm leading-[1.55] text-ink-secondary max-w-[68ch]">
            Configure workspace appearance, interface density, and inspect local service readiness.
          </p>
        </div>

        <Button variant="primary" onClick={handleRefresh} disabled={isFetching}>
          <RefreshCw
            className={isFetching ? "size-4 shrink-0 animate-spin" : "size-4 shrink-0"}
            strokeWidth={1.5}
            aria-hidden="true"
          />
          Refresh checks
        </Button>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>Appearance & density</CardTitle>
            <CardDescription>
              Preferences apply immediately to this browser session.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-5">
            <fieldset className="space-y-2.5">
              <legend className="text-sm font-medium text-ink">Color theme</legend>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                {THEME_OPTIONS.map((opt) => {
                  const selected = themePreference === opt.value;
                  return (
                    <label
                      key={opt.value}
                      className={cn(
                        "flex cursor-pointer flex-col gap-1 rounded-md border p-3 transition-[background-color,border-color] duration-150 ease-out has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-focus",
                        selected
                          ? "border-accent bg-accent-tint"
                          : "border-line bg-surface hover:bg-hover",
                      )}
                    >
                      <span className="flex items-center gap-2 text-sm font-medium text-ink">
                        <input
                          type="radio"
                          name="themePreference"
                          value={opt.value}
                          checked={selected}
                          onChange={() => setThemePreference(opt.value)}
                          className="accent-accent"
                        />
                        {opt.label}
                      </span>
                      <span className="text-xs leading-[1.45] text-ink-secondary">{opt.hint}</span>
                    </label>
                  );
                })}
              </div>
            </fieldset>

            <fieldset className="space-y-2.5">
              <legend className="text-sm font-medium text-ink">Interface density</legend>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {DENSITY_OPTIONS.map((opt) => {
                  const selected = density === opt.value;
                  return (
                    <label
                      key={opt.value}
                      className={cn(
                        "flex cursor-pointer flex-col gap-1 rounded-md border p-3 transition-[background-color,border-color] duration-150 ease-out has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-focus",
                        selected
                          ? "border-accent bg-accent-tint"
                          : "border-line bg-surface hover:bg-hover",
                      )}
                    >
                      <span className="flex items-center gap-2 text-sm font-medium text-ink">
                        <input
                          type="radio"
                          name="workspaceDensity"
                          value={opt.value}
                          checked={selected}
                          onChange={() => setDensity(opt.value)}
                          className="accent-accent"
                        />
                        {opt.label}
                      </span>
                      <span className="text-xs leading-[1.45] text-ink-secondary">{opt.hint}</span>
                    </label>
                  );
                })}
              </div>
            </fieldset>

            <div>
              <Button variant="secondary" size="sm" onClick={resetLayout}>
                <RotateCcw className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                Reset layout defaults
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>System diagnostics</CardTitle>
            <CardDescription>
              Non-secret health and storage status returned by the Go server.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {isLoading ? (
              <LoadingState label="Fetching server diagnostics…" />
            ) : firstError ? (
              <ErrorState
                title="Diagnostics check failed"
                description={
                  firstError instanceof ApiClientError
                    ? firstError.message
                    : "Could not reach /api/v1/health or /api/v1/ready."
                }
                requestId={firstError instanceof ApiClientError ? firstError.requestId : undefined}
                onRetry={handleRefresh}
              />
            ) : (
              <ul className="divide-y divide-line rounded-md border border-line">
                <li className="flex items-center justify-between gap-3 p-3">
                  <span className="font-mono text-xs text-ink-secondary">/api/v1/health</span>
                  <span className="flex items-center gap-1.5 text-xs font-medium text-success-fg">
                    <CheckCircle2 className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    <span className="tabular-nums">
                      ok (phase {healthQuery.data?.phase}, v{healthQuery.data?.version})
                    </span>
                  </span>
                </li>
                <li className="flex items-center justify-between gap-3 p-3">
                  <span className="font-mono text-xs text-ink-secondary">/api/v1/ready</span>
                  <span className="flex items-center gap-1.5 text-xs font-medium text-success-fg">
                    <CheckCircle2 className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    <span>
                      {readinessQuery.data?.status} (sqlite: {readinessQuery.data?.storage})
                    </span>
                  </span>
                </li>
              </ul>
            )}
          </CardContent>
        </Card>
      </div>

      {meQuery.data?.user.role === "admin" ? <AdminAccessPanel /> : null}
    </div>
  );
}
