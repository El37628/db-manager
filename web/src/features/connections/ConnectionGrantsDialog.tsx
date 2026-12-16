import * as React from "react";
import { ShieldCheck, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import {
  ApiClientError,
  deleteConnectionGrant,
  listConnectionGrants,
  listUsers,
  upsertConnectionGrant,
  type ConnectionGrantView,
  type ConnectionProfileView,
  type UserView,
} from "@/lib/api/client";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function ConnectionGrantsDialog({
  connection,
  open,
  onClose,
}: {
  connection: ConnectionProfileView | null;
  open: boolean;
  onClose: () => void;
}) {
  const announce = useWorkspaceStore((s) => s.announce);
  const [grants, setGrants] = React.useState<ConnectionGrantView[]>([]);
  const [users, setUsers] = React.useState<UserView[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");

  const [selectedUserId, setSelectedUserId] = React.useState("");
  const [accessLevel, setAccessLevel] = React.useState<"viewer" | "operator">("viewer");
  const [allowWrite, setAllowWrite] = React.useState(false);
  const [saving, setSaving] = React.useState(false);

  const loadData = React.useCallback(async (connId: string) => {
    setLoading(true);
    setError("");
    try {
      const [gList, uList] = await Promise.all([
        listConnectionGrants(connId),
        listUsers(),
      ]);
      setGrants(gList);
      const nonAdmins = uList.filter((u) => u.role !== "admin");
      setUsers(nonAdmins);
      setSelectedUserId((prev) =>
        prev && nonAdmins.some((u) => u.id === prev) ? prev : (nonAdmins[0]?.id ?? ""),
      );
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "Unable to load connection grants.",
      );
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    if (open && connection) {
      void loadData(connection.id);
    }
  }, [open, connection, loadData]);

  const handleAssign = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!connection || !selectedUserId) {
      return;
    }
    setSaving(true);
    setError("");
    try {
      await upsertConnectionGrant(connection.id, {
        user_id: selectedUserId,
        access_level: accessLevel,
        allow_write: accessLevel === "operator" ? allowWrite : false,
      });
      await loadData(connection.id);
      announce(`Updated access grant for ${connection.name}`);
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "Unable to update connection grant.",
      );
    } finally {
      setSaving(false);
    }
  };

  const handleRevoke = async (userId: string, username: string) => {
    if (!connection) {
      return;
    }
    setError("");
    try {
      await deleteConnectionGrant(connection.id, userId);
      await loadData(connection.id);
      announce(`Revoked access for ${username}`);
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "Unable to revoke connection grant.",
      );
    }
  };

  const userById = React.useMemo(() => {
    const map = new Map<string, UserView>();
    for (const u of users) {
      map.set(u.id, u);
    }
    return map;
  }, [users]);

  return (
    <ModalDialog
      open={open && Boolean(connection)}
      onClose={onClose}
      title={connection ? `Access grants — ${connection.name}` : "Access grants"}
      description="Administrators have access to all profiles. Assign non-admin operators and viewers explicit read or write permissions below."
      size="lg"
    >
      <div className="space-y-4">
        {loading ? (
          <LoadingState label="Loading access grants…" />
        ) : (
          <>
            {error ? (
              <ErrorState title="Grant update failed" description={error} />
            ) : null}

            {users.length === 0 ? (
              <p className="rounded-md border border-line bg-subtle p-3 text-xs text-ink-secondary">
                No non-admin operator or viewer accounts exist yet. Create a user account on Settings to assign scoped grants.
              </p>
            ) : (
              <form
                onSubmit={(e) => void handleAssign(e)}
                className="space-y-3 rounded-md border border-line bg-subtle p-3"
              >
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div className="space-y-1">
                    <Label htmlFor="grant-user-select">User account</Label>
                    <Select
                      id="grant-user-select"
                      value={selectedUserId}
                      onChange={(e) => setSelectedUserId(e.target.value)}
                    >
                      {users.map((u) => (
                        <option key={u.id} value={u.id}>
                          {u.username} ({u.role})
                        </option>
                      ))}
                    </Select>
                  </div>

                  <div className="space-y-1">
                    <Label htmlFor="grant-level-select">Access level</Label>
                    <Select
                      id="grant-level-select"
                      value={accessLevel}
                      onChange={(e) => {
                        const lvl = e.target.value as "viewer" | "operator";
                        setAccessLevel(lvl);
                        if (lvl === "viewer") {
                          setAllowWrite(false);
                        }
                      }}
                    >
                      <option value="viewer">Viewer (read-only)</option>
                      <option value="operator">Operator (eligible for write)</option>
                    </Select>
                  </div>
                </div>

                {accessLevel === "operator" ? (
                  <label className="flex items-center gap-2 text-xs text-ink cursor-pointer">
                    <input
                      type="checkbox"
                      checked={allowWrite}
                      onChange={(e) => setAllowWrite(e.target.checked)}
                      className="accent-accent"
                    />
                    <span>Allow row mutations and write SQL when connection write user is configured</span>
                  </label>
                ) : null}

                <div className="flex justify-end">
                  <Button type="submit" variant="primary" size="sm" disabled={saving}>
                    <ShieldCheck className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    {saving ? "Saving grant…" : "Save grant"}
                  </Button>
                </div>
              </form>
            )}

            <div className="space-y-2">
              <h3 className="text-xs font-semibold text-ink-secondary">
                Assigned user grants ({grants.length})
              </h3>
              {grants.length === 0 ? (
                <p className="text-xs text-ink-muted">No non-admin grants assigned to this profile.</p>
              ) : (
                <ul className="divide-y divide-line rounded-md border border-line">
                  {grants.map((g) => {
                    const user = userById.get(g.user_id);
                    const label = user ? user.username : g.user_id;
                    return (
                      <li
                        key={g.id}
                        className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs"
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <span className="font-mono font-medium text-ink">
                            <bdi>{label}</bdi>
                          </span>
                          <Badge tone={g.allow_write ? "warning" : "neutral"}>
                            {g.access_level}
                            {g.allow_write ? " · write" : " · read-only"}
                          </Badge>
                        </div>
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={`Revoke grant for ${label}`}
                          onClick={() => void handleRevoke(g.user_id, label)}
                        >
                          <Trash2 className="size-3.5 shrink-0 text-danger-fg" strokeWidth={1.5} aria-hidden="true" />
                          Revoke
                        </Button>
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          </>
        )}

        <div className="flex justify-end pt-1">
          <Button variant="secondary" onClick={onClose}>
            Close
          </Button>
        </div>
      </div>
    </ModalDialog>
  );
}
