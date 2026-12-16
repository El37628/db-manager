import { useEffect, useRef, useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { TransferTargetFields } from "@/features/jobs/TransferTargetFields";
import {
  ApiClientError, previewCsvImport, startCsvImport, startExport,
  type ExportOptions, type ImportOptions, type ImportPreview, type JobTarget, type JobView,
} from "@/lib/api/client";
import { formatBytes } from "@/lib/formatters/format";

const emptyTarget: JobTarget = { connection_id: "", schema: "", table: "" };

function targetIsComplete(target: JobTarget) {
  return Boolean(target.connection_id && target.schema && target.table);
}

function useTransferRequest() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const request = useRef<AbortController>(null);
  useEffect(() => () => request.current?.abort(), []);

  async function submit(action: (signal: AbortSignal) => Promise<void>, fallback: string) {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError("");
    try {
      await action(controller.signal);
    } catch (error) {
      if (!controller.signal.aborted) {
        setError(error instanceof ApiClientError ? error.message : fallback);
      }
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return { busy, error, setError, submit };
}

export function ExportForm({ onQueued }: {
  onQueued: (job: JobView) => void;
}) {
  const [target, setTarget] = useState(emptyTarget);
  const [format, setFormat] = useState<ExportOptions["format"]>("csv");
  const [csvMode, setCSVMode] = useState<NonNullable<ExportOptions["csv_mode"]>>("spreadsheet");
  const [scope, setScope] = useState<NonNullable<ExportOptions["scope"]>>("schema");
  const [targetInvalid, setTargetInvalid] = useState(false);
  const { busy, error, setError, submit } = useTransferRequest();

  function queue(event: FormEvent) {
    event.preventDefault();
    if (!targetIsComplete(target)) {
      setTargetInvalid(true);
      setError("Choose a connection, schema, and table.");
      return;
    }
    void submit(async (signal) => {
      const job = await startExport({
        ...target,
        format,
        csv_mode: format === "csv" ? csvMode : undefined,
        scope: format === "sql" ? scope : undefined,
      }, signal);
      if (!signal.aborted) onQueued(job);
    }, "The export could not be queued. Check your connection and try again.");
  }

  return (
    <form className="space-y-6" onSubmit={queue}>
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <TransferTargetFields target={target} importing={false} error={targetInvalid ? "export-error" : undefined}
          onChange={(value) => { setTarget(value); setTargetInvalid(false); setError(""); }} />
        <div className="space-y-1">
          <Label htmlFor="export-format">Format</Label>
          <Select id="export-format" name="format" value={format}
            onChange={(event) => setFormat(event.target.value as ExportOptions["format"])}>
            <option value="csv">CSV</option>
            <option value="jsonl">JSON Lines</option>
            <option value="sql">Limited SQL</option>
          </Select>
        </div>
        {format === "csv" && <div className="space-y-1">
          <Label htmlFor="export-csv-mode">CSV mode</Label>
          <Select id="export-csv-mode" name="csv_mode" value={csvMode} aria-describedby="csv-mode-help"
            onChange={(event) => setCSVMode(event.target.value as typeof csvMode)}>
            <option value="spreadsheet">Spreadsheet-safe</option>
            <option value="raw">Raw, for data transfer</option>
          </Select>
          <p id="csv-mode-help" className="text-sm text-ink-secondary">
            {csvMode === "spreadsheet"
              ? "Prefixes formula-like values for spreadsheet use. This changes affected cells."
              : "Preserves SQL NULL, empty text, and binary values with escape markers. Open this file in a text editor or use it for CSV import."}
          </p>
        </div>}
        {format === "sql" && <div className="space-y-1">
          <Label htmlFor="export-scope">SQL scope</Label>
          <Select id="export-scope" name="scope" value={scope} aria-describedby="sql-scope-help"
            onChange={(event) => setScope(event.target.value as typeof scope)}>
            <option value="schema">Table definition</option>
            <option value="schema_and_data">Table definition and rows</option>
          </Select>
          <p id="sql-scope-help" className="text-sm text-ink-secondary">
            Includes the selected table only. Exports with rows read the definition and data separately. Routines, triggers, grants, and point-in-time recovery are outside this export.
          </p>
        </div>}
      </fieldset>
      {error && <p id="export-error" role="alert" className="text-sm text-danger-fg">{error}</p>}
      <Button type="submit" variant="primary" disabled={busy}>{busy ? "Queuing export…" : "Queue export"}</Button>
    </form>
  );
}

function CSVSample({ preview }: { preview: ImportPreview }) {
  const visibleHeaders = preview.headers.slice(0, 8);
  if (preview.sample.length === 0) return null;
  return (
    <section className="space-y-2">
      <h3 id="csv-sample-title" className="text-sm font-semibold">Sample rows</h3>
      <div role="region" aria-labelledby="csv-sample-title" tabIndex={0}
        className="max-h-48 overflow-auto overscroll-contain rounded-md border border-line">
        <table className="w-full text-start text-xs">
          <thead className="bg-subtle">
            <tr>{visibleHeaders.map((header) => <th key={header} scope="col" className="px-3 py-2 text-start"><bdi>{header}</bdi></th>)}</tr>
          </thead>
          <tbody>
            {preview.sample.map((row, index) => (
              <tr key={index} className="border-t border-line">
                {visibleHeaders.map((header, column) => (
                  <td key={header} className="max-w-48 px-3 py-2 [overflow-wrap:anywhere]">
                    <bdi>{row[column]}</bdi>
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {preview.headers.length > visibleHeaders.length && <p className="text-sm text-ink-secondary">The sample shows the first eight columns.</p>}
    </section>
  );
}

export function ImportForm({ uploadLimit, onQueued }: {
  uploadLimit?: number;
  onQueued: (job: JobView) => void;
}) {
  const [target, setTarget] = useState(emptyTarget);
  const [file, setFile] = useState<File>();
  const [encoding, setEncoding] = useState<ImportOptions["encoding"]>("plain");
  const [mode, setMode] = useState<NonNullable<ImportOptions["mode"]>>("transactional");
  const [preview, setPreview] = useState<ImportPreview>();
  const [mapping, setMapping] = useState(new Map<string, string>());
  const [invalid, setInvalid] = useState<"target" | "file" | "mapping">();
  const { busy, error, setError, submit } = useTransferRequest();
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => { if (preview) heading.current?.focus(); }, [preview]);

  function resetPreview() {
    setPreview(undefined);
    setInvalid(undefined);
    setError("");
  }

  function submitImport(event: FormEvent) {
    event.preventDefault();
    if (!targetIsComplete(target)) {
      setInvalid("target");
      setError("Choose a connection, schema, and table.");
      return;
    }
    if (!file || !file.name.toLowerCase().endsWith(".csv") || file.size === 0
      || (uploadLimit !== undefined && file.size > uploadLimit)) {
      setInvalid("file");
      setError(uploadLimit === undefined
        ? "Choose a CSV file that contains data."
        : `Choose a CSV file that contains data and is no larger than ${formatBytes(uploadLimit)}.`);
      return;
    }
    setInvalid(undefined);
    if (!preview) {
      void submit(async (signal) => {
        const result = await previewCsvImport({ ...target, encoding }, file, signal);
        if (!signal.aborted) {
          setMapping(new Map(Object.entries(result.mapping ?? {})));
          setPreview(result);
        }
      }, "The CSV preview could not load. Check the file and try again.");
      return;
    }
    const mapped = [...mapping.entries()].filter(([, column]) => column !== "");
    if (mapped.length === 0 || new Set(mapped.map(([, column]) => column)).size !== mapped.length) {
      setInvalid("mapping");
      setError("Map at least one CSV field and use each destination column once.");
      return;
    }
    void submit(async (signal) => {
      const job = await startCsvImport({ ...target, encoding, mode, mapping: Object.fromEntries(mapped) }, file, signal);
      if (!signal.aborted) onQueued(job);
    }, "The import could not be queued. Check your connection and try again.");
  }

  return (
    <form className="space-y-6" onSubmit={submitImport}>
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <TransferTargetFields target={target} importing error={invalid === "target" ? "import-error" : undefined}
          onChange={(value) => { setTarget(value); resetPreview(); }} />
        <div className="space-y-1">
          <Label htmlFor="import-file">CSV file</Label>
          <Input id="import-file" name="file" type="file" accept=".csv,text/csv"
            className="h-auto min-h-9 file:me-2 file:font-medium file:text-ink"
            aria-invalid={invalid === "file"} aria-describedby={invalid === "file" ? "import-file-help import-error" : "import-file-help"}
            onChange={(event) => { setFile(event.target.files?.[0]); resetPreview(); }} />
          <p id="import-file-help" className="text-sm text-ink-secondary">
            Use a UTF-8 CSV with a header row.{uploadLimit !== undefined ? ` Maximum file size is ${formatBytes(uploadLimit)}.` : ""}
          </p>
        </div>
        <div className="space-y-1">
          <Label htmlFor="import-encoding">CSV encoding</Label>
          <Select id="import-encoding" name="encoding" value={encoding}
            onChange={(event) => { setEncoding(event.target.value as typeof encoding); resetPreview(); }}>
            <option value="plain">Standard CSV</option>
            <option value="raw">Raw DB Manager CSV</option>
          </Select>
        </div>
      </fieldset>
      {preview && <fieldset disabled={busy} className="min-w-0 space-y-4">
        <section className="space-y-3">
          <h3 ref={heading} tabIndex={-1} className="text-sm font-semibold">Map CSV fields</h3>
          {preview.headers.map((header, index) => {
            const id = `mapping-${index}`;
            return <div key={header} className="grid items-center gap-1 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] sm:gap-3">
              <Label htmlFor={id} className="[overflow-wrap:anywhere]"><bdi>{header}</bdi></Label>
              <Select id={id} name={id} value={mapping.get(header) ?? ""}
                aria-invalid={invalid === "mapping"} aria-describedby={invalid === "mapping" ? "import-error" : undefined}
                onChange={(event) => {
                  const destination = event.target.value;
                  setMapping((current) => new Map(current).set(header, destination));
                  setInvalid(undefined);
                  setError("");
                }}>
                <option value="">Skip field</option>
                {preview.columns.map((column) => <option key={column} value={column}>{column}</option>)}
              </Select>
            </div>;
          })}
        </section>
        <CSVSample preview={preview} />
        <div className="space-y-1">
          <Label htmlFor="import-mode">Commit mode</Label>
          <Select id="import-mode" name="mode" value={mode} aria-describedby="import-mode-help"
            onChange={(event) => setMode(event.target.value as typeof mode)}>
            <option value="transactional">Single transaction</option>
            <option value="partial">Commit in batches</option>
          </Select>
          <p id="import-mode-help" className="text-sm text-ink-secondary">
            {mode === "transactional"
              ? "Commits the import only after every row passes."
              : "Commits valid rows in batches. Rows already committed remain if the import stops."}
          </p>
        </div>
        <p className="text-sm text-ink-secondary [overflow-wrap:anywhere]">
          New rows will be inserted into <bdi className="font-medium text-ink">{target.schema}.{target.table}</bdi>.
        </p>
      </fieldset>}
      {error && <p id="import-error" role="alert" className="text-sm text-danger-fg">{error}</p>}
      <Button type="submit" variant="primary" disabled={busy}>
        {preview ? (busy ? "Queuing import…" : "Queue import") : (busy ? "Reading CSV…" : "Preview CSV")}
      </Button>
    </form>
  );
}
