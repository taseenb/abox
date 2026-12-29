import type { LucideIcon } from "lucide-react";
import type { ButtonHTMLAttributes, FormEvent, HTMLAttributes, ReactNode, Ref } from "react";

import { DarkLane } from "@/components/look/cells";
import { Button } from "@/components/ui/button";
import { Tooltip } from "@/components/ui/overlay";
import { cn } from "@/lib/cn";


const ICON_SIZES = { sm: "icon-xs", md: "icon-sm", lg: "icon" } as const;

/** An icon-only button: its label is its accessible name and its tooltip. */
export function IconButton({
  icon: Icon,
  label,
  size = "md",
  variant = "ghost",
  tooltip = true,
  ref,
  className,
  ...props
}: {
  icon: LucideIcon;
  label: string;
  size?: keyof typeof ICON_SIZES;
  variant?: "ghost" | "outline" | "danger";
  tooltip?: boolean;
  ref?: Ref<HTMLButtonElement>;
} & Omit<ButtonHTMLAttributes<HTMLButtonElement>, "children">) {
  const button = (
    <Button ref={ref} variant={variant} size={ICON_SIZES[size]} aria-label={label} className={className} {...props}>
      <Icon aria-hidden="true" />
    </Button>
  );
  return tooltip ? <Tooltip content={label}>{button}</Tooltip> : button;
}

/** An on/off switch; its label is beside it, or its accessible name only (`hideLabel`). */
export function Switch({
  checked,
  onChange,
  label,
  hideLabel = false,
  disabled = false,
  className,
  id,
  describedBy,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: string;
  hideLabel?: boolean;
  disabled?: boolean;
  className?: string;
  /** A form field's: its label's `htmlFor` and its note. */
  id?: string;
  describedBy?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      id={id}
      aria-describedby={describedBy}
      aria-checked={checked}
      aria-label={hideLabel ? label : undefined}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn("group inline-flex items-center gap-2 text-meta disabled:opacity-50", className)}
    >
      <span className={cn("relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors", checked ? "border-foreground bg-foreground" : "border-input bg-raised")}>
        <span className={cn("absolute size-3.5 rounded-full shadow-xs transition-transform", checked ? "translate-x-4.5 bg-background" : "translate-x-0.5 bg-muted-foreground")} />
      </span>
      {hideLabel ? null : <span>{label}</span>}
    </button>
  );
}

/** Nothing to show yet: what is missing and what to do about it, over a lane with nothing in it. */
export function EmptyState({ icon: Icon, title, children, action }: { icon: LucideIcon; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-10 text-center">
      <DarkLane />
      <span aria-hidden="true" className="text-muted-foreground">
        <Icon className="size-5" />
      </span>
      <div className="max-w-md space-y-1">
        <p className="text-body font-medium text-foreground">{title}</p>
        {children !== undefined ? <div className="text-meta text-muted-foreground">{children}</div> : null}
      </div>
      {action}
    </div>
  );
}

/**
 * A filter form's fields on one grid (look/scale.css: as many 12 rem columns as fit), its actions at the end. It is a
 * search landmark, named by its label.
 */
export function FilterBar({ label, children, actions, onSubmit }: { label: string; children: ReactNode; actions?: ReactNode; onSubmit?: (event: FormEvent<HTMLFormElement>) => void }) {
  return (
    <form role="search" aria-label={label} onSubmit={onSubmit} className="kit-filters">
      {children}
      {actions !== undefined ? <div className="flex items-end gap-2">{actions}</div> : null}
    </form>
  );
}

/** A key, as on a keyboard. */
export function Kbd({ className, ...props }: HTMLAttributes<HTMLElement>) {
  return <kbd className={cn("inline-flex h-5 min-w-5 items-center justify-center rounded-sm border bg-raised px-1 font-mono text-label text-muted-foreground", className)} {...props} />;
}

/** The shape of what is loading. */
export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden="true" className={cn("animate-pulse rounded-md bg-raised", className)} />;
}
