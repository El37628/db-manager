import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronRight,
  Database,
  Eye,
  LayoutGrid,
  ListChecks,
  Plus,
  RefreshCw,
  Search,
  Server,
  Settings,
  Table2,
  TerminalSquare,
} from "lucide-react";
import { Link, NavLink, useNavigate, useParams } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { SchemaOperationDialog } from "@/features/explorer/SchemaOperationDialog";
import { fetchSchemas, fetchTables } from "@/lib/api/client";
import {
  useAuthMeQuery,
  useConnectionsQuery,
  useSchemasQuery,
  useTablesQuery,
} from "@/lib/api/queries";
import { formatNumber } from "@/lib/formatters/format";
import { cn } from "@/lib/utils";
import { useWorkspaceStore } from "@/stores/workspace-store";

interface NavItem {
  to: string;
  label: string;
  icon: React.ComponentType<{ className?: string; strokeWidth?: number; "aria-hidden"?: boolean }>;
  end?: boolean;
}

const NAV_ITEMS: NavItem[] = [
  { to: "/", label: "Workspace", icon: LayoutGrid, end: true },
  { to: "/connections", label: "Connections", icon: Server },
  { to: "/sql", label: "SQL", icon: TerminalSquare },
  { to: "/jobs", label: "Jobs", icon: ListChecks },
  { to: "/settings", label: "Settings", icon: Settings },
];

function SchemaBranch({
  connectionId,
  schemaName,
  filterQuery,
  expanded,
  canWrite,
  onToggle,
  onCreateTable,
  onNavigate,
}: {
  connectionId: string;
  schemaName: string;
  filterQuery: string;
  expanded: boolean;
  canWrite: boolean;
  onToggle: () => void;
  onCreateTable: (schemaName: string) => void;
  onNavigate?: () => void;
}) {
  const params = useParams();
  const openTableTab = useWorkspaceStore((s) => s.openTableTab);
  const tablesQuery = useTablesQuery(connectionId, schemaName, expanded);
  const tables = React.useMemo(() => tablesQuery.data?.tables ?? [], [tablesQuery.data]);
  const filteredTables = React.useMemo(() => {
    if (!filterQuery) {
      return tables;
    }
    if (schemaName.toLowerCase().includes(filterQuery)) {
      return tables;
    }
    return tables.filter((t) => t.name.toLowerCase().includes(filterQuery));
  }, [tables, filterQuery, schemaName]);

  return (
    <li className="space-y-0.5">
      <button
        type="button"
        aria-expanded={expanded}
        onClick={onToggle}
        className="flex w-full min-h-8 items-center gap-1.5 rounded-md px-2 py-1 text-start text-xs font-medium text-ink transition-[background-color,color] duration-150 ease-out hover:bg-hover cursor-pointer"
      >
        {expanded ? (
          <ChevronDown className="size-3.5 shrink-0 text-ink-muted" strokeWidth={1.5} aria-hidden="true" />
        ) : (
          <ChevronRight className="size-3.5 shrink-0 text-ink-muted" strokeWidth={1.5} aria-hidden="true" />
        )}
        <Database className="size-3.5 shrink-0 text-accent-fg" strokeWidth={1.5} aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate">
          <bdi>{schemaName}</bdi>
        </span>
      </button>

      {expanded ? (
        <div className="ms-4 border-s border-line ps-2 space-y-0.5">
          {tablesQuery.isPending ? (
            <p className="px-2 py-1 text-xs text-ink-muted">Loading tables…</p>
          ) : tablesQuery.isError ? (
            <p className="px-2 py-1 text-xs text-danger-fg">Failed to load tables.</p>
          ) : (
            <>
              {filteredTables.length === 0 ? (
                <p className="px-2 py-1 text-xs text-ink-muted">
                  {filterQuery ? "No matching tables." : "No accessible tables."}
                </p>
              ) : (
                <ul className="space-y-0.5">
                  {filteredTables.map((tbl) => {
                    const isView = tbl.type.toUpperCase().includes("VIEW");
                    const isSelected =
                      params.connectionId === connectionId &&
                      params.schema === schemaName &&
                      params.table === tbl.name;
                    return (
                      <li key={tbl.name}>
                        <Link
                          to={`/connections/${encodeURIComponent(connectionId)}/schemas/${encodeURIComponent(schemaName)}/tables/${encodeURIComponent(tbl.name)}`}
                          onClick={() => {
                            openTableTab({ connectionId, schema: schemaName, table: tbl.name });
                            onNavigate?.();
                          }}
                          className={cn(
                            "flex min-h-8 items-center justify-between gap-2 rounded-md px-2 py-1 text-xs transition-[background-color,color] duration-150 ease-out",
                            isSelected
                              ? "bg-accent-tint text-accent-fg font-medium"
                              : "text-ink-secondary hover:bg-hover hover:text-ink",
                          )}
                        >
                          <span className="flex min-w-0 items-center gap-1.5">
                            {isView ? (
                              <Eye className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            ) : (
                              <Table2 className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                            )}
                            <span className="truncate">
                              <bdi>{tbl.name}</bdi>
                            </span>
                          </span>
                          {isView ? (
                            <span className="shrink-0 text-[0.6875rem] text-ink-muted">view</span>
                          ) : tbl.estimated_rows !== null ? (
                            <span className="shrink-0 font-mono text-[0.6875rem] text-ink-muted tabular-nums">
                              ~{formatNumber(tbl.estimated_rows)}
                            </span>
                          ) : null}
                        </Link>
                      </li>
                    );
                  })}
                </ul>
              )}
              {canWrite ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => onCreateTable(schemaName)}
                  className="w-full justify-start gap-1.5 px-2 text-xs font-medium text-ink-secondary hover:text-ink"
                >
                  <Plus className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden="true" />
                  <span>New table</span>
                </Button>
              ) : null}
            </>
          )}
        </div>
      ) : null}
    </li>
  );
}

