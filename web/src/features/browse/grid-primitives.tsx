import * as React from "react";
import { Badge } from "@/components/ui/badge";
import type { CellPayload } from "@/lib/api/client";
import { useVirtualBoxMetrics } from "@/lib/dom/virtual-layout";
import { formatBytes } from "@/lib/formatters/format";
import { cn } from "@/lib/utils";

export function CellPreview({ cell }: { cell: CellPayload }) {
  if (cell.is_null) {
    return (
      <Badge tone="neutral" className="font-mono text-[0.6875rem]">
        NULL
      </Badge>
    );
  }
  if (cell.is_binary) {
    return (
      <Badge tone="warning" className="font-mono text-[0.6875rem]">
        Binary · {formatBytes(cell.byte_length)}
      </Badge>
    );
  }
  const txt = cell.text ?? "";
  if (txt === "") {
    return <span className="font-mono text-xs italic text-ink-muted">(empty)</span>;
  }
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <span className="truncate font-mono text-xs tabular-nums text-ink">
        <bdi>{txt}</bdi>
      </span>
      {cell.truncated ? (
        <Badge tone="info" className="shrink-0 text-[0.6875rem]">
          Truncated
        </Badge>
      ) : null}
    </span>
  );
}

export function VirtualHeaderRow({
  headerHeight,
  totalWidth,
  leftPad,
  rightPad,
  children,
}: {
  headerHeight: number;
  totalWidth: number;
  leftPad: number;
  rightPad: number;
  children: React.ReactNode;
}) {
  const rowRef = React.useRef<HTMLDivElement | null>(null);
  const leftRef = React.useRef<HTMLDivElement | null>(null);
  const rightRef = React.useRef<HTMLDivElement | null>(null);

  useVirtualBoxMetrics(rowRef, { width: `${totalWidth}px`, height: `${headerHeight}px` });
  useVirtualBoxMetrics(leftRef, { width: `${leftPad}px` });
  useVirtualBoxMetrics(rightRef, { width: `${rightPad}px` });

  return (
    <div
      ref={rowRef}
      role="row"
      className="sticky top-0 z-20 flex border-b border-line bg-subtle text-xs font-medium text-ink-secondary"
    >
      <div ref={leftRef} className="shrink-0" aria-hidden="true" />
      {children}
      <div ref={rightRef} className="shrink-0" aria-hidden="true" />
    </div>
  );
}

export function VirtualGridRow({
  topOffset,
  height,
  totalWidth,
  leftPad,
  rightPad,
  children,
}: {
  topOffset: number;
  height: number;
  totalWidth: number;
  leftPad: number;
  rightPad: number;
  children: React.ReactNode;
}) {
  const rowRef = React.useRef<HTMLDivElement | null>(null);
  const leftRef = React.useRef<HTMLDivElement | null>(null);
  const rightRef = React.useRef<HTMLDivElement | null>(null);

  useVirtualBoxMetrics(rowRef, {
    width: `${totalWidth}px`,
    height: `${height}px`,
    transform: `translate3d(0, ${topOffset}px, 0)`,
  });
  useVirtualBoxMetrics(leftRef, { width: `${leftPad}px` });
  useVirtualBoxMetrics(rightRef, { width: `${rightPad}px` });

  return (
    <div
      ref={rowRef}
      role="row"
      className="absolute top-0 start-0 flex items-stretch border-b border-line bg-surface hover:bg-hover transition-[background-color] duration-150 ease-out"
    >
      <div ref={leftRef} className="shrink-0" aria-hidden="true" />
      {children}
      <div ref={rightRef} className="shrink-0" aria-hidden="true" />
    </div>
  );
}

export function VirtualGridCell({
  width,
  height,
  selected,
  onClick,
  ariaLabel,
  children,
}: {
  width: number;
  height: number;
  selected: boolean;
  onClick: () => void;
  ariaLabel: string;
  children: React.ReactNode;
}) {
  const cellRef = React.useRef<HTMLDivElement | null>(null);
  useVirtualBoxMetrics(cellRef, { width: `${width}px`, height: `${height}px` });

  return (
    <div ref={cellRef} role="gridcell" className="flex shrink-0 border-e border-line">
      <button
        type="button"
        onClick={onClick}
        aria-label={ariaLabel}
        aria-pressed={selected}
        className={cn(
          "flex h-full w-full min-w-0 items-center px-2.5 text-start cursor-pointer transition-[background-color] duration-150 ease-out",
          selected ? "bg-accent-tint ring-1 ring-inset ring-accent" : "hover:bg-hover",
        )}
      >
        {children}
      </button>
    </div>
  );
}
