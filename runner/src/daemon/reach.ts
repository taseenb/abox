/**
 * No run where the box cannot push. Before a run starts on a repository, agentd reads its access from the repo host
 * (`repo-host@1` `GET /repo/access`: push, and opening changes), kept 10 minutes per repository. A host that lacks
 * `access` (an optional operation of the contract: `lacksOptional`) answers from `repo().can_push`. A read that fails
 * (a rate limit, the host down, any other error) lets the run start: the push has its own check (`run/verify.ts`
 * `pushCredential`).
 */
import type { AccessVerdict, RepoAccess, TaskState } from "../contracts.js";
import { lacksOptional } from "../contracts-http.js";
import { recordRefusal, refusalDue, type RefusalThrottle } from "../route.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import { inlineCode } from "../safetext.js";
import { errorMessage } from "../util.js";
import type { Words } from "../words.js";
import type { Deps } from "./deps.js";
import { wordsOf } from "./items.js";
import type { ThreadRef } from "./threads.js";

/** How long a repository's access verdict is kept. */
const REACH_CACHE_MS = 10 * 60_000;

/**
 * What the box cannot do on a repository, and the host's fix (`fix`: one sentence, "" when the host named none); who the
 * credential acts as, and the credential in the host's words (repo-host@1 revision 2's `credential`).
 */
export interface Unreachable {
  slug: string;
  what: "push" | "change";
  fix: string;
  login?: string;
  credential?: string;
}

type Reach = Pick<Deps, "host" | "reach" | "now" | "log">;

/**
 * The repository's verdict: null when the box can push to it and open changes on it (or the read could not tell),
 * else what it cannot do. `fresh` reads past the cache (a new request on a thread that was refused).
 */
export async function unreachable(d: Reach, slug: string, options: { fresh?: boolean } = {}): Promise<Unreachable | null> {
  const key = slug.toLowerCase();
  const kept = d.reach.get(key);
  if (options.fresh !== true && kept !== undefined && d.now() - kept.at < REACH_CACHE_MS) return kept.verdict;
  let verdict: Unreachable | null;
  try {
    verdict = verdictOf(slug, await d.host.access({ slug, change: "1" }));
  } catch (error) {
    if (!lacksOptional(error, "repo-host@1", "access")) return unknown(d, slug, error);
    try {
      // a host that lacks the optional access: its listing's push permission
      const repo = await d.host.repo({ slug });
      verdict = repo.exists && !repo.can_push ? { slug, what: "push", fix: "" } : null;
    } catch (fallback) {
      return unknown(d, slug, fallback);
    }
  }
  d.reach.set(key, { at: d.now(), verdict });
  return verdict;
}

function verdictOf(slug: string, access: RepoAccess): Unreachable | null {
  // the host's word for its credential (revision 2), when it is one short line; a revision-1 provider has none
  const credential = typeof access.credential === "string" ? access.credential.trim() : "";
  const named = credential !== "" && credential.length <= 64 && !/[\r\n]/.test(credential);
  const who = { ...(access.login ? { login: access.login } : {}), ...(named ? { credential } : {}) };
  const no = (verdict: AccessVerdict | undefined): boolean => verdict !== undefined && verdict.ok === false;
  if (no(access.push)) return { slug, what: "push", fix: access.push.why?.trim() ?? "", ...who };
  if (no(access.change)) return { slug, what: "change", fix: access.change?.why?.trim() ?? "", ...who };
  return null;
}

/** The read failed: not kept, and the run starts. */
function unknown(d: Reach, slug: string, error: unknown): null {
  d.log({ level: "warn", msg: "could not read the box's access to a repository; the run starts", repo: slug, error: errorMessage(error) });
  return null;
}

/** The fix as a clause (no full stop): the host's, else one built from the credential's name, else who it acts as. */
function fixClause(u: Unreachable): string {
  if (u.fix !== "") return u.fix.replace(/[.\s]+$/, "");
  const who = u.credential !== undefined ? u.credential.replace(/^(The|A|An) /, (article) => article.toLowerCase()) : u.login ? u.login : "the box's account";
  return `Give ${who} write access to ${u.slug}`;
}

