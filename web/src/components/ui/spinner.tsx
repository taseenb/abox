import { Cell } from "@/components/look/cells";
import { cn } from "@/lib/cn";

const SIZE = { sm: "size-3.5", default: "size-4" } as const;

/**
 * Work in flight: a cell that comes on and goes off (`Cell`, 16 px). Without a `label` it only decorates (inside something that
 * already says so, a "Saving…" button); with one it is a status, its label read out, or shown beside it with
 * `showLabel`.
 */
export function Spinner({ label, showLabel = false, size = "default", className }: { label?: string; showLabel?: boolean; size?: keyof typeof SIZE; className?: string }) {
  const icon = <Cell size={16} className={cn(SIZE[size], label === undefined && className)} />;
  if (label === undefined) return icon;
  return (
    <span role="status" className={cn("inline-flex items-center gap-2 text-body text-muted-foreground", className)}>
      {icon}
      <span className={showLabel ? undefined : "sr-only"}>{label}</span>
    </span>
  );
}
