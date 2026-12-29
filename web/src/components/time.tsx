import { createContext, useContext, useState, type ReactNode } from "react";

import { absoluteTime, relativeTime } from "@/lib/format";
import { useNow } from "@/lib/live";

/** One clock for every relative time on a page (a table of 200 rows must not own 200 timers). */
const NowContext = createContext<number | null>(null);

export function NowProvider({ ms = 5000, children }: { ms?: number; children: ReactNode }) {
  const now = useNow(ms);
  return <NowContext.Provider value={now}>{children}</NowContext.Provider>;
}

export function Time({ value, className }: { value: string | null | undefined; className?: string }) {
  const shared = useContext(NowContext);
  const [mounted] = useState(() => Date.now()); // outside a NowProvider a time is as old as the page showed it
  const now = shared ?? mounted;
  if (value === null || value === undefined) return <span className={className}>—</span>;
  return (
    <time dateTime={value} title={absoluteTime(value)} className={className}>
      {relativeTime(value, now)}
    </time>
  );
}