export function SidebarContent({
  onNavigate,
  idPrefix = "desktop",
}: {
  onNavigate?: () => void;
  idPrefix?: string;
}) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [filterText, setFilterText] = React.useState("");
  const [refreshing, setRefreshing] = React.useState(false);
  const [createTableSchema, setCreateTableSchema] = React.useState<string | null>(null);

  const density = useWorkspaceStore((s) => s.density);
  const activeConnectionId = useWorkspaceStore((s) => s.activeConnectionId);
  const expandedSchemasMap = useWorkspaceStore((s) => s.expandedSchemas);
  const setActiveConnectionId = useWorkspaceStore((s) => s.setActiveConnectionId);
  const toggleSchemaExpanded = useWorkspaceStore((s) => s.toggleSchemaExpanded);
  const openTableTab = useWorkspaceStore((s) => s.openTableTab);
  const announce = useWorkspaceStore((s) => s.announce);

  const { connectionId: routeConnectionId } = useParams();
  const lastRouteConnRef = React.useRef<string | undefined>(undefined);
  const meQuery = useAuthMeQuery(true);
  const isAuthenticated = Boolean(meQuery.data?.user);
  const connectionsQuery = useConnectionsQuery(isAuthenticated);
  const connections = React.useMemo(
    () => connectionsQuery.data ?? [],
    [connectionsQuery.data],
  );

  React.useEffect(() => {
    if (!isAuthenticated || connections.length === 0) {
      return;
    }
    const routeChanged = routeConnectionId !== lastRouteConnRef.current;
    if (routeConnectionId && connections.some((c) => c.id === routeConnectionId)) {
      if (routeChanged || !activeConnectionId) {
        lastRouteConnRef.current = routeConnectionId;
        if (activeConnectionId !== routeConnectionId) {
          setActiveConnectionId(routeConnectionId);
        }
        return;
      }
    } else {
      lastRouteConnRef.current = routeConnectionId;
    }
    if (!activeConnectionId || !connections.some((c) => c.id === activeConnectionId)) {
      const first = connections[0];
      if (first) {
        setActiveConnectionId(first.id);
      }
    }
  }, [
    isAuthenticated,
    connections,
    routeConnectionId,
    activeConnectionId,
    setActiveConnectionId,
  ]);

  const schemasQuery = useSchemasQuery(isAuthenticated ? activeConnectionId : null);
  const schemas = React.useMemo(() => schemasQuery.data?.schemas ?? [], [schemasQuery.data]);
  const expandedForConn = activeConnectionId ? (expandedSchemasMap[activeConnectionId] ?? []) : [];
  const activeConnection = React.useMemo(
    () => connections.find((c) => c.id === activeConnectionId) ?? null,
    [connections, activeConnectionId],
  );
  const canWriteActive = Boolean(
    activeConnection && !activeConnection.read_only && activeConnection.can_write,
  );

  const filterId = `${idPrefix}-explorer-filter`;
  const connSelectId = `${idPrefix}-explorer-connection`;
  const normalizedQuery = filterText.trim().toLowerCase();

  const visibleItems = React.useMemo(() => {
    if (!normalizedQuery) {
      return NAV_ITEMS;
    }
    return NAV_ITEMS.filter((item) => item.label.toLowerCase().includes(normalizedQuery));
  }, [normalizedQuery]);

  const visibleSchemas = React.useMemo(() => {
    if (!normalizedQuery) {
      return schemas;
    }
    return schemas.filter((s) => {
      if (s.name.toLowerCase().includes(normalizedQuery)) {
        return true;
      }
      if (!activeConnectionId) {
        return false;
      }
      const cachedTables = queryClient.getQueryData<{ tables: Array<{ name: string }> }>([
        "explorer",
        activeConnectionId,
        "tables",
        s.name,
      ]);
      return Boolean(
        cachedTables?.tables.some((t) => t.name.toLowerCase().includes(normalizedQuery)),
      );
    });
  }, [schemas, normalizedQuery, activeConnectionId, queryClient]);

  const handleRefreshSchemas = async () => {
    if (!activeConnectionId) {
      return;
    }
    setRefreshing(true);
    try {
      const freshSchemas = await fetchSchemas(activeConnectionId, true);
      queryClient.setQueryData(["explorer", activeConnectionId, "schemas"], freshSchemas);
      for (const schemaName of expandedForConn) {
        const freshTables = await fetchTables(activeConnectionId, schemaName, true);
        queryClient.setQueryData(
          ["explorer", activeConnectionId, "tables", schemaName],
          freshTables,
        );
      }
      announce("Schema explorer refreshed");
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <div className="flex h-full min-w-0 flex-col gap-5">
      <div className="space-y-1.5">
        <label htmlFor={filterId} className="block px-2 text-xs font-medium text-ink-secondary">
          Filter views
        </label>
        <div className="relative flex items-center">
          <Search
            className="pointer-events-none absolute start-2.5 size-3.5 shrink-0 text-ink-muted"
            strokeWidth={1.5}
            aria-hidden={true}
          />
          <Input
            id={filterId}
            name="explorerFilter"
            type="search"
            value={filterText}
            onChange={(e) => setFilterText(e.target.value)}
            placeholder="e.g. Connections"
            className="ps-8 h-9 sm:h-8"
          />
        </div>
      </div>

      <nav aria-label="Primary workspace navigation" className="space-y-1">
        <p className="px-2 pb-1 text-xs font-semibold text-ink-secondary">
          Views
        </p>
        {visibleItems.length > 0 ? (
          <ul className="space-y-0.5">
            {visibleItems.map((item) => {
              const Icon = item.icon;
              return (
                <li key={item.to}>
                  <NavLink
                    to={item.to}
                    end={item.end}
                    onClick={onNavigate}
                    className={({ isActive }) =>
                      cn(
                        "flex items-center gap-2.5 rounded-md px-2.5 text-[0.8125rem] font-medium transition-[background-color,color] duration-150 ease-out",
                        density === "compact" ? "min-h-8 py-1" : "min-h-9 py-1.5",
                        isActive
                          ? "bg-accent-tint text-accent-fg"
                          : "text-ink-secondary hover:bg-hover hover:text-ink",
                      )
                    }
                  >
                    <Icon className="size-4 shrink-0" strokeWidth={1.5} aria-hidden={true} />
                    <span className="truncate">{item.label}</span>
                  </NavLink>
                </li>
              );
            })}
          </ul>
        ) : (
          <div className="rounded-md border border-line bg-surface p-3 text-start space-y-2">
            <p className="text-xs text-ink-secondary break-words">
              No views match “<bdi>{filterText}</bdi>”.
            </p>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setFilterText("")}
              className="w-full"
            >
              Clear filter
            </Button>
          </div>
        )}
      </nav>

      <section aria-labelledby={`${idPrefix}-schema-heading`} className="space-y-2.5">
        <div className="flex items-center justify-between gap-2 px-2">
          <h2
            id={`${idPrefix}-schema-heading`}
            className="text-xs font-semibold text-ink-secondary"
          >
            Schema explorer
          </h2>
          {activeConnectionId ? (
            <Button
              variant="ghost"
              size="icon"
              className="size-7"
              aria-label="Refresh schema explorer"
              disabled={refreshing}
              onClick={() => void handleRefreshSchemas()}
            >
              <RefreshCw
                className={cn("size-3.5 shrink-0", refreshing && "animate-spin")}
                strokeWidth={1.5}
                aria-hidden="true"
              />
            </Button>
          ) : null}
        </div>

        {connections.length === 0 ? (
          <div className="rounded-lg border border-line bg-surface p-3 space-y-2.5">
            <div className="flex items-start gap-2">
              <Database
                className="mt-0.5 size-4 shrink-0 text-ink-muted"
                strokeWidth={1.5}
                aria-hidden={true}
              />
              <div className="min-w-0 space-y-1">
                <p className="text-xs font-medium text-ink">No active connection</p>
                <p className="text-xs leading-[1.45] text-ink-secondary">
                  Add or select a connection profile to inspect accessible databases and tables.
                </p>
              </div>
            </div>
            <Link
              to="/connections"
              onClick={onNavigate}
              className="inline-flex h-8 w-full items-center justify-center rounded-md border border-line-strong bg-surface px-2.5 text-xs font-medium text-ink transition-[background-color,color] duration-150 ease-out hover:bg-hover"
            >
              Go to connections
            </Link>
          </div>
        ) : (
          <div className="space-y-2">
            <div className="space-y-1">
              <Label htmlFor={connSelectId} className="px-2 text-xs text-ink-secondary">
                Active connection
              </Label>
              <Select
                id={connSelectId}
                name="activeConnection"
                value={activeConnectionId ?? ""}
                onChange={(e) => setActiveConnectionId(e.target.value || null)}
                className="h-9 sm:h-8 text-xs"
              >
                {connections.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name} ({c.dialect})
                  </option>
                ))}
              </Select>
            </div>

            {schemasQuery.isPending ? (
              <p className="px-2 text-xs text-ink-secondary">Loading schemas…</p>
            ) : schemasQuery.isError ? (
              <div className="rounded-md border border-line bg-danger-bg p-2.5 text-xs text-danger-fg space-y-2">
                <p>Unable to list schemas for this connection.</p>
                <Button variant="secondary" size="sm" onClick={() => void handleRefreshSchemas()}>
                  Retry
                </Button>
              </div>
            ) : visibleSchemas.length === 0 ? (
              <p className="px-2 text-xs text-ink-secondary">
                {normalizedQuery ? "No loaded schemas match filter." : "No accessible schemas found."}
              </p>
            ) : (
              <ul className="space-y-1">
                {visibleSchemas.map((s) => (
                  <SchemaBranch
                    key={s.name}
                    connectionId={activeConnectionId!}
                    schemaName={s.name}
                    filterQuery={normalizedQuery}
                    expanded={expandedForConn.includes(s.name)}
                    canWrite={canWriteActive}
                    onToggle={() => toggleSchemaExpanded(activeConnectionId!, s.name)}
                    onCreateTable={(schemaName) => setCreateTableSchema(schemaName)}
                    onNavigate={onNavigate}
                  />
                ))}
              </ul>
            )}
          </div>
        )}
      </section>

      {createTableSchema && activeConnectionId ? (
        <SchemaOperationDialog
          open={createTableSchema !== null}
          operation="create_table"
          connectionId={activeConnectionId}
          schema={createTableSchema}
          table=""
          existingColumns={[]}
          onClose={() => setCreateTableSchema(null)}
          onApplied={(_op, targetTable) => {
            const schemaName = createTableSchema;
            const connId = activeConnectionId;
            setCreateTableSchema(null);
            if (!connId || !schemaName) {
              return;
            }
            void queryClient.invalidateQueries({
              queryKey: ["explorer", connId, "tables", schemaName],
            });
            void queryClient.invalidateQueries({
              queryKey: ["explorer", connId, "schemas"],
            });
            if (targetTable) {
              announce(`Created table ${schemaName}.${targetTable}`);
              openTableTab({ connectionId: connId, schema: schemaName, table: targetTable });
              navigate(
                `/connections/${encodeURIComponent(connId)}/schemas/${encodeURIComponent(schemaName)}/tables/${encodeURIComponent(targetTable)}?view=structure`,
              );
              onNavigate?.();
            }
          }}
        />
      ) : null}
    </div>
  );
}
