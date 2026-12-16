import { AlertTriangle, Info } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import type { SqlExplainResponse } from "@/lib/api/client";
import { formatNumber } from "@/lib/formatters/format";

export function ExplainPanel({ explain }: { explain: SqlExplainResponse }) {
  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle>Query execution plan (EXPLAIN)</CardTitle>
            <CardDescription>
              Optimizer estimate on {explain.dialect.toUpperCase()} {explain.version} ({explain.duration_ms} ms) — estimates are approximate, not exact row counts.
            </CardDescription>
          </div>
          <Badge tone="info" className="font-mono tabular-nums">
            Max est. {formatNumber(explain.estimated_rows_max)} rows
          </Badge>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {explain.warnings.length > 0 ? (
          <ul className="space-y-1.5" aria-label="Query plan advisory warnings">
            {explain.warnings.map((w) => (
              <li
                key={w}
                className="flex items-start gap-2 rounded-md border border-line bg-warning-bg px-3 py-2 text-xs text-warning-fg"
              >
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                <span>{w}</span>
              </li>
            ))}
          </ul>
        ) : (
          <div className="flex items-center gap-2 rounded-md border border-line bg-subtle px-3 py-2 text-xs text-ink-secondary">
            <Info className="size-3.5 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
            <span>No full-table scan or filesort warnings reported for this plan.</span>
          </div>
        )}

        <div className="w-full overflow-x-auto rounded-md border border-line">
          <table className="w-full border-collapse text-start text-xs">
            <thead>
              <tr className="border-b border-line bg-subtle text-ink-secondary">
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">id</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">select_type</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">table</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">type</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">possible_keys</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">key</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">rows</th>
                <th scope="col" className="px-2.5 py-2 text-start font-semibold">Extra</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line font-mono tabular-nums text-ink">
              {explain.rows.map((r, i) => (
                <tr key={`${r.id}-${r.table}-${i}`}>
                  <td className="px-2.5 py-1.5">{r.id || "—"}</td>
                  <td className="px-2.5 py-1.5">{r.select_type || "—"}</td>
                  <td className="px-2.5 py-1.5">
                    <bdi>{r.table || "—"}</bdi>
                  </td>
                  <td className="px-2.5 py-1.5">{r.type || "—"}</td>
                  <td className="px-2.5 py-1.5">{r.possible_keys || "—"}</td>
                  <td className="px-2.5 py-1.5">{r.key || "—"}</td>
                  <td className="px-2.5 py-1.5">{formatNumber(r.rows)}</td>
                  <td className="px-2.5 py-1.5">{r.extra || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </CardContent>
    </Card>
  );
}
