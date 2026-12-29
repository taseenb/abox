import { cn } from "@/lib/cn";

const FILL = { default: "bg-chart-1", warning: "bg-warning", danger: "bg-destructive" } as const;

export function Meter({ value, label, tone = "default", className }: { value: number; label: string; tone?: keyof typeof FILL; className?: string }) {
  const used = Math.max(0, Math.min(100, Math.round(value)));
  return (
    <div role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={used} className={cn("h-1.5 w-full overflow-hidden rounded-full bg-raised", className)}>
      <div className={cn("h-full rounded-full", FILL[tone])} style={{ width: `${used}%` }} />
    </div>
  );
}
