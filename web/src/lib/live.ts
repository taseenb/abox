import type { RunDetail, TrailRecord } from "@api/types";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";

import { api } from "./api";

/** Every 5 seconds while the tab is visible; a hidden tab does not poll (TanStack's default), a refocused one reads at once. */
export const POLL_MS = 5_000;
export const pollOptions = { refetchInterval: POLL_MS } as const;

/** `after` no trail reaches: the header wants the active run and the data's age, not the records. */
const NO_RECORDS = 2 ** 31;

export function useLive() {
  return useQuery({ queryKey: ["live"], queryFn: () => api.live({ after: NO_RECORDS }), ...pollOptions });
}

/** A run's record, under the key of its page. */
export const runQuery = (id: string) => ({ queryKey: ["run", id], queryFn: () => api.run(id) });
/** The pages of a trail that a figure reads at most, of each kind of line. */
const PAGES = 6;
/** What a figure needs all of: the files that a run's repositories have, the ones it changes, and each time Memory was asked. */
const WHOLE = ["tree", "files", "synthetic"];
const whole = ({ kind, source }: TrailRecord): boolean => WHOLE.includes(kind) && (kind !== "synthetic" || source === "memory");
async function wholeOf(id: string): Promise<TrailRecord[]> {
  const read = async (kind: string): Promise<TrailRecord[]> => {
    const found: TrailRecord[] = [];
    let cursor: string | null = "0";
    for (let n = 0; cursor !== null && n < PAGES; n++) {
      const page = await api.trail(id, { kind, limit: PAGE, cursor });
      found.push(...page.records);
      cursor = page.next;
    }
    return found;
  };
  return (await Promise.all(WHOLE.map(read))).flat().filter(whole);
}
/** What the box sends at once, and how many tool calls are kept: enough for the file that each agent is on. */
const [PAGE, KEPT] = [200, 60];
interface Calls {
  after: number;
  calls: TrailRecord[];
  kept: TrailRecord[];
  /** Both, for the figure. */
  all: TrailRecord[];
}
const NONE: readonly TrailRecord[] = [];

/** The last tool calls of a run in flight and all that a figure needs whole, for its figure: first the end of its trail, then what is new in it. */
export function useCalls(run: string | null): readonly TrailRecord[] {
  const client = useQueryClient();
  const queryKey = ["calls", run];
  const { data } = useQuery({
    queryKey,
    queryFn: async (): Promise<Calls> => {
      const id = run as string;
      const had = client.getQueryData<Calls>(queryKey);
      let after = had?.after ?? Math.max((await client.ensureQueryData(runQuery(id))).trail.records - PAGE, 0);
      let [calls, kept] = [had?.calls ?? [], had?.kept ?? (await wholeOf(id))];
      const seen = kept.reduce((most, { n }) => Math.max(most, n), 0);
      for (let more = true; more; ) {
        const page = await api.live({ run: id, after });
        more = page.records.length === PAGE && page.after > after;
        after = page.after;
        calls = [...calls, ...page.records.filter(({ kind }) => kind === "tool")].slice(-KEPT);
        kept = [...kept, ...page.records.filter((record) => whole(record) && record.n > seen)];
      }
      // the same list as long as nothing is new, so the figure does not work it out again
      return had && had.calls.at(-1) === calls.at(-1) && had.kept.length === kept.length ? { ...had, after } : { after, calls, kept, all: [...kept, ...calls] };
    },
    enabled: run !== null,
    ...pollOptions,
  });
  return run === null ? NONE : (data?.all ?? NONE);
}

/** A long run has some of its calls from each part of its trail: the pages are at even places of it. */
async function callsOf(id: string, records: number): Promise<TrailRecord[]> {
  const pages = Math.min(Math.ceil(records / PAGE), PAGES);
  const [kept, ...read] = await Promise.all([wholeOf(id), ...Array.from({ length: pages }, (_none, n) => api.trail(id, { kind: "tool", limit: PAGE, ...(n > 0 ? { cursor: String(Math.floor((n * records) / pages)) } : {}) }).then((page) => page.records))]);
  return [...new Map([kept, ...read].flat().map((record) => [record.n, record])).values()].sort((a, b) => a.n - b.n);
}
/** The text of a run's change, which its page shows too. */
export const diffQuery = (run: RunDetail["run"]) => ({ queryKey: ["diff", run.run_id], queryFn: () => api.diff(run.run_id), enabled: run.diff !== null });
/** What the box still has of a run that is over (null: the run is not): its tool calls and the text of its change. Undefined while they are read; what cannot be read is not there. */
export function useKept(detail: RunDetail | null): { calls: readonly TrailRecord[] | undefined; diff: string | undefined } {
  const run = detail?.run;
  const [has, changed] = [detail !== null && detail.trail.available && detail.trail.records > 0, detail !== null && detail.run.diff !== null];
  const calls = useQuery({ queryKey: ["replay", run?.run_id], queryFn: () => callsOf(run?.run_id as string, detail?.trail.records ?? 0), enabled: has, staleTime: Infinity });
  const diff = useQuery({ ...diffQuery(run ?? ({ run_id: "", diff: null } as RunDetail["run"])), enabled: changed });
  return { calls: has && calls.isPending ? undefined : (calls.data ?? NONE), diff: changed && diff.isPending ? undefined : (diff.data?.text ?? "") };
}

export function useNow(ms = 1000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), ms);
    return () => window.clearInterval(timer);
  }, [ms]);
  return now;
}
