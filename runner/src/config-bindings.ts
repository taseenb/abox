/**
 * `bindings`: a source's channel linked to a target, a repository or a project, for the signals that name no target of
 * their own (a chat's). A channel is bound once per source. The target need not be on the box: a signal for one it does
 * not have is refused as an unconfigured repository's. The rules are box.Validate's (`configbindings.go`).
 */
import { isProjectName } from "./workspace-proto.js";

export type Binding = { source: string; channel: string } & ({ repo: string; project?: never } | { project: string; repo?: never });

/** A source's id as a person id names it: a-z, 0-9 and -, from a letter or digit. */
const SOURCE = /^[a-z0-9][a-z0-9-]*$/;
/** Go's unicode.IsPrint: letters, marks, numbers, punctuation, symbols and the ASCII space. */
const PRINTABLE = /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]+$/u;

/** The list, `[]` when absent; `isRepoSlug` is the config's slug rule. */
export function bindingsFrom(raw: unknown, isRepoSlug: (slug: string) => boolean): Binding[] {
  if (raw === undefined) return [];
  if (!Array.isArray(raw)) throw new Error("bindings must be a list");
  const seen = new Map<string, string>();
  return raw.map((entry, index) => bindingFrom(entry, `bindings[${index}]`, seen, isRepoSlug));
}

function bindingFrom(raw: unknown, at: string, seen: Map<string, string>, isRepoSlug: (slug: string) => boolean): Binding {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new Error(`${at} must be an object`);
  const entry = raw as Record<string, unknown>;
  const { source, channel } = entry;
  if (typeof source !== "string" || !SOURCE.test(source)) throw new Error(`${at}.source must be a source's id (a-z, 0-9 and -)`);
  if (typeof channel !== "string" || [...channel].length > 200 || !PRINTABLE.test(channel)) {
    throw new Error(`${at}.channel must be 1 to 200 printable characters`);
  }
  const key = `${source}\n${channel}`;
  const first = seen.get(key);
  if (first !== undefined) throw new Error(`${at}.channel repeats ${first}`);
  seen.set(key, `${at}.channel`);
  if ((entry.repo !== undefined) === (entry.project !== undefined)) throw new Error(`${at} must name a repo or a project (one of them)`);
  if (entry.repo !== undefined) {
    if (typeof entry.repo !== "string" || !isRepoSlug(entry.repo)) throw new Error(`${at}.repo must be a repository (owner/repo)`);
    return { source, channel, repo: entry.repo };
  }
  if (!isProjectName(entry.project)) throw new Error(`${at}.project must be 2 to 32 of a-z, 0-9 and -, starting with a letter`);
  return { source, channel, project: entry.project };
}
