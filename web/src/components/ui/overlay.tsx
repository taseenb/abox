import { Ellipsis, type LucideIcon } from "lucide-react";
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";

/**
 * Floating things anchored to an element: a tooltip, a menu. A portal on `<body>` (a sticky header's backdrop filter
 * would contain a fixed child), placed below its anchor (above when there is no room), kept on screen, moved with a
 * scroll or a resize.
 */

const MARGIN = 8;

/** Places the floating element (no state: its style, before the browser paints) and follows a scroll or a resize. */
function useAnchored(anchor: RefObject<HTMLElement | null>, floating: RefObject<HTMLElement | null>, open: boolean, align: "start" | "end" | "center") {
  useLayoutEffect(() => {
    if (!open) return;
    const measure = () => {
      const element = floating.current;
      const a = anchor.current?.getBoundingClientRect();
      if (element === null || a === undefined) return;
      const f = element.getBoundingClientRect();
      const below = a.bottom + 4;
      const top = below + f.height > window.innerHeight - MARGIN && a.top - 4 - f.height >= MARGIN ? a.top - 4 - f.height : below;
      const wanted = align === "start" ? a.left : align === "end" ? a.right - f.width : a.left + a.width / 2 - f.width / 2;
      element.style.setProperty("top", `${top}px`);
      element.style.setProperty("left", `${Math.max(MARGIN, Math.min(wanted, window.innerWidth - MARGIN - f.width))}px`);
    };
    measure();
    window.addEventListener("scroll", measure, true);
    window.addEventListener("resize", measure);
    return () => {
      window.removeEventListener("scroll", measure, true);
      window.removeEventListener("resize", measure);
    };
  }, [open, anchor, floating, align]);
}

/** Closes on Escape (focus back on the anchor), on a press outside both, and when focus leaves both. */
function useDismiss(open: boolean, close: (refocus: boolean) => void, refs: Array<RefObject<HTMLElement | null>>) {
  useEffect(() => {
    if (!open) return;
    const inside = (node: EventTarget | null) => node instanceof Node && refs.some((ref) => ref.current?.contains(node) === true);
    const onDown = (event: PointerEvent) => {
      if (!inside(event.target)) close(false);
    };
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        close(true);
      }
    };
    const onFocus = (event: FocusEvent) => {
      if (!inside(event.target)) close(false);
    };
    document.addEventListener("pointerdown", onDown, true);
    document.addEventListener("keydown", onKey, true);
    document.addEventListener("focusin", onFocus);
    return () => {
      document.removeEventListener("pointerdown", onDown, true);
      document.removeEventListener("keydown", onKey, true);
      document.removeEventListener("focusin", onFocus);
    };
    // the refs are stable objects
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, close]);
}

const FLOATING = "fixed z-50 rounded-xl border bg-card text-card-foreground shadow-lg shadow-black/10";

/** A short label shown on hover and focus. It repeats the element's accessible name, so it is hidden from screen readers. */
export function Tooltip({ content, children, className }: { content: string; children: ReactNode; className?: string }) {
  const anchor = useRef<HTMLSpanElement>(null);
  const floating = useRef<HTMLSpanElement>(null);
  const [open, setOpen] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  const show = () => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setOpen(true), 400);
  };
  const hide = () => {
    window.clearTimeout(timer.current);
    setOpen(false);
  };
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useAnchored(anchor, floating, open, "center");
  return (
    <span ref={anchor} className={cn("inline-flex", className)} onPointerEnter={show} onPointerLeave={hide} onFocus={show} onBlur={hide}>
      {children}
      {open
        ? createPortal(
            <span
              ref={floating}
              aria-hidden="true"
              data-tooltip=""
             
              className="pointer-events-none fixed z-50 rounded-xl bg-foreground px-2 py-1 text-label whitespace-nowrap text-background shadow-md"
            >
              {content}
            </span>,
            document.body,
          )
        : null}
    </span>
  );
}

export interface MenuItem {
  label: string;
  icon?: LucideIcon;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
}

/**
 * The `⋯` menu at a row's end: the actions that do not earn a button. Arrow keys move, Enter picks, Escape and Tab close
 * it and give the focus back to its button (Tab's next press moves on from there).
 */
export function Menu({ label, items, icon: Icon = Ellipsis }: { label: string; items: MenuItem[]; icon?: LucideIcon }) {
  const anchor = useRef<HTMLButtonElement>(null);
  const floating = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const id = useId();
  const close = useCallback((refocus: boolean) => {
    setOpen(false);
    if (refocus) anchor.current?.focus();
  }, []);
  useDismiss(open, close, [anchor, floating]);
  useAnchored(anchor, floating, open, "end");
  useEffect(() => {
    if (open) floating.current?.querySelector<HTMLElement>('[role="menuitem"]:not([disabled])')?.focus();
  }, [open]);
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const all = [...(floating.current?.querySelectorAll<HTMLElement>('[role="menuitem"]:not([disabled])') ?? [])];
    const at = all.indexOf(document.activeElement as HTMLElement);
    const go = (i: number) => all[(i + all.length) % all.length]?.focus();
    if (event.key === "ArrowDown") go(at + 1);
    else if (event.key === "ArrowUp") go(at - 1);
    else if (event.key === "Home") go(0);
    else if (event.key === "End") go(all.length - 1);
    else if (event.key === "Tab") close(true);
    else return;
    event.preventDefault();
  };
  return (
    <>
      <Button
        ref={anchor}
        variant="ghost"
        size="icon-sm"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((was) => !was)}
      >
        <Icon />
      </Button>
      {open
        ? createPortal(
            <div ref={floating} id={id} role="menu" aria-label={label} className={cn(FLOATING, "min-w-44 p-1")} onKeyDown={onKeyDown}>
              {items.map((item) => {
                const ItemIcon = item.icon;
                return (
                  <button
                    key={item.label}
                    type="button"
                    role="menuitem"
                    disabled={item.disabled}
                    onClick={() => {
                      close(true);
                      item.onSelect();
                    }}
                    className={cn(
                      "flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-meta hover:bg-raised focus-visible:bg-raised focus-visible:-outline-offset-2 disabled:opacity-50",
                      item.danger === true ? "text-destructive" : "text-foreground",
                    )}
                  >
                    {ItemIcon !== undefined ? <ItemIcon aria-hidden="true" className="size-4 shrink-0" /> : null}
                    {item.label}
                  </button>
                );
              })}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}
