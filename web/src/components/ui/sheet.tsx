import { X, type LucideIcon } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { IconButton } from "@/components/ui/controls";
import { cn } from "@/lib/cn";

import { holdTab, topmost } from "./modal";

/**
 * A side panel over the page: modal, on the right, the whole width on a phone, with no edge line there (its left border
 * only from sm, where it is narrower than the screen). Escape, the backdrop and the close button close it; focus goes
 * in on open, stays in while open (`holdTab`) and goes back where it was on close.
 */
export function Sheet({
  title,
  icon: Icon,
  description,
  children,
  footer,
  onClose,
  wide = false,
}: {
  title: ReactNode;
  icon?: LucideIcon;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  onClose: () => void;
  wide?: boolean;
}) {
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  useLayoutEffect(() => {
    close.current = onClose;
  });
  useEffect(() => {
    const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    (panel.current?.querySelector<HTMLElement>("[data-autofocus]") ?? panel.current)?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape" && topmost(panel.current)) close.current();
      holdTab(panel.current, event);
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      before?.focus();
    };
  }, []);
  return createPortal(
    <div className="fixed inset-0 z-50 flex justify-end">
      <div aria-hidden="true" className="absolute inset-0 bg-black/40" onClick={() => close.current()} />
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={cn("relative flex h-full w-full flex-col bg-background shadow-2xl shadow-black/20 outline-none sm:border-l", wide ? "sm:max-w-2xl" : "sm:max-w-md")}
      >
        <div className="flex items-start justify-between gap-3 border-b px-4 py-3">
          <div className="flex min-w-0 items-start gap-2">
            {Icon !== undefined ? <Icon aria-hidden="true" className="mt-1 size-4 shrink-0 text-muted-foreground" /> : null}
            <div className="min-w-0">
              <h2 id={titleId} className="text-title font-semibold">
                {title}
              </h2>
              {description !== undefined ? <p className="text-meta text-muted-foreground">{description}</p> : null}
            </div>
          </div>
          <IconButton icon={X} label="Close" tooltip={false} onClick={() => close.current()} />
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4">{children}</div>
        {footer !== undefined ? <div className="border-t px-4 py-3">{footer}</div> : null}
      </div>
    </div>,
    document.body,
  );
}
