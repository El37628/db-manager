import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Database, Moon, Sun } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { ApiClientError, loginUser, type DatabaseLoginServer } from "@/lib/api/client";
import { AUTH_ME_QUERY_KEY, useDocumentTitle } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

interface LoginErrors {
  databaseServer?: string;
  username?: string;
  password?: string;
  server?: string;
  requestId?: string;
}

export function LoginPage({ databaseServers }: { databaseServers?: DatabaseLoginServer[] }) {
  useDocumentTitle("Sign in");
  const queryClient = useQueryClient();
  const resolvedTheme = useWorkspaceStore((s) => s.resolvedTheme);
  const toggleTheme = useWorkspaceStore((s) => s.toggleTheme);

  const [selectedServerId, setSelectedServerId] = React.useState("");
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);
  const [errors, setErrors] = React.useState<LoginErrors>({});

  const databaseServerRef = React.useRef<HTMLSelectElement | null>(null);
  const usernameRef = React.useRef<HTMLInputElement | null>(null);
  const passwordRef = React.useRef<HTMLInputElement | null>(null);

  const usesDatabaseCredentials = databaseServers !== undefined;
  const serverId = databaseServers?.length === 1
    ? databaseServers[0]?.id ?? ""
    : selectedServerId;

  const handleSubmit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();

    if (submitting) return;

    const submittedUsername = usesDatabaseCredentials ? username : username.trim();
    const nextErrors: LoginErrors = {};
    if (databaseServers && !databaseServers.some((server) => server.id === serverId)) {
      nextErrors.databaseServer = databaseServers.length > 0
        ? "Choose a database server."
        : "No database servers are available. Contact your administrator.";
    }
    if (!submittedUsername.trim()) {
      nextErrors.username = usesDatabaseCredentials ? "Enter your database username." : "Enter your username.";
    } else if (usesDatabaseCredentials && Array.from(submittedUsername).length > 80) {
      nextErrors.username = "Enter a database username of 80 characters or fewer.";
    }
    if (!password) {
      nextErrors.password = usesDatabaseCredentials ? "Enter your database password." : "Enter your password.";
    }
    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.databaseServer) {
        databaseServerRef.current?.focus();
      } else if (nextErrors.username) {
        usernameRef.current?.focus();
      } else if (nextErrors.password) {
        passwordRef.current?.focus();
      }
      return;
    }

    setSubmitting(true);
    setErrors({});
    try {
      const res = await loginUser({
        username: submittedUsername,
        password,
        server_id: usesDatabaseCredentials ? serverId : undefined,
      });
      if (usesDatabaseCredentials) {
        queryClient.removeQueries({
          predicate: (query) => query.queryKey[0] !== "auth" && query.queryKey[0] !== "system",
        });
      }
      queryClient.setQueryData(AUTH_ME_QUERY_KEY, res);
    } catch (err) {
      if (err instanceof ApiClientError) {
        setErrors({ server: err.message, requestId: err.requestId });
      } else {
        setErrors({
          server: "Unable to reach the server. Check your connection and try again.",
        });
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="flex min-h-dvh w-full flex-col bg-canvas text-ink">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:start-2 focus:z-50 focus:rounded-md focus:bg-accent focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-accent-ink"
      >
        Skip to main content
      </a>

      <header className="flex h-12 w-full items-center justify-between border-b border-line bg-surface px-4">
        <div className="flex items-center gap-2">
          <Database className="size-4 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
          <span className="text-sm font-semibold tracking-[-0.01em]">DB Manager</span>
        </div>
        <Button
          variant="ghost"
          size="icon"
          aria-label={resolvedTheme === "dark" ? "Switch to light theme" : "Switch to dark theme"}
          onClick={toggleTheme}
        >
          {resolvedTheme === "dark" ? (
            <Sun className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          ) : (
            <Moon className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          )}
        </Button>
      </header>

      <main id="main-content" tabIndex={-1} className="flex flex-1 items-center justify-center p-4 sm:p-6 outline-none">
        <div className="w-full max-w-md space-y-4">
          <div className="space-y-1">
            <h1 className="text-[1.375rem] font-semibold leading-[1.25] tracking-[-0.015em] text-ink">
              Sign in to DB Manager
            </h1>
            <p className="text-sm leading-[1.55] text-ink-secondary">
              {usesDatabaseCredentials
                ? "Choose a server and enter your database credentials."
                : "Enter your account credentials to access authorized database connections."}
            </p>
          </div>

          <Card>
            <CardHeader>
              <CardTitle>Session sign in</CardTitle>
              <CardDescription>
                Sessions expire automatically after inactivity.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form onSubmit={handleSubmit} noValidate className="space-y-4">
                {errors.server ? (
                  <div
                    role="alert"
                    className="rounded-md border border-line bg-danger-bg p-3 text-danger-fg space-y-1"
                  >
                    <div className="flex items-center gap-2 text-sm font-medium">
                      <AlertCircle className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                      <span>{errors.server}</span>
                    </div>
                    {errors.requestId ? (
                      <p className="font-mono text-xs tabular-nums">
                        Request ID: <bdi>{errors.requestId}</bdi>
                      </p>
                    ) : null}
                  </div>
                ) : null}

                {databaseServers && (
                  <div className="space-y-1.5">
                    <Label htmlFor="login-database-server">Database server</Label>
                    <Select
                      ref={databaseServerRef}
                      id="login-database-server"
                      name="server_id"
                      value={serverId}
                      onChange={(event) => setSelectedServerId(event.target.value)}
                      aria-invalid={Boolean(errors.databaseServer)}
                      aria-describedby={errors.databaseServer ? "login-database-server-error" : undefined}
                      className="max-sm:min-h-11"
                    >
                      {databaseServers.length !== 1 && (
                        <option value="">{databaseServers.length ? "Choose a server" : "No servers available"}</option>
                      )}
                      {databaseServers.map((server) => (
                        <option key={server.id} value={server.id}>{server.name}</option>
                      ))}
                    </Select>
                    {errors.databaseServer && (
                      <p id="login-database-server-error" className="text-xs text-danger-fg">{errors.databaseServer}</p>
                    )}
                  </div>
                )}

                <div className="space-y-1.5">
                  <Label htmlFor="login-username">{usesDatabaseCredentials ? "Database username" : "Username"}</Label>
                  <Input
                    ref={usernameRef}
                    id="login-username"
                    name="username"
                    type="text"
                    autoComplete="username"
                    className={usesDatabaseCredentials ? "max-sm:min-h-11" : undefined}
                    autoCapitalize={usesDatabaseCredentials ? "none" : undefined}
                    autoCorrect={usesDatabaseCredentials ? "off" : undefined}
                    spellCheck={usesDatabaseCredentials ? false : undefined}
                    placeholder={usesDatabaseCredentials ? undefined : "e.g. admin"}
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    aria-invalid={Boolean(errors.username)}
                    aria-describedby={errors.username ? "login-username-error" : undefined}
                  />
                  {errors.username ? (
                    <p id="login-username-error" className="text-xs text-danger-fg">
                      {errors.username}
                    </p>
                  ) : null}
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="login-password">{usesDatabaseCredentials ? "Database password" : "Password"}</Label>
                  <Input
                    ref={passwordRef}
                    id="login-password"
                    name="password"
                    type="password"
                    autoComplete="current-password"
                    className={usesDatabaseCredentials ? "max-sm:min-h-11" : undefined}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    aria-invalid={Boolean(errors.password)}
                    aria-describedby={errors.password ? "login-password-error" : undefined}
                  />
                  {errors.password ? (
                    <p id="login-password-error" className="text-xs text-danger-fg">
                      {errors.password}
                    </p>
                  ) : null}
                </div>

                <Button
                  type="submit"
                  variant="primary"
                  className={usesDatabaseCredentials ? "w-full max-sm:min-h-11" : "w-full"}
                  disabled={submitting}
                >
                  {submitting ? "Signing in…" : "Sign in"}
                </Button>
              </form>
            </CardContent>
          </Card>
        </div>
      </main>
    </div>
  );
}
