import * as React from "react";
import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

const FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export function ModalDialog({
  open,
  onClose,
  title,
  description,
  returnFocusTo,
  size = "md",
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  returnFocusTo?: React.RefObject<HTMLElement | null>;
  size?: "sm" | "md" | "lg";
  children: React.ReactNode;
}) {
  const titleId = React.useId();
  const descId = React.useId();
  const panelRef = React.useRef<HTMLDivElement | null>(null);
  const closeBtnRef = React.useRef<HTMLButtonElement | null>(null);
  const wasOpenRef = React.useRef(false);

  React.useEffect(() => {
    if (open) {
      wasOpenRef.current = true;
      closeBtnRef.current?.focus();
    } else if (wasOpenRef.current) {
      wasOpenRef.current = false;
      returnFocusTo?.current?.focus();
    }
  }, [open, returnFocusTo]);

  React.useEffect(() => {
    if (!open) {
      return;
    }
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
        return;
      }
      if (event.key === "Tab" && panelRef.current) {
        const focusables = Array.from(
          panelRef.current.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
        ).filter((el) => !el.hasAttribute("disabled") && el.tabIndex !== -1);
        if (focusables.length === 0) {
          return;
        }
        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        if (!first || !last) {
          return;
        }
        if (event.shiftKey && document.activeElement === first) {
          event.preventDefault();
          last.focus();
        } else if (!event.shiftKey && document.activeElement === last) {
          event.preventDefault();
          first.focus();
        }
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [open, onClose]);

  if (!open) {
    return null;
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div
        aria-hidden="true"
        className="fixed inset-0 bg-scrim transition-opacity duration-150 ease-out"
        onClick={onClose}
      />
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descId : undefined}
        className={cn(
          "relative z-10 flex max-h-[90dvh] w-full flex-col rounded-lg bg-surface text-ink overlay-elevation overscroll-contain-panel overflow-hidden",
          size === "sm" && "max-w-md",
          size === "md" && "max-w-xl",
          size === "lg" && "max-w-2xl",
        )}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 border-b border-line ps-5 pe-3 py-3.5">
          <div className="min-w-0 space-y-1">
            <h2 id={titleId} className="text-base font-semibold leading-[1.3] text-ink">
              {title}
            </h2>
            {description ? (
              <p id={descId} className="text-sm leading-[1.45] text-ink-secondary">
                {description}
              </p>
            ) : null}
          </div>
          <Button
            ref={closeBtnRef}
            variant="ghost"
            size="icon"
            aria-label="Close dialog"
            onClick={onClose}
          >
            <X className="size-4 shrink-0" strokeWidth={1.5} aria-hidden="true" />
          </Button>
        </div>
        <div className="flex-1 overflow-y-auto overscroll-contain-panel p-5">
          {children}
        </div>
      </div>
    </div>
  );
}
