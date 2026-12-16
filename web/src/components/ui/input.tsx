import * as React from "react";
import { cn } from "@/lib/utils";

export const Input = React.forwardRef<
  HTMLInputElement,
  React.InputHTMLAttributes<HTMLInputElement>
>(({ className, type = "text", ...props }, ref) => {
  return (
    <input
      ref={ref}
      type={type}
      className={cn(
        "flex h-9 w-full min-w-0 rounded-md border border-line-strong bg-surface px-3 py-1.5 text-base sm:text-sm leading-[1.5] text-ink placeholder:text-ink-muted transition-[border-color,background-color] duration-150 ease-out disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-danger-solid",
        className,
      )}
      {...props}
    />
  );
});
Input.displayName = "Input";
