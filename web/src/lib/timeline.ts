import type { RunStage, TrailRecord } from "@api/types";

import { toMs } from "./format";

/** Records keep the server's order (`n`), so loading more never moves a row. A stage goes before the first record
 * later than it, only where the trail is known (not at an edge while more is to load). */

type TimelineItem = { type: "stage"; stage: RunStage } | { type: "record"; record: TrailRecord };

const at = (ts: string): number => toMs(ts) ?? 0;

export function mergeTimeline(stages: readonly RunStage[], records: readonly TrailRecord[], options: { fromStart: boolean; complete: boolean }): TimelineItem[] {
  const times = records.map((record) => at(record.ts));
  const first = records.length === 0 ? Infinity : Math.min(...times);
  const last = records.length === 0 ? -Infinity : Math.max(...times);
  // with no records at all, the ledger stands alone only when nothing is missing at either end
  const wanted = stages
    .map((stage) => ({ stage, time: at(stage.ts) }))
    .filter(({ time }) => (options.fromStart || time >= first) && (options.complete || time <= last))
    .filter(() => records.length > 0 || (options.fromStart && options.complete))
    .sort((a, b) => a.time - b.time); // a stable sort: stages of one instant keep the ledger's order
  const items: TimelineItem[] = [];
  let next = 0;
  records.forEach((record, index) => {
    while (next < wanted.length && (wanted[next] as { time: number }).time <= (times[index] as number)) items.push({ type: "stage", stage: (wanted[next++] as { stage: RunStage }).stage });
    items.push({ type: "record", record });
  });
  for (; next < wanted.length; next += 1) items.push({ type: "stage", stage: (wanted[next] as { stage: RunStage }).stage });
  return items;
}
