import * as React from "react";
import { AlertTriangle, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ErrorState, LoadingState } from "@/components/ui/state-panel";
import {
  ApiClientError,
  deleteTableRow,
  previewRowMutation,
  type CellInputPayload,
  type ColumnDescriptor,
  type RowMutationPreviewResponse,
  type RowPayload,
} from "@/lib/api/client";
import { useWorkspaceStore } from "@/stores/workspace-store";

export function RowDeleteDialog({
  open,
  connectionId,
  schema,
  table,
  columns,
  row,
  onClose,
  onDeleted,
  onReloadRequested,
}: {
  open: boolean;
  connectionId: string;
  schema: string;
  table: string;
  columns: ColumnDescriptor[];
  row: RowPayload | null;
  onClose: () => void;
  onDeleted: () => void;
  onReloadRequested: () => void;
}) {
  const announce = useWorkspaceStore((s) => s.announce);
  const [preview, setPreview] = React.useState<RowMutationPreviewResponse | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [confirmText, setConfirmText] = React.useState("");
  const [error, setError] = React.useState("");
  const [deleting, setDeleting] = React.useState(false);

  const buildIdentityAndOriginals = React.useCallback(() => {
    const identity: Record<string, CellInputPayload> = {};
    const originalValues: Record<string, CellInputPayload> = {};
    if (!row?.row_key) {
      return { identity, originalValues };
    }
    const byName = new Map(columns.map((c) => [c.name, c]));
    for (const [k, v] of Object.entries(row.row_key)) {
      const col = byName.get(k);
      identity[k] = {
        mode: "value",
        value: v,
        encoding: col?.is_binary ? "base64" : "text",
      };
    }
    columns.forEach((col, idx) => {
      const cell = row.cells[idx];
      if (!cell || cell.truncated) {
        return;
      }
      originalValues[col.name] = cell.is_null
        ? { mode: "null", value: "", encoding: col.is_binary ? "base64" : "text" }
        : {
            mode: "value",
            value: col.is_binary ? (cell.binary_base64 ?? "") : (cell.text ?? ""),
            encoding: col.is_binary ? "base64" : "text",
          };
    });
    return { identity, originalValues };
  }, [columns, row]);

  React.useEffect(() => {
    if (!open || !row?.row_key) {
      return;
    }
    setConfirmText("");
    setError("");
    setPreview(null);
    setLoading(true);
    const { identity, originalValues } = buildIdentityAndOriginals();
    previewRowMutation(connectionId, {
      schema,
      table,
      operation: "delete",
      identity,
      original_values: originalValues,
    })
      .then((res) => {
        setPreview(res);
        setLoading(false);
      })
      .catch((err: unknown) => {
        setError(
          err instanceof ApiClientError ? err.message : "Unable to prepare delete preview.",
        );
        setLoading(false);
      });
  }, [open, row, connectionId, schema, table, buildIdentityAndOriginals]);

  const expectedTarget = `${schema}.${table}`;

  const handleConfirmDelete = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!preview?.confirmation_token) {
      return;
    }
    if (confirmText.trim() !== expectedTarget) {
      setError(`Enter ${expectedTarget} exactly to authorize deleting this row.`);
      return;
    }
    const { identity, originalValues } = buildIdentityAndOriginals();
    setDeleting(true);
    setError("");
    try {
      await deleteTableRow(connectionId, {
        schema,
        table,
        identity,
        original_values: originalValues,
        confirmation_token: preview.confirmation_token,
        confirmation_text: confirmText.trim(),
      });
      announce(`Deleted row from ${expectedTarget}`);
      onDeleted();
      onClose();
    } catch (err) {
      setError(
        err instanceof ApiClientError ? err.message : "Row deletion failed before commit.",
      );
    } finally {
      setDeleting(false);
    }
  };

  return (
    <ModalDialog
      open={open && Boolean(row)}
      onClose={onClose}
      title={`Delete row from ${expectedTarget}`}
      description="This permanently removes the selected row after checking optimistic original column values under FOR UPDATE."
      size="md"
    >
      {loading ? (
        <LoadingState label="Preparing row deletion preview…" />
      ) : (
        <form onSubmit={(e) => void handleConfirmDelete(e)} noValidate className="space-y-4">
          {error ? (
            <ErrorState
              title="Row deletion blocked"
              description={error}
              onRetry={() => {
                onReloadRequested();
                onClose();
              }}
            />
          ) : null}

          {preview ? (
            <>
              <div className="space-y-2 rounded-md border border-line bg-subtle p-3 text-xs">
                <p className="font-medium text-ink">Target statement preview</p>
                <pre className="overflow-x-auto rounded border border-line bg-surface p-2 font-mono text-[0.75rem] text-ink">
                  {preview.sql_preview}
                </pre>
                {preview.warnings.map((w) => (
                  <p key={w} className="flex items-start gap-1.5 text-warning-fg">
                    <AlertTriangle className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                    <span>{w}</span>
                  </p>
                ))}
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="delete-row-confirm-target">
                  Confirm target (<span className="font-mono">{expectedTarget}</span>)
                </Label>
                <Input
                  id="delete-row-confirm-target"
                  value={confirmText}
                  onChange={(e) => setConfirmText(e.target.value)}
                  placeholder={expectedTarget}
                  className="font-mono text-xs"
                />
              </div>
            </>
          ) : null}

          <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
            <Button type="button" variant="secondary" onClick={onClose}>
              Cancel
            </Button>
            <Button
              type="submit"
              variant="destructive"
              disabled={deleting || !preview?.confirmation_token}
            >
              <Trash2 className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
              {deleting ? "Deleting row…" : "Delete row"}
            </Button>
          </div>
        </form>
      )}
    </ModalDialog>
  );
}
