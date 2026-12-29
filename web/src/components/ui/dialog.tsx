import { useEffect, useId, useLayoutEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { cn } from "@/lib/cn";

import { holdTab, topmost } from "./modal";

/** In a portal on `<body>`: a sticky header's backdrop filter would otherwise contain it. Without `onClose` (an
 * operation in flight) Escape and the backdrop do nothing. Tab stays in the panel (`holdTab`). */
export function Dialog({
  title,
  children,
  actions,
  onClose,
  wide = false,
}: {
  title: ReactNode;
  children: ReactNode;
  actions: ReactNode;
  onClose?: (() => void) | undefined;
  wide?: boolean;
}) {
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);
  // Escape reads the latest onClose; the focus effect below runs once, when the dialog opens
  const close = useRef(onClose);
  useLayoutEffect(() => {
    close.current = onClose;
  });
  useEffect(() => {
    const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    (panel.current?.querySelector<HTMLElement>("[data-autofocus]") ?? panel.current)?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape" && topmost(panel.current)) close.current?.();
      holdTab(panel.current, event);
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      before?.focus();
    };
  }, []);
  return createPortal(
    <div className="fixed inset-0 z-50 grid place-items-center p-4">
      <div aria-hidden="true" className="absolute inset-0 bg-black/45 backdrop-blur-[2px]" onClick={onClose} />
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={cn(
          "relative w-full space-y-4 rounded-2xl border bg-card p-6 text-card-foreground shadow-2xl shadow-black/20 outline-none",
          wide ? "max-h-[90svh] max-w-3xl overflow-y-auto" : "max-w-md",
        )}
      >
        <h2 id={titleId} className="text-title font-semibold tracking-[-0.01em]">
          {title}
        </h2>
        <div className="space-y-3 text-body text-muted-foreground [&_code]:text-foreground">{children}</div>
        <div className="flex flex-wrap justify-end gap-2">{actions}</div>
      </div>
    </div>,
    document.body,
  );
}
