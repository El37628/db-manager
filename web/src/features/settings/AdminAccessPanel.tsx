import * as React from "react";
import { RefreshCw, UserPlus } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ModalDialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import {
  ApiClientError,
  createUserAccount,
  listAuditEvents,
  listUsers,
  updateUserAccount,
  type AuditEventView,
  type UserView,
} from "@/lib/api/client";
import { formatTime } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function AdminAccessPanel() {
  const announce = useWorkspaceStore((s) => s.announce);
  const [users, setUsers] = React.useState<UserView[]>([]);
  const [usersLoading, setUsersLoading] = React.useState(true);
  const [usersError, setUsersError] = React.useState("");

  const [audit, setAudit] = React.useState<AuditEventView[]>([]);
  const [auditLoading, setAuditLoading] = React.useState(true);
  const [auditError, setAuditError] = React.useState("");

  const [addOpen, setAddOpen] = React.useState(false);
  const [newUsername, setNewUsername] = React.useState("");
  const [newDisplay, setNewDisplay] = React.useState("");
  const [newRole, setNewRole] = React.useState<"viewer" | "operator" | "admin">("operator");
  const [newPassword, setNewPassword] = React.useState("");
  const [creating, setCreating] = React.useState(false);
  const [formError, setFormError] = React.useState("");
  const addUserBtnRef = React.useRef<HTMLButtonElement | null>(null);

  const loadUsers = React.useCallback(async () => {
    setUsersLoading(true);
    setUsersError("");
    try {
      const data = await listUsers();
      setUsers(data);
    } catch (err) {
      setUsersError(err instanceof ApiClientError ? err.message : "Unable to load users.");
    } finally {
      setUsersLoading(false);
    }
  }, []);

  const loadAudit = React.useCallback(async () => {
    setAuditLoading(true);
    setAuditError("");
    try {
      const data = await listAuditEvents(30);
      setAudit(data);
    } catch (err) {
      setAuditError(
        err instanceof ApiClientError ? err.message : "Unable to load audit events.",
      );
    } finally {
      setAuditLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void loadUsers();
    void loadAudit();
  }, [loadUsers, loadAudit]);

  const handleCreateUser = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setFormError("");
    if (!newUsername.trim() || !newDisplay.trim() || newPassword.length < 12) {
      setFormError("Provide a username, display name, and password of at least 12 characters.");
      return;
    }
    setCreating(true);
    try {
      const created = await createUserAccount({
        username: newUsername.trim(),
        display_name: newDisplay.trim(),
        role: newRole,
        password: newPassword,
      });
      setAddOpen(false);
      setNewUsername("");
      setNewDisplay("");
      setNewPassword("");
      setNewRole("operator");
      await loadUsers();
      await loadAudit();
      announce(`Created user account ${created.username}`);
    } catch (err) {
      setFormError(
        err instanceof ApiClientError ? err.message : "Unable to create user account.",
      );
    } finally {
      setCreating(false);
    }
  };

  const handleToggleActive = async (u: UserView) => {
    try {
      await updateUserAccount(u.id, {
        display_name: u.display_name,
        role: u.role,
        is_active: !u.is_active,
      });
      await loadUsers();
      announce(`${u.is_active ? "Disabled" : "Enabled"} user ${u.username}`);
    } catch (err) {
      setUsersError(
        err instanceof ApiClientError ? err.message : "Unable to update user status.",
      );
    }
  };

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <Card>
        <CardHeader className="gap-3">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0 space-y-1">
              <CardTitle>Users & roles</CardTitle>
              <CardDescription>
                Manage administrator, operator, and viewer accounts for role-based database permissions.
              </CardDescription>
            </div>
            <Button
              ref={addUserBtnRef}
              variant="secondary"
              size="sm"
              onClick={() => {
                setFormError("");
                setAddOpen(true);
              }}
            >
              <UserPlus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              Add user
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {usersLoading ? (
            <LoadingState label="Loading user directory…" />
          ) : usersError ? (
            <ErrorState
              title="Unable to load users"
              description={usersError}
              onRetry={() => void loadUsers()}
            />
          ) : (
            <div className="max-w-full overflow-x-auto rounded-md border border-line">
              <table className="w-full border-collapse text-start text-xs">
                <thead className="bg-subtle text-ink-secondary">
                  <tr>
                    <th className="border-b border-line px-3 py-2 font-medium">Username</th>
                    <th className="border-b border-line px-3 py-2 font-medium">Role</th>
                    <th className="border-b border-line px-3 py-2 font-medium">Status</th>
                    <th className="border-b border-line px-3 py-2 text-end font-medium">Action</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {users.map((u) => (
                    <tr key={u.id}>
                      <td className="px-3 py-2 font-mono text-ink">
                        <bdi>{u.username}</bdi>
                      </td>
                      <td className="px-3 py-2">
                        <Badge tone={u.role === "admin" ? "info" : u.role === "operator" ? "warning" : "neutral"}>
                          {u.role}
                        </Badge>
                      </td>
                      <td className="px-3 py-2">
                        <Badge tone={u.is_active ? "success" : "danger"}>
                          {u.is_active ? "Active" : "Disabled"}
                        </Badge>
                      </td>
                      <td className="px-3 py-2 text-end">
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => void handleToggleActive(u)}
                        >
                          {u.is_active ? "Disable" : "Enable"}
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="gap-3">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0 space-y-1">
              <CardTitle>Recent audit trail</CardTitle>
              <CardDescription>
                Metadata-only operational events recording actor, target, status, and request correlation without cell values.
              </CardDescription>
            </div>
            <Button
              variant="secondary"
              size="sm"
              disabled={auditLoading}
              onClick={() => void loadAudit()}
            >
              <RefreshCw className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              Refresh audit
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {auditLoading ? (
            <LoadingState label="Loading recent audit trail…" />
          ) : auditError ? (
            <ErrorState
              title="Unable to load audit trail"
              description={auditError}
              onRetry={() => void loadAudit()}
            />
          ) : audit.length === 0 ? (
            <p className="text-xs text-ink-muted">No audit events recorded yet.</p>
          ) : (
            <div className="max-h-72 max-w-full overflow-auto rounded-md border border-line overscroll-contain-panel">
              <table className="w-full border-collapse text-start text-xs">
                <thead className="bg-subtle text-ink-secondary">
                  <tr>
                    <th className="border-b border-line px-2.5 py-2 font-medium">Operation</th>
                    <th className="border-b border-line px-2.5 py-2 font-medium">Status</th>
                    <th className="border-b border-line px-2.5 py-2 font-medium">Duration</th>
                    <th className="border-b border-line px-2.5 py-2 font-medium">Time</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {audit.map((ev) => (
                    <tr key={ev.id}>
                      <td className="px-2.5 py-1.5 font-mono text-ink">
                        <bdi>{ev.operation_category}</bdi>
                      </td>
                      <td className="px-2.5 py-1.5">
                        <Badge
                          tone={
                            ev.status === "ok"
                              ? "success"
                              : ev.status === "conflict" || ev.status === "rejected"
                                ? "warning"
                                : "danger"
                          }
                        >
                          {ev.status}
                        </Badge>
                      </td>
                      <td className="px-2.5 py-1.5 font-mono tabular-nums text-ink-secondary">
                        {ev.duration_ms} ms
                      </td>
                      <td className="px-2.5 py-1.5 font-mono tabular-nums text-ink-muted">
                        {formatTime(new Date(ev.created_at))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>

      <ModalDialog
        open={addOpen}
        onClose={() => setAddOpen(false)}
        returnFocusTo={addUserBtnRef}
        title="Add workspace user"
        description="Assign least-privilege viewer or operator roles. Operators can only mutate data when explicitly granted write permission per connection."
        size="md"
      >
        <form onSubmit={(e) => void handleCreateUser(e)} noValidate className="space-y-4">
          {formError ? (
            <p role="alert" className="rounded-md border border-line bg-danger-bg px-3 py-2 text-xs text-danger-fg">
              {formError}
            </p>
          ) : null}

          <div className="space-y-1.5">
            <Label htmlFor="new-user-username">Account username</Label>
            <Input
              id="new-user-username"
              value={newUsername}
              onChange={(e) => setNewUsername(e.target.value)}
              placeholder="e.g. operator_ops"
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="new-user-display">Display name</Label>
            <Input
              id="new-user-display"
              value={newDisplay}
              onChange={(e) => setNewDisplay(e.target.value)}
              placeholder="e.g. Operations Engineer"
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="new-user-role">Workspace role</Label>
            <Select
              id="new-user-role"
              value={newRole}
              onChange={(e) => setNewRole(e.target.value as "viewer" | "operator" | "admin")}
            >
              <option value="viewer">Viewer (strictly read-only)</option>
              <option value="operator">Operator (assigned connections + opt-in write grants)</option>
              <option value="admin">Administrator (full profile & user management)</option>
            </Select>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="new-user-password">Account password (min 12 chars)</Label>
            <Input
              id="new-user-password"
              type="password"
              autoComplete="new-password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
            />
          </div>

          <div className="flex flex-col-reverse gap-2 pt-2 sm:flex-row sm:justify-end">
            <Button type="button" variant="secondary" onClick={() => setAddOpen(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={creating}>
              {creating ? "Creating…" : "Create user"}
            </Button>
          </div>
        </form>
      </ModalDialog>
    </div>
  );
}
