/**
 * A comment's footer from the task's record: its changes, and on a run's comment the task's spend so far and the run.
 * The text is `run/footer.ts`'s.
 */
import { changeLabel, renderFooter, type FooterSpec } from "../run/footer.js";
import { changesOf } from "../state-changes.js";
import type { Deps } from "./deps.js";
import { wordsOf } from "./items.js";
import { recordOf, type ThreadRef } from "./threads.js";

/** A run a comment belongs to: its id, and its cost so far (the record holds it once the run ended). */
export interface FooterRun {
  run_id: string;
  cost_usd?: number;
  /** Its own cost, not the task's: a run that is no run of the task (an explorer's answer). */
  own?: boolean;
}

/**
 * The footer line of a comment on `at`: the task's changes (one of the thread's repository as `#102`, another's as
 * `o/b#3`), and with `run` the task's spend so far (`record.cost_usd`, plus the run's while `record.runs` lacks its id),
 * or the run's own (`own`).
 */
export function footerOf(d: Deps, at: ThreadRef & { repo?: string }, spec: FooterSpec, run?: FooterRun): string {
  // (a test's fake may hold no state)
  const record = d.state?.data.threads ? recordOf(d, at) : undefined;
  const repo = record?.repo ?? at.repo;
  const changes = record ? changesOf(record).flatMap((member) => (member.change ? [changeLabel(member.change, repo)] : [])) : [];
  const spent = run === undefined ? undefined : run.own ? (run.cost_usd ?? 0) : (record?.cost_usd ?? 0) + ((record?.runs ?? []).includes(run.run_id) ? 0 : (run.cost_usd ?? 0));
  return renderFooter({
    ...spec,
    ...(changes.length > 0 ? { changes } : {}),
    ...(spent !== undefined ? { costUSD: spent } : {}),
    ...(run !== undefined ? { run: run.run_id } : {}),
    ...(d.health ? { w: wordsOf(d, at.source) } : {}),
  });
}
