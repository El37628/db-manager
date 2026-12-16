import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { JobsPage } from "@/features/jobs/JobsPage";
import { resetCSRFToken, type JobView } from "@/lib/api/client";
import { createAppQueryClient } from "@/lib/api/queries";

const target = { connection_id: "local", schema: "sandbox", table: "inventory" };
const queuedExport: JobView = {
  ...target,
  id: "export-1", kind: "export_csv", status: "queued", scope: "rows", consistency: "single_statement",
  csv_mode: "spreadsheet", processed_rows: 0, processed_bytes: 0, committed_rows: 0, rejected_rows: 0,
  cancel_requested: false, download_available: false, created_at: "2026-12-17T00:00:00Z",
};

function json(data: unknown) {
  return Promise.resolve(new Response(JSON.stringify(data), {
    status: 200, headers: { "Content-Type": "application/json" },
  }));
}

function mockAPI() {
  let jobs: JobView[] = [];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
    const url = String(input);
    if (url === "/api/v1/auth/csrf") return json({ csrf_token: "csrf" });
    if (url === "/api/v1/jobs") return json({ jobs, upload_limit: 1024 });
    if (url === "/api/v1/connections") return json({ connections: [{ id: "local", name: "Local fixture", can_write: true }] });
    if (url === "/api/v1/connections/local/schemas") return json({ schemas: [{ name: "sandbox" }] });
    if (url === "/api/v1/connections/local/tables?schema=sandbox") {
      return json({ tables: [{ name: "inventory", type: "BASE TABLE", engine: "InnoDB" }] });
    }
    if (url === "/api/v1/imports/preview") {
      return json({
        headers: ["stock", "sku"],
        columns: ["sku", "quantity"],
        sample: [["15", "café"]],
        mapping: { sku: "sku" },
        upload_limit: 1024,
      });
    }
    if (url === "/api/v1/exports") {
      jobs = [queuedExport];
      return json(queuedExport);
    }
    if (url === "/api/v1/imports") {
      const imported: JobView = {
        ...queuedExport,
        id: "import-1",
        kind: "import_csv",
        csv_mode: "plain",
        consistency: "transactional",
      };
      jobs = [imported];
      return json(imported);
    }
    return Promise.resolve(new Response(null, { status: 404 }));
  });
  return { fetch, setJobs: (value: JobView[]) => { jobs = value; } };
}

function renderJobs() {
  const client = createAppQueryClient({ retry: false });
  return render(<QueryClientProvider client={client}><JobsPage /></QueryClientProvider>);
}

async function chooseTarget(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) {
  const controls = within(dialog);
  await controls.findByRole("option", { name: "Local fixture" });
  await user.selectOptions(controls.getByLabelText("Connection"), "local");
  await controls.findByRole("option", { name: "sandbox" });
  await user.selectOptions(controls.getByLabelText("Schema"), "sandbox");
  await controls.findByRole("option", { name: "inventory" });
  await user.selectOptions(controls.getByLabelText("Table"), "inventory");
}

class TestEventSource extends EventTarget {
  static current: TestEventSource | undefined;
  url: string;
  close = vi.fn();

  constructor(url: string) {
    super();
    this.url = url;
    TestEventSource.current = this;
  }
}

afterEach(() => {
  TestEventSource.current = undefined;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  resetCSRFToken();
});

describe("Background jobs", () => {
  it("queues a spreadsheet-safe export, consumes its terminal event, and exposes a native download", async () => {
    const api = mockAPI();
    vi.stubGlobal("EventSource", TestEventSource);
    const user = userEvent.setup();
    renderJobs();
    const trigger = screen.getByRole("button", { name: "New export" });
    await user.click(trigger);
    const dialog = screen.getByRole("dialog", { name: "Export table" });
    await chooseTarget(user, dialog);
    await user.click(within(dialog).getByRole("button", { name: "Queue export" }));

    expect(await screen.findByText("Queued")).toBeInTheDocument();
    expect(trigger).toHaveFocus();
    await waitFor(() => expect(TestEventSource.current?.url).toBe("/api/v1/jobs/export-1/events"));
    const completed: JobView = { ...queuedExport, status: "completed", download_available: true, processed_rows: 100 };
    api.setJobs([completed]);
    const events = TestEventSource.current;
    act(() => {
      events?.dispatchEvent(new MessageEvent("job", { data: JSON.stringify(completed) }));
    });

    const link = await screen.findByRole("link", { name: "Download export" });
    expect(link).toHaveAttribute("href", "/api/v1/jobs/export-1/download");
    expect(link).toHaveAttribute("download");
    expect(events?.close).toHaveBeenCalled();
    const request = api.fetch.mock.calls.find(([url]) => url === "/api/v1/exports")?.[1];
    expect(JSON.parse(String(request?.body))).toEqual({ ...target, format: "csv", csv_mode: "spreadsheet" });
  });

  it("previews CSV, focuses the mapping, and submits selected columns in multipart order", async () => {
    const { fetch } = mockAPI();
    const user = userEvent.setup();
    renderJobs();
    await user.click(screen.getByRole("button", { name: "New import" }));
    const dialog = screen.getByRole("dialog", { name: "Import CSV" });
    await chooseTarget(user, dialog);
    await user.upload(within(dialog).getByLabelText("CSV file"), new File(["stock,sku\n15,café\n"], "inventory.csv", { type: "text/csv" }));
    await user.click(within(dialog).getByRole("button", { name: "Preview CSV" }));

    const heading = await within(dialog).findByRole("heading", { name: "Map CSV fields" });
    expect(heading).toHaveFocus();
    expect(within(dialog).getByText("café")).toBeInTheDocument();
    await user.selectOptions(within(dialog).getByLabelText("stock"), "quantity");
    await user.click(within(dialog).getByRole("button", { name: "Queue import" }));

    await screen.findByRole("heading", { name: "CSV import" });
    const request = fetch.mock.calls.find(([url]) => url === "/api/v1/imports")?.[1];
    const body = request?.body as FormData;
    expect([...body.keys()]).toEqual(["options", "file"]);
    expect(JSON.parse(String(body.get("options")))).toEqual({
      ...target, encoding: "plain", mode: "transactional", mapping: { sku: "sku", stock: "quantity" },
    });
    expect(request?.headers).toMatchObject({ "X-CSRF-Token": "csrf" });
    expect(request?.headers).not.toHaveProperty("Content-Type");
  });
});
