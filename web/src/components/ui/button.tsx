import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-md text-sm font-medium transition-[background-color,border-color,color,transform] duration-150 ease-out enabled:active:scale-[0.96] disabled:pointer-events-none disabled:opacity-50 cursor-pointer disabled:cursor-not-allowed shrink-0",
  {
    variants: {
      variant: {
        primary:
          "bg-accent text-accent-ink hover:bg-accent-hover border border-transparent",
        secondary:
          "bg-surface text-ink border border-line-strong hover:bg-hover",
        ghost:
          "bg-transparent text-ink-secondary hover:bg-hover hover:text-ink border border-transparent",
        destructive:
          "bg-danger-solid text-accent-ink hover:bg-danger-solid-hover border border-transparent",
      },
      size: {
        sm: "h-8 px-3 text-[0.8125rem]",
        md: "h-9 px-3.5 text-sm",
        icon: "size-9 p-0",
      },
    },
    defaultVariants: {
      variant: "secondary",
      size: "md",
    },
  },
);

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  disablePressScale?: boolean;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, disablePressScale = false, type = "button", ...props }, ref) => {
    return (
      <button
        ref={ref}
        type={type}
        className={cn(
          buttonVariants({ variant, size }),
          disablePressScale && "enabled:active:scale-100",
          className,
        )}
        {...props}
      />
    );
  },
);
Button.displayName = "Button";
