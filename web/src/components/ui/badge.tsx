import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const badgeVariants = cva(
  "inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[0.75rem] font-medium leading-[1.35] whitespace-nowrap shrink-0",
  {
    variants: {
      tone: {
        neutral: "bg-subtle text-ink-secondary border-line",
        info: "bg-accent-tint text-accent-fg border-transparent",
        success: "bg-success-bg text-success-fg border-transparent",
        warning: "bg-warning-bg text-warning-fg border-transparent",
        danger: "bg-danger-bg text-danger-fg border-transparent",
      },
    },
    defaultVariants: {
      tone: "neutral",
    },
  },
);

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, tone, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ tone }), className)} {...props} />;
}
