import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Database, Moon, Sun } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiClientError, setupAdmin } from "@/lib/api/client";
import { AUTH_ME_QUERY_KEY, AUTH_STATUS_QUERY_KEY, useDocumentTitle } from "@/lib/api/queries";
import { useWorkspaceStore } from "@/stores/workspace-store";

interface SetupErrors {
  bootstrapSecret?: string;
  username?: string;
  password?: string;
  server?: string;
  requestId?: string;
}

export function SetupPage() {
  useDocumentTitle("Initial setup");
  const queryClient = useQueryClient();
  const resolvedTheme = useWorkspaceStore((s) => s.resolvedTheme);
  const toggleTheme = useWorkspaceStore((s) => s.toggleTheme);

  const [bootstrapSecret, setBootstrapSecret] = React.useState("");
  const [username, setUsername] = React.useState("");
  const [displayName, setDisplayName] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);
  const [errors, setErrors] = React.useState<SetupErrors>({});

  const secretRef = React.useRef<HTMLInputElement | null>(null);
  const usernameRef = React.useRef<HTMLInputElement | null>(null);
  const passwordRef = React.useRef<HTMLInputElement | null>(null);

  const handleSubmit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();

    const nextErrors: SetupErrors = {};
    if (!bootstrapSecret.trim()) {
      nextErrors.bootstrapSecret = "Enter the bootstrap secret from your server environment or secret file.";
    }
    const cleanUser = username.trim();
    if (cleanUser.length < 3) {
      nextErrors.username = "Enter a username with at least 3 characters.";
    }
    if (password.length < 12) {
      nextErrors.password = "Choose a password with at least 12 characters.";
    }

    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.bootstrapSecret) {
        secretRef.current?.focus();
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
      const res = await setupAdmin({
        bootstrap_secret: bootstrapSecret.trim(),
        username: cleanUser,
        display_name: displayName.trim() || cleanUser,
        password,
      });
      queryClient.setQueryData(AUTH_STATUS_QUERY_KEY, { bootstrapped: true });
      queryClient.setQueryData(AUTH_ME_QUERY_KEY, res);
    } catch (err) {
      if (err instanceof ApiClientError) {
        setErrors({
          server: err.message,
          requestId: err.requestId,
        });
      } else {
        setErrors({
          server: "Unable to reach the server. Verify DB Manager is running and try again.",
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
              Initial administrator setup
            </h1>
            <p className="text-sm leading-[1.55] text-ink-secondary">
              Create the first administrator account using the one-time secret configured for this server.
            </p>
          </div>

          <Card>
            <CardHeader>
              <CardTitle>Administrator account</CardTitle>
              <CardDescription>
                Remove or rotate the bootstrap secret after completing setup.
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

                <div className="space-y-1.5">
                  <Label htmlFor="setup-secret">Bootstrap secret</Label>
                  <Input
                    ref={secretRef}
                    id="setup-secret"
                    name="bootstrapSecret"
                    type="password"
                    autoComplete="one-time-code"
                    value={bootstrapSecret}
                    onChange={(e) => setBootstrapSecret(e.target.value)}
                    aria-invalid={Boolean(errors.bootstrapSecret)}
                    aria-describedby={errors.bootstrapSecret ? "setup-secret-error" : undefined}
                  />
                  {errors.bootstrapSecret ? (
                    <p id="setup-secret-error" className="text-xs text-danger-fg">
                      {errors.bootstrapSecret}
                    </p>
                  ) : null}
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="setup-username">Username</Label>
                  <Input
                    ref={usernameRef}
                    id="setup-username"
                    name="username"
                    type="text"
                    autoComplete="username"
                    placeholder="e.g. admin"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    aria-invalid={Boolean(errors.username)}
                    aria-describedby={errors.username ? "setup-username-error" : undefined}
                  />
                  {errors.username ? (
                    <p id="setup-username-error" className="text-xs text-danger-fg">
                      {errors.username}
                    </p>
                  ) : null}
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="setup-display-name">Display name</Label>
                  <Input
                    id="setup-display-name"
                    name="displayName"
                    type="text"
                    autoComplete="name"
                    placeholder="e.g. Operations Admin"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="setup-password">Password</Label>
                  <Input
                    ref={passwordRef}
                    id="setup-password"
                    name="password"
                    type="password"
                    autoComplete="new-password"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    aria-invalid={Boolean(errors.password)}
                    aria-describedby={errors.password ? "setup-password-error setup-password-hint" : "setup-password-hint"}
                  />
                  <p id="setup-password-hint" className="text-xs text-ink-secondary">
                    Use at least 12 characters. All printable characters are allowed.
                  </p>
                  {errors.password ? (
                    <p id="setup-password-error" className="text-xs text-danger-fg">
                      {errors.password}
                    </p>
                  ) : null}
                </div>

                <Button type="submit" variant="primary" className="w-full" disabled={submitting}>
                  {submitting ? "Creating account…" : "Create administrator account"}
                </Button>
              </form>
            </CardContent>
          </Card>
        </div>
      </main>
    </div>
  );
}
