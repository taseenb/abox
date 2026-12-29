/**
 * A refusal sent to a person not on the people list, and a thread told it has no target: each is said once per thread
 * (per person, for a refusal). Who was told where is the `mentions` state's bounded list (`state-refusals.ts`), never a
 * thread's record: a stranger's command makes no task state. The box keeps each refusal sent for status.json and the
 * web's People page. The caller (`mentions.ts`, the owner of `mentions`) stores the lists these answer and saves.
 */
import { toldIn, withRefusal, withTold, type Refusal, type Told } from "../state-refusals.js";
import { nowIso } from "../util.js";
import type { Deps } from "./deps.js";
import type { Incoming } from "./items.js";
import { threadKey, type ThreadRef } from "./threads.js";

const mark = (at: ThreadRef, person?: string): Told => ({ thread: threadKey(at), ...(person !== undefined ? { person } : {}) });

/** Whether `person` (`source:id`, lower case) was told on this thread that it is not on the people list. */
export function refusedBefore(d: Deps, at: ThreadRef, person: string): boolean {
  return toldIn(d.state.data.mentions.told, mark(at, person));
}

/** The box's refusals with this one first, the newest 20. The kept refusal has the id as the source gave it. */
export function refusalSent(d: Deps, item: Incoming["item"]): Refusal[] {
  const refusal = { at: nowIso(), person: `${item.source}:${item.person.id}`, name: item.person.name, thread: item.thread, ...(item.repo ? { repo: item.repo } : {}) };
  return withRefusal(d.state.data.mentions.refusals, refusal);
}

/** Who was told where, with `person` (`source:id`, lower case; none: that it has no target) told on this thread first. */
export function toldNow(d: Deps, at: ThreadRef, person?: string): Told[] {
  return withTold(d.state.data.mentions.told, mark(at, person));
}

/** Whether the thread was told it is not linked to a repository. */
export function toldUnlinked(d: Deps, at: ThreadRef): boolean {
  return toldIn(d.state.data.mentions.told, mark(at));
}
