import * as React from "react";
import { Check, Copy } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ModalDialog } from "@/components/ui/dialog";
import { LoadingState } from "@/components/ui/state-panel";
import {
  ApiClientError,
  fetchBrowseCell,
  type CellPayload,
  type ColumnDescriptor,
} from "@/lib/api/client";
import { formatBytes } from "@/lib/formatters/format";
import { useWorkspaceStore } from "@/stores/workspace-store";

export interface InspectedCellTarget {
  column: ColumnDescriptor;
  preview: CellPayload;
  rowKey?: Record<string, string>;
}

export function CellInspectorDialog({
  open,
  onClose,
  connectionId,
  schema,
  table,
  target,
}: {
  open: boolean;
  onClose: () => void;
  connectionId: string;
  schema: string;
  table: string;
  target: InspectedCellTarget | null;
}) {
  const announce = useWorkspaceStore((s) => s.announce);
  const [loading, setLoading] = React.useState(false);
  const [loadedCell, setLoadedCell] = React.useState<CellPayload | null>(null);
  const [maxBytes, setMaxBytes] = React.useState<number | null>(null);
  const [error, setError] = React.useState<string>("");
  const [copied, setCopied] = React.useState(false);

  const canLazyFetch = Boolean(
    target &&
      target.rowKey &&
      Object.keys(target.rowKey).length > 0 &&
      (target.preview.truncated || target.preview.is_binary) &&
      !target.preview.is_null,
  );

  React.useEffect(() => {
    setCopied(false);
    setError("");
    setLoadedCell(null);
    setMaxBytes(null);

    if (!open || !target || !canLazyFetch || !target.rowKey) {
      setLoading(false);
      return;
    }

    const ac = new AbortController();
    setLoading(true);
    fetchBrowseCell(
      connectionId,
      {
        schema,
        table,
        column: target.column.name,
        row_key: target.rowKey,
      },
      ac.signal,
    )
      .then((res) => {
        setLoadedCell(res.cell);
        setMaxBytes(res.max_bytes);
        setLoading(false);
      })
      .catch((err) => {
        if (ac.signal.aborted) {
          return;
        }
        setError(
          err instanceof ApiClientError
            ? err.message
            : "Unable to load full cell value.",
        );
        setLoading(false);
      });

    return () => ac.abort();
  }, [open, target, canLazyFetch, connectionId, schema, table]);

  const cell = loadedCell ?? target?.preview ?? null;

  const displayText = React.useMemo(() => {
    if (!cell) return "";
    if (cell.is_null) return "NULL";
    if (cell.is_binary) return cell.binary_base64 ?? "";
    return cell.text ?? "";
  }, [cell]);

  const handleCopy = async () => {
    if (!cell || !navigator.clipboard) {
      return;
    }
    await navigator.clipboard.writeText(displayText);
    setCopied(true);
    announce(`Copied ${target?.column.name ?? "cell"} value`);
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={target ? `Cell detail — ${target.column.name}` : "Cell detail"}
      description={
        target
          ? `${target.column.column_type} in ${schema}.${table}`
          : undefined
      }
      size="lg"
    >
      {target && cell ? (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              {cell.is_null ? (
                <Badge tone="neutral">NULL</Badge>
              ) : cell.is_binary ? (
                <Badge tone="warning">Binary (base64)</Badge>
              ) : (
                <Badge tone="neutral">Text</Badge>
              )}
              {cell.truncated ? (
                <Badge tone="info">Truncated</Badge>
              ) : null}
              <span className="font-mono text-xs text-ink-secondary tabular-nums">
                {formatBytes(cell.byte_length)}
              </span>
            </div>

            {!cell.is_null ? (
              <Button variant="secondary" size="sm" onClick={() => void handleCopy()}>
                {copied ? (
                  <Check className="size-3.5 shrink-0 text-success-fg" strokeWidth={1.5} aria-hidden="true" />
                ) : (
                  <Copy className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                )}
                {copied ? "Copied" : "Copy value"}
              </Button>
            ) : null}
          </div>

          {!target.rowKey && target.preview.truncated ? (
            <p className="rounded-md border border-line bg-warning-bg px-3 py-2 text-xs text-warning-fg">
              Full cell lookup requires a non-nullable primary or unique key; showing browse preview.
            </p>
          ) : null}

          {maxBytes && cell.truncated ? (
            <p className="rounded-md border border-line bg-subtle px-3 py-2 text-xs text-ink-secondary">
              Cell exceeds the {formatBytes(maxBytes)} detail read limit and remains truncated to protect memory.
            </p>
          ) : null}

          {error ? (
            <p role="alert" className="rounded-md border border-line bg-danger-bg px-3 py-2 text-xs text-danger-fg">
              {error}
            </p>
          ) : null}

          {loading ? (
            <LoadingState label="Loading full cell payload…" />
          ) : cell.is_null ? (
            <div className="rounded-md border border-line bg-subtle p-4 font-mono text-sm italic text-ink-muted">
              SQL NULL (no value stored)
            </div>
          ) : (
            <pre
              tabIndex={0}
              className="max-h-96 w-full overflow-auto rounded-md border border-line bg-subtle p-3 font-mono text-xs leading-[1.5] text-ink whitespace-pre-wrap break-all overscroll-contain-panel"
            >
              <bdi>{displayText === "" ? "(empty string)" : displayText}</bdi>
            </pre>
          )}

          <div className="flex justify-end">
            <Button variant="secondary" onClick={onClose}>
              Close
            </Button>
          </div>
        </div>
      ) : null}
    </ModalDialog>
  );
}
