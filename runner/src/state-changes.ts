/**
 * A thread's changes, on its record: a project task's one per member repository it changed, a plain thread's one, its
 * repository's. Every record holds them in `changes` only: `repo` names the issue's own repository. A run's own
 * `branch` and `change` read as a list of one.
 */

/** A member's change that ended: merged or closed unmerged, and when. */
export interface ChangeEnd {
  state: "merged" | "closed";
  at: string;
}

/** One member's branch and, once delivered, its change; once that change ended, its end (a thread's record only). */
export interface MemberChange {
  repo: string;
  branch: string;
  change?: string;
  ended?: ChangeEnd;
}

/** What holds changes: a thread's record in `changes`, or a run in its own `branch` and `change`. */
export interface ChangeHolder {
  repo?: string;
  branch?: string;
  change?: string | null;
  changes?: MemberChange[];
}

function isText(value: unknown): value is string {
  return typeof value === "string" && value !== "";
}

/** A well-formed end, else undefined (a malformed one is dropped, not its entry). */
function changeEndOf(value: unknown): ChangeEnd | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return undefined;
  const end = value as Record<string, unknown>;
  if ((end.state !== "merged" && end.state !== "closed") || !isText(end.at)) return undefined;
  return { state: end.state, at: end.at };
}

/** A well-formed entry, its unknown fields left out; null for a malformed one. */
function memberChangeOf(value: unknown): MemberChange | null {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return null;
  const entry = value as Record<string, unknown>;
  if (!isText(entry.repo) || !isText(entry.branch)) return null;
  if (entry.change !== undefined && !isText(entry.change)) return null;
  const ended = entry.change !== undefined ? changeEndOf(entry.ended) : undefined;
  return {
    repo: entry.repo,
    branch: entry.branch,
    ...(entry.change !== undefined ? { change: entry.change } : {}),
    ...(ended !== undefined ? { ended } : {}),
  };
}

/** A stored `changes`: its malformed entries dropped; undefined when it is not a list (the field is dropped). */
export function validChanges(raw: unknown): MemberChange[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  return raw.map(memberChangeOf).filter((entry): entry is MemberChange => entry !== null);
}

/** The holder's changes: `changes` when present, else its own fields as a list of one (none without `repo` and `branch`). */
export function changesOf(holder: ChangeHolder): MemberChange[] {
  if (holder.changes !== undefined) return holder.changes;
  if (!isText(holder.repo) || !isText(holder.branch)) return [];
  return [{ repo: holder.repo, branch: holder.branch, ...(isText(holder.change) ? { change: holder.change } : {}) }];
}

/** A member's branch or change, upserted by repository into the record's changes. */
export function putChange(holder: Pick<ChangeHolder, "changes">, member: MemberChange): void {
  const changes = [...(holder.changes ?? [])];
  const at = changes.findIndex((entry) => entry.repo === member.repo);
  // a member's change stays while its branch does (a branch noted again); a new branch drops it
  const known = at < 0 ? undefined : changes[at];
  const kept = known?.branch === member.branch ? known.change : undefined;
  const change = member.change ?? kept;
  // its end stays while the change does
  const ended = change !== undefined && change === known?.change ? known.ended : undefined;
  const entry: MemberChange = {
    repo: member.repo,
    branch: member.branch,
    ...(change !== undefined ? { change } : {}),
    ...(ended !== undefined ? { ended } : {}),
  };
  if (at < 0) changes.push(entry);
  else changes[at] = entry;
  holder.changes = changes;
}

/**
 * The member change `change` of `repo` ended: its end noted once; false when the holder has no such change or knows its
 * end.
 */
export function endChange(holder: Pick<ChangeHolder, "changes">, repo: string, change: string, ended: ChangeEnd): boolean {
  const changes = holder.changes ?? [];
  const at = changes.findIndex((entry) => entry.repo === repo && entry.change === change);
  if (at < 0 || changes[at]?.ended !== undefined) return false;
  holder.changes = changes.map((entry, index) => (index === at ? { ...entry, ended } : entry));
  return true;
}

/** The holder's member changes that ended: what a drop or a new claim keeps until the task's verdict. */
export function endedChanges(holder: Pick<ChangeHolder, "changes">): MemberChange[] {
  return (holder.changes ?? []).filter((entry) => entry.ended !== undefined);
}
