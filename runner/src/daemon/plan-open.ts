/**
 * A plan never starts over an open change of an earlier task: its delivery would take that change for the plan's draft,
 * and find no plan in it. `plan` is refused before any run, with the change named and the ways on. A plain start with
 * `plan_first` corrects that change, as without `plan_first`. A stopped task's own plan, its draft still open, goes on
 * with a retry. Asked again at a queued plan's turn, where a change opened meanwhile refuses it.
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import type { TaskState } from "../task.js";
import type { ControlVerb } from "./control.js";
import { findAgentPull, type AgentChange } from "./correction.js";
import type { Deps } from "./deps.js";
import { type Incoming, wordsOf } from "./items.js";
import { notePlanMode } from "./plan.js";
import { retriedChange, retriedStage } from "./plan-retry.js";
import { unreachable } from "./reach.js";

/** `corrects`: the command corrects the open change. `again`: the repo host waits. Null: nothing is open, it plans. */
type OverOpen = { refused: string } | "corrects" | "again" | null;

/** The open change a new plan (`startsPlan`) would run into, and what the command does then. */
export async function planOverOpen(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, verb: ControlVerb | "help", state: TaskState): Promise<OverOpen> {
  // a repository out of reach is refused at the start, with its own words
  if ((await unreachable(d, repo.slug)) !== null) return null;
  let pull: AgentChange | null;
  try {
    pull = await findAgentPull(d, repo, thread);
  } catch (error) {
    if (d.backoff.noteHostFailure("change lookup", error)) return "again";
    throw error;
  }
  if (pull === null) return null;
  const { change } = wordsOf(d, thread.source);
  const p = d.config.mentions.prefix;
  const named = pull.repo !== undefined ? pull.url || pull.id : pull.number !== undefined ? `#${pull.number}` : pull.id;
  if (state === "cancelled" && retriedStage(d, thread) !== null && retriedChange(d, thread, pull) !== null) {
    return { refused: `The stopped task's plan is still open in the ${change} ${named}. \`${p} retry\` goes on with it. To plan again, close the ${change}, then comment \`${p} plan\`.` };
  }
  if (verb !== "plan" && incoming.fromQueue !== true) return "corrects";
  // a queued plan's mark goes with it
  if (incoming.fromQueue === true) notePlanMode(d, thread, repo, false);
  return { refused: `The ${change} ${named} of an earlier task is still open here, so abox cannot plan a new one. Close it, then comment \`${p} plan\` again, or comment \`${p}\` with a request to correct it.` };
}
