import * as React from "react";
import { cn } from "@/lib/utils";

export const Select = React.forwardRef<
  HTMLSelectElement,
  React.SelectHTMLAttributes<HTMLSelectElement>
>(({ className, children, ...props }, ref) => {
  return (
    <select
      ref={ref}
      className={cn(
        "flex h-9 w-full min-w-0 rounded-md border border-line-strong bg-surface px-3 py-1.5 text-base sm:text-sm leading-[1.5] text-ink transition-[border-color,background-color] duration-150 ease-out disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-danger-solid",
        className,
      )}
      {...props}
    >
      {children}
    </select>
  );
});
Select.displayName = "Select";
