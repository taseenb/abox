import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { Wave } from "@/components/look/wave";

/** One number with its label, its icon, a line of context and an optional trend (the brand's `Wave`, drawn as steps,
 * its last point still): a tile of the totals' grid. */
export function StatCard({
  label,
  icon: Icon,
  value,
  hint,
  trend,
  children,
}: {
  label: string;
  icon?: LucideIcon;
  value: ReactNode;
  hint?: ReactNode;
  trend?: { values: number[]; color?: string; label: string };
  children?: ReactNode;
}) {
  return (
    <article className="kit-bordered flex min-w-0 flex-col gap-2 p-4">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-meta text-muted-foreground">{label}</h3>
        {Icon !== undefined ? <Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" /> : null}
      </div>
      <div className="flex items-end justify-between gap-3">
        <p className="text-heading leading-none font-semibold tracking-tight tabular-nums sm:text-page sm:leading-none">{value}</p>
        {trend !== undefined ? <Wave values={trend.values} width={96} height={20} label={trend.label} color={trend.color} className="mb-1 hidden sm:block" /> : null}
      </div>
      {hint !== undefined ? <p className="text-label text-muted-foreground tabular-nums">{hint}</p> : null}
      {children}
    </article>
  );
}
