import * as React from "react";
import { AlertCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import {
  ApiClientError,
  type ConnectionProfileView,
  type SaveConnectionPayload,
} from "@/lib/api/client";

interface FormErrors {
  name?: string;
  host?: string;
  port?: string;
  username?: string;
  server?: string;
  requestId?: string;
}

export function ConnectionFormDialog({
  open,
  onClose,
  editing,
  returnFocusTo,
  onSave,
}: {
  open: boolean;
  onClose: () => void;
  editing: ConnectionProfileView | null;
  returnFocusTo?: React.RefObject<HTMLElement | null>;
  onSave: (payload: SaveConnectionPayload, existingId?: string) => Promise<void>;
}) {
  const [name, setName] = React.useState("");
  const [dialect, setDialect] = React.useState<"mysql" | "mariadb">("mysql");
  const [host, setHost] = React.useState("");
  const [port, setPort] = React.useState("3306");
  const [defaultDatabase, setDefaultDatabase] = React.useState("");
  const [tlsMode, setTlsMode] = React.useState<"verify_full" | "verify_ca" | "preferred">("verify_full");
  const [sslCAPath, setSslCAPath] = React.useState("");
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [clearPassword, setClearPassword] = React.useState(false);
  const [writeUsername, setWriteUsername] = React.useState("");
  const [writePassword, setWritePassword] = React.useState("");
  const [clearWritePassword, setClearWritePassword] = React.useState(false);
  const [readOnly, setReadOnly] = React.useState(true);
  const [isProduction, setIsProduction] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [errors, setErrors] = React.useState<FormErrors>({});

  const nameRef = React.useRef<HTMLInputElement | null>(null);
  const hostRef = React.useRef<HTMLInputElement | null>(null);
  const portRef = React.useRef<HTMLInputElement | null>(null);
  const usernameRef = React.useRef<HTMLInputElement | null>(null);

  React.useEffect(() => {
    if (!open) {
      return;
    }
    setErrors({});
    if (editing) {
      setName(editing.name);
      setDialect(editing.dialect);
      setHost(editing.host);
      setPort(String(editing.port));
      setDefaultDatabase(editing.default_database);
      setTlsMode(editing.tls_mode);
      setSslCAPath(editing.ssl_ca_path);
      setUsername(editing.username);
      setPassword("");
      setClearPassword(false);
      setWriteUsername(editing.write_username ?? "");
      setWritePassword("");
      setClearWritePassword(false);
      setReadOnly(editing.read_only);
      setIsProduction(editing.is_production);
    } else {
      setName("");
      setDialect("mysql");
      setHost("");
      setPort("3306");
      setDefaultDatabase("");
      setTlsMode("verify_full");
      setSslCAPath("");
      setUsername("");
      setPassword("");
      setClearPassword(false);
      setWriteUsername("");
      setWritePassword("");
      setClearWritePassword(false);
      setReadOnly(true);
      setIsProduction(false);
    }
  }, [open, editing]);

  const handleSubmit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const nextErrors: FormErrors = {};
    if (!name.trim()) {
      nextErrors.name = "Enter a connection name.";
    }
    if (!host.trim()) {
      nextErrors.host = "Enter a database host or IP address.";
    }
    const parsedPort = Number.parseInt(port, 10);
    if (!Number.isInteger(parsedPort) || parsedPort < 1 || parsedPort > 65535) {
      nextErrors.port = "Enter a valid TCP port between 1 and 65535.";
    }
    if (!username.trim()) {
      nextErrors.username = "Enter a database username.";
    }

    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.name) {
        nameRef.current?.focus();
      } else if (nextErrors.host) {
        hostRef.current?.focus();
      } else if (nextErrors.port) {
        portRef.current?.focus();
      } else if (nextErrors.username) {
        usernameRef.current?.focus();
      }
      return;
    }

    setSaving(true);
    setErrors({});
    try {
      const payload: SaveConnectionPayload = {
        name: name.trim(),
        dialect,
        host: host.trim(),
        port: parsedPort,
        default_database: defaultDatabase.trim(),
        tls_mode: tlsMode,
        ssl_ca_path: sslCAPath.trim(),
        username: username.trim(),
        write_username: readOnly ? "" : writeUsername.trim(),
        read_only: readOnly,
        is_production: isProduction,
      };
      if (password) {
        payload.password = password;
      } else if (editing && clearPassword) {
        payload.clear_password = true;
      }
      if (!readOnly && writePassword) {
        payload.write_password = writePassword;
      } else if (editing && (readOnly || clearWritePassword)) {
        payload.clear_write_password = true;
      }
      await onSave(payload, editing?.id);
      onClose();
    } catch (err) {
      if (err instanceof ApiClientError) {
        setErrors({ server: err.message, requestId: err.requestId });
      } else {
        setErrors({ server: "Unable to save connection profile. Check server connectivity and retry." });
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      returnFocusTo={returnFocusTo}
      title={editing ? `Edit “${editing.name}”` : "Add database connection"}
      description="Register a MySQL or MariaDB endpoint governed by outbound network and TLS policy."
      size="lg"
    >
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

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="conn-name">Profile name</Label>
            <Input
              ref={nameRef}
              id="conn-name"
              name="name"
              placeholder="e.g. staging-mysql"
              value={name}
              onChange={(e) => setName(e.target.value)}
              aria-invalid={Boolean(errors.name)}
              aria-describedby={errors.name ? "conn-name-err" : undefined}
            />
            {errors.name ? (
              <p id="conn-name-err" className="text-xs text-danger-fg">
                {errors.name}
              </p>
            ) : null}
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="conn-dialect">Dialect</Label>
            <Select
              id="conn-dialect"
              name="dialect"
              value={dialect}
              onChange={(e) => setDialect(e.target.value as "mysql" | "mariadb")}
            >
              <option value="mysql">MySQL (8.0 / 8.4)</option>
              <option value="mariadb">MariaDB (10.11 / 11.4)</option>
            </Select>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <div className="space-y-1.5 sm:col-span-2">
            <Label htmlFor="conn-host">Host</Label>
            <Input
              ref={hostRef}
              id="conn-host"
              name="host"
              placeholder="e.g. db.internal.example"
              value={host}
              onChange={(e) => setHost(e.target.value)}
              aria-invalid={Boolean(errors.host)}
              aria-describedby={errors.host ? "conn-host-err" : undefined}
            />
            {errors.host ? (
              <p id="conn-host-err" className="text-xs text-danger-fg">
                {errors.host}
              </p>
            ) : null}
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="conn-port">Port</Label>
            <Input
              ref={portRef}
              id="conn-port"
              name="port"
              inputMode="numeric"
              value={port}
              onChange={(e) => setPort(e.target.value)}
              aria-invalid={Boolean(errors.port)}
              aria-describedby={errors.port ? "conn-port-err" : undefined}
            />
            {errors.port ? (
              <p id="conn-port-err" className="text-xs text-danger-fg">
                {errors.port}
              </p>
            ) : null}
          </div>
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="conn-db">Default database</Label>
            <Input
              id="conn-db"
              name="defaultDatabase"
              placeholder="e.g. app_readonly"
              value={defaultDatabase}
              onChange={(e) => setDefaultDatabase(e.target.value)}
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="conn-tls">TLS verification</Label>
            <Select
              id="conn-tls"
              name="tlsMode"
              value={tlsMode}
              onChange={(e) => setTlsMode(e.target.value as "verify_full" | "verify_ca" | "preferred")}
            >
              <option value="verify_full">verify_full (CA + hostname)</option>
              <option value="verify_ca">verify_ca (CA only)</option>
              <option value="preferred">preferred (local dev only)</option>
            </Select>
          </div>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="conn-ca">Custom CA certificate path (optional)</Label>
          <Input
            id="conn-ca"
            name="sslCAPath"
            placeholder="e.g. staging-ca.pem"
            value={sslCAPath}
            onChange={(e) => setSslCAPath(e.target.value)}
            aria-describedby="conn-ca-hint"
          />
          <p id="conn-ca-hint" className="text-xs text-ink-secondary">
            Relative filename inside the server certs directory.
          </p>
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="conn-user">Database username</Label>
            <Input
              ref={usernameRef}
              id="conn-user"
              name="username"
              placeholder="e.g. dbm_viewer"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              aria-invalid={Boolean(errors.username)}
              aria-describedby={errors.username ? "conn-user-err" : undefined}
            />
            {errors.username ? (
              <p id="conn-user-err" className="text-xs text-danger-fg">
                {errors.username}
              </p>
            ) : null}
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="conn-password">Database password (optional)</Label>
            <Input
              id="conn-password"
              name="password"
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              aria-describedby="conn-password-hint"
            />
            <p id="conn-password-hint" className="text-xs text-ink-secondary">
              {editing
                ? "Encrypted at rest via AES-GCM. Leave blank to keep existing password."
                : "Encrypted at rest via AES-GCM using the server master key."}
            </p>
          </div>
        </div>

        {editing && editing.has_saved_password ? (
          <label className="flex items-center gap-2 text-sm text-ink cursor-pointer">
            <input
              type="checkbox"
              checked={clearPassword}
              onChange={(e) => setClearPassword(e.target.checked)}
              className="accent-accent"
            />
            <span>Remove stored database password</span>
          </label>
        ) : null}

        <div className="flex flex-col gap-2.5 rounded-md border border-line bg-subtle p-3 sm:flex-row sm:gap-6">
          <label className="flex items-center gap-2 text-sm text-ink cursor-pointer">
            <input
              type="checkbox"
              checked={readOnly}
              onChange={(e) => setReadOnly(e.target.checked)}
              className="accent-accent"
            />
            <span>Mark profile read-only</span>
          </label>

          <label className="flex items-center gap-2 text-sm text-ink cursor-pointer">
            <input
              type="checkbox"
              checked={isProduction}
              onChange={(e) => setIsProduction(e.target.checked)}
              className="accent-accent"
            />
            <span>Flag as production target</span>
          </label>
        </div>

        {!readOnly ? (
          <div className="space-y-3 rounded-md border border-line bg-surface p-3">
            <div className="space-y-0.5">
              <p className="text-xs font-semibold text-ink">
                Separate write-mode database identity
              </p>
              <p className="text-xs leading-[1.45] text-ink-secondary">
                Read-only exploration continues using the viewer username above. Writes, row edits, and schema operations run exclusively through this write user.
              </p>
            </div>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="conn-write-user">Write user</Label>
                <Input
                  id="conn-write-user"
                  name="writeUsername"
                  placeholder="e.g. dbm_operator"
                  value={writeUsername}
                  onChange={(e) => setWriteUsername(e.target.value)}
                />
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="conn-write-pass">Write password (optional)</Label>
                <Input
                  id="conn-write-pass"
                  name="writePassword"
                  type="password"
                  autoComplete="new-password"
                  value={writePassword}
                  onChange={(e) => setWritePassword(e.target.value)}
                  aria-describedby="conn-write-pass-hint"
                />
                <p id="conn-write-pass-hint" className="text-xs text-ink-secondary">
                  {editing?.has_write_password
                    ? "Write password saved (encrypted via AES-GCM). Leave blank to keep it."
                    : writeUsername.trim() !== "" &&
                        writeUsername.trim() === username.trim() &&
                        (Boolean(editing?.has_saved_password) || Boolean(password))
                      ? "Matches the read username above. Leave blank to reuse its saved password, or enter a separate write password."
                      : "Enter the write user's database password unless that account has no password. A different write user does not reuse the read password."}
                </p>
              </div>
            </div>
            {editing?.has_write_password ? (
              <label className="flex items-center gap-2 text-xs text-ink cursor-pointer">
                <input
                  type="checkbox"
                  checked={clearWritePassword}
                  onChange={(e) => setClearWritePassword(e.target.checked)}
                  className="accent-accent"
                />
                <span>Remove stored write password</span>
              </label>
            ) : null}
          </div>
        ) : null}

        <div className="flex flex-col-reverse gap-2 pt-2 sm:flex-row sm:justify-end">
          <Button type="button" variant="secondary" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={saving}>
            {saving
              ? "Saving…"
              : editing
                ? "Save connection"
                : "Create connection"}
          </Button>
        </div>
      </form>
    </ModalDialog>
  );
}
