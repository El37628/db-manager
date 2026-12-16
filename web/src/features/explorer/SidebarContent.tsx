import * as React from "react";
import {
  Database,
  LayoutGrid,
  ListChecks,
  Search,
  Server,
  Settings,
  TerminalSquare,
} from "lucide-react";
import { Link, NavLink } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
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

export function SidebarContent({
  onNavigate,
  idPrefix = "desktop",
}: {
  onNavigate?: () => void;
  idPrefix?: string;
}) {
  const [filterText, setFilterText] = React.useState("");
  const density = useWorkspaceStore((s) => s.density);
  const filterId = `${idPrefix}-explorer-filter`;

  const normalizedQuery = filterText.trim().toLowerCase();
  const visibleItems = React.useMemo(() => {
    if (!normalizedQuery) {
      return NAV_ITEMS;
    }
    return NAV_ITEMS.filter((item) => item.label.toLowerCase().includes(normalizedQuery));
  }, [normalizedQuery]);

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

      <section aria-labelledby={`${idPrefix}-schema-heading`} className="space-y-2">
        <h2
          id={`${idPrefix}-schema-heading`}
          className="px-2 text-xs font-semibold text-ink-secondary"
        >
          Schema explorer
        </h2>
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
                Database tree browsing activates once profiles are added in Phase 2.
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
      </section>
    </div>
  );
}
