/** A cancelled task's words: its stop reply's, and a retry's first prompt's; a paused task's (no imports: no cycle). */
import type { ThreadRecord } from "../state.js";
import type { KeptWork, PausedBy } from "../state-threads.js";

/** A retry continues this kept work (a claim forgets it: its prepare resets the branch). */
export function keptOf(record: Pick<ThreadRecord, "kept"> | undefined): KeptWork[] {
  return record?.kept ?? [];
}

/** Whether a reply mentions `by`, the person who acted: never an admin (the CLI, the web). */
export const mentioned = (by: string | undefined): by is string => by !== undefined && by !== "" && by !== "admin";

/** Who acted, in a reply's line: nothing for a person (the reply's mention names them), else " by an admin". */
const byWords = (by: string | undefined): string => (mentioned(by) ? "" : " by an admin");

export function cancelledStatus(record: ThreadRecord | undefined): string {
  return `Stopped${byWords(record?.stopped_by)}.${keptOf(record).length > 0 ? " The work is kept for a retry." : ""}`;
}

/** The first prompt's words for a retry that continues kept work: the retry's message is the direction. */
export const RESUMED_NOTE =
  "This run continues a stopped run's work. Its branch holds what that run did, as one commit " +
  '("abox: work kept when the run was stopped"). Read that work first and continue from it. ' +
  "The retry's message, if there is one, gives the direction.";

/** A paused task's words: who paused it and why. */
export function pausedStatus(paused: PausedBy | undefined, prefix: string, max: number): string {
  if (paused?.reason === "limit") return `This task used its ${max} sessions. Reply \`${prefix} resume\` to continue with ${max} more.`;
  return `Paused${byWords(paused?.by)}. The work and the handoff are kept.`;
}
