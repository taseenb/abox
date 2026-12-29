import type { HTMLAttributes, ReactNode } from "react";

import { cn } from "@/lib/cn";
import { TONES, type Tone } from "@/lib/tones";

/** A state as a badge: its tone's icon and a word (colour is never the only signal). */
export function StatusBadge({ tone, children, className, ...props }: { tone: Tone; children: ReactNode } & HTMLAttributes<HTMLSpanElement>) {
  const look = TONES[tone];
  const Icon = look.icon;
  return (
    <span data-tone={tone} className={cn("inline-flex h-6 max-w-full items-center gap-1.5 rounded-md border px-2 text-label font-medium whitespace-nowrap", look.badge, className)} {...props}>
      <Icon aria-hidden="true" className="size-3.5 shrink-0" />
      <span className="truncate">{children}</span>
    </span>
  );
}

/** A state as a dot with its word beside it (or for screen readers only, `hideLabel`). */
export function StatusDot({ tone, children, hideLabel = false, className }: { tone: Tone; children: ReactNode; hideLabel?: boolean; className?: string }) {
  return (
    <span data-tone={tone} className={cn("inline-flex items-center gap-2 text-meta", className)}>
      <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full", TONES[tone].dot, tone === "running" && "animate-breath")} />
      <span className={cn(hideLabel && "sr-only")}>{children}</span>
    </span>
  );
}
