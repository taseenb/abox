import type { ReactNode } from "react";

export const RANKED_NEUTRAL = "var(--chart-2)";

export interface RankedRow {
  key: string;
  label: ReactNode;
  value: number;
  detail?: ReactNode;
  muted?: boolean;
  color?: string;
}

/** Each bar's title repeats its row (a native tooltip); the numbers are all on the page as text. */
export function Ranked({ rows, format = String, label }: { rows: RankedRow[]; format?: (value: number) => string; label: string }) {
  const max = Math.max(0, ...rows.map((row) => row.value));
  return (
    <ul aria-label={label} className="space-y-3 text-body">
      {rows.map((row) => (
        <li key={row.key} className="space-y-1" data-key={row.key}>
          <div className="flex items-baseline justify-between gap-3">
            <span className="min-w-0 break-words">{row.label}</span>
            <span className="shrink-0 tabular-nums">
              {format(row.value)}
              {row.detail !== undefined ? <span className="ml-2 text-label text-muted-foreground">{row.detail}</span> : null}
            </span>
          </div>
          <div aria-hidden="true" className="h-1 overflow-hidden rounded-full bg-raised" title={`${row.key}: ${format(row.value)}`}>
            <div
              data-bar=""
              className="h-full rounded-full"
              style={{ width: `${max === 0 ? 0 : Math.max(2, (row.value / max) * 100)}%`, backgroundColor: row.muted ? "var(--look-line)" : (row.color ?? RANKED_NEUTRAL) }}
            />
          </div>
        </li>
      ))}
    </ul>
  );
}