/** The reply on a thread whose repository the box cannot push to: what it cannot do, then the fix and the way back. */
function unreachableText(u: Unreachable, prefix: string, w: Words): string {
  const what = u.what === "push" ? `The box cannot push to ${u.slug}.` : `The box cannot open ${w.changes} on ${u.slug}.`;
  return `${what} ${fixClause(u)}, then comment ${inlineCode(prefix)} again.`;
}

/**
 * A request for a run on `slug` (a mention's claim, correction, re-triage or retry): `ok` when the box can push there
 * (or the read could not tell); else `refused`, said on the thread once (`say`; `retry` when the reply failed). A
 * thread told before reads past the cache: its new request may follow the fix (an App installed, an access given);
 * `told` says so on an `ok`, for the claim's members (`freshMembers`: the mark is gone by then), and on a `refused`
 * said nothing (the hour's reply stands, no 👀). `mark`: the change to the thread's refusal throttle, which its owner
 * (`mentions.ts`) applies.
 */
export async function tellUnreachable(
  d: Deps,
  slug: string,
  at: ThreadRef,
  throttle: Readonly<RefusalThrottle>,
  say: (body: string) => Promise<boolean>,
): Promise<{ result: "ok" | "refused" | "retry"; told?: true; mark?: (throttle: Readonly<RefusalThrottle>) => RefusalThrottle }> {
  const key = `reach:${at.source}:${at.thread}`;
  const told = !refusalDue(throttle, key, d.now());
  const out = await unreachable(d, slug, { fresh: told });
  if (out === null) {
    return told ? { result: "ok", told, mark: (now) => Object.fromEntries(Object.entries(now).filter(([entry]) => entry !== key)) } : { result: "ok" };
  }
  if (told) return { result: "refused", told };
  if (!(await say(unreachableText(out, d.config.mentions.prefix, wordsOf(d, at.source))))) return { result: "retry" };
  d.log({ level: "info", msg: "refused a run: the box cannot push to the repository", repo: slug, thread: at.thread, what: out.what });
  const when = d.now();
  return { result: "refused", mark: (now) => recordRefusal(now, key, when) };
}

/** The admin's refusal (`abox retry`): what the box cannot do and the fix. */
export function unreachableReason(u: Unreachable, w: Words): string {
  const what = u.what === "push" ? `the box cannot push to ${u.slug}` : `the box cannot open ${w.changes} on ${u.slug}`;
  return `${what}. ${fixClause(u)}.`;
}

/** A project's member the box cannot reach: the task's one line. */
export function memberOutOfReachText(slug: string): string {
  return `The box's access does not reach ${slug}, a repository of this project, so the task cannot start. Run sudo abox doctor to see why.`;
}

/**
 * The first of the members the box cannot reach (the same reads and cache), or null. `fresh` reads past the cache, as
 * the origin's read does on a thread told before: a run's start after a block (an `/abox` retry, the admin's) may
 * follow the fix.
 */
async function memberOutOfReach(d: Reach, members: readonly string[], options: { fresh?: boolean } = {}): Promise<string | null> {
  for (const slug of members) {
    if ((await unreachable(d, slug, options)) !== null) return slug;
  }
  return null;
}

/**
 * A run's start reads its members past the cache: the thread was blocked before, or refused before for its own
 * repository's access (the fix may have reached its members too), or the admin retries it.
 */
function freshMembers(state: TaskState | undefined, trigger: RunTrigger | undefined): boolean {
  return state === "blocked" || trigger?.kind === "admin" || trigger?.refused_before === true;
}

/**
 * A nested run's members, before anything is prepared (a build's claim, a correction's start): the first one the box
 * cannot reach, or null (a flat run has none to read).
 */
export async function runOutOfReach(d: Reach, active: Pick<ActiveRun, "members" | "trigger">, state: TaskState | undefined): Promise<string | null> {
  const members = (active.members ?? []).map((member) => member.repo);
  return await memberOutOfReach(d, members, { fresh: freshMembers(state, active.trigger) });
}
