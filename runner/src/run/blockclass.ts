/**
 * The reasons a run is blocked for that the core words itself, each block's class (`classifyBlock`), who acts on it
 * (`actorOf`: the blocked comment's last words, `comments.ts`) and its steps (`recoveryOf`: the ledger's `blocked` event,
 * which `abox history RUN` and the web's run page show).
 */
import { isBudgetReason, isPlanBudgetReason, isRunBudgetReason } from "../budgets.js";
import { DEFAULT_PREFIX } from "../config.js";
import { HELD_GONE } from "./held.js";
import { quotedBlock } from "../safetext.js";
import { NEUTRAL_WORDS, type Words } from "../words.js";

export const STOPPED_BY_USER = "stopped by user";

export const STOPPED_BY_ADMIN = "stopped by the admin on the box";

export const NO_CHANGES_REASON = "no changes in the working tree";

/** A planning run that exported nothing: its reason starts with these words (`daemon/plan-deliver.ts`). */
export const PLAN_NOT_WRITTEN = "The plan was not written.";

export function noChangesReason(leadText: string, otherRepos: readonly string[] = []): string {
  const block = quotedBlock(leadText, otherRepos, { lines: 12, chars: 800 });
  return block === null ? NO_CHANGES_REASON : [NO_CHANGES_REASON, "", "What the agent said:", block].join("\n");
}

export type BlockClass =
  | "stopped"
  | "budget-run"
  | "budget-day"
  | "provider-auth"
  | "provider-quota"
  | "provider-rate-limit"
  | "provider-unavailable"
  | "timeout"
  | "permission"
  | "no-changes"
  | "secret"
  | "push"
  | "tests"
  | "setup"
  | "review-limit"
  | "stalled"
  | "workspace"
  | "questions"
  | "other";

// Provider failures arrive as `session failed: <type> (HTTP <status>): <message>`. Match the status only as `HTTP nnn`
// (a bare number is too common), the wording only inside a failed session, quota before rate limit (a 429 may mean
// quota).
const PROVIDER_AUTH =
  /\bHTTP 401\b|\bunauthori[sz]ed\b|authentication fail|invalid[ _-]?(?:x-)?api[ _-]?key|incorrect api key|provider\.auth/i;
const PROVIDER_QUOTA =
  /\bHTTP 402\b|insufficient[ _-]?(?:balance|funds|quota|credits?)|(?:credit|account) balance (?:is )?too low|exceeded your current quota|quota (?:exceeded|exhausted|reached)|out of (?:credits?|balance)|no resource package|free[ _-]?usage[ _-]?limit|provider\.free-limit/i;
const PROVIDER_RATE_LIMIT = /\bHTTP 429\b|rate[ _-]?limit|too many requests/i;
const PROVIDER_UNAVAILABLE = /\bHTTP (?:500|502|503|504|529)\b|overloaded|(?:service|temporarily) unavailable/i;

/** Review limit and failing checks: not delivered (with passing checks a draft is delivered with a caveat). */
export const REVIEW_LIMIT_REASON = "review limit reached";

/** A turn with no agent activity for `limits.stall_min` (`daemon/stall.ts`): the block's reason starts with it. */
export const STALLED_REASON = "the run stalled";

export function reviewLimitReason(rounds: number, checks: string): string {
  const count = `${rounds} review round${rounds === 1 ? "" : "s"}`;
  return `${REVIEW_LIMIT_REASON} after ${count} (the last still asked for changes) and the repository's checks fail: ${checks}`;
}

/** Triage that still asks after `limits.max_question_rounds` rounds: its reason starts with these words. */
export const QUESTIONS_REASON = "triage still had questions after";

/** The heading of the open questions' list in that reason (`daemon/triage.ts`): `- ` lines follow it. */
export const QUESTIONS_HEADING = "**Questions**";

/** The open questions in a triage block's reason, each without its `- `; none when there is no list. */
export function questionsOf(reason: string): string[] {
  const at = reason.indexOf(`\n\n${QUESTIONS_HEADING}\n`);
  if (at < 0) return [];
  const out: string[] = [];
  for (const line of reason.slice(at + QUESTIONS_HEADING.length + 3).split(/\r\n|\r|\n/u)) {
    if (!line.startsWith("- ")) break;
    out.push(line.slice(2));
  }
  return out;
}

/** A project's block before its first push starts with this paragraph (`run/verify-unit.ts`, `nothing`). */
const NOTHING_PUSHED = "Nothing was pushed.";

// a project member's name before its own reason (`run/verify-unit.ts`, `said`): `owner/name: `
const MEMBER_PREFIX = /^[\w.-]+(?:\/[\w.-]+)+: /u;

/**
 * A block's head. `text` is the reason without a project's leading `Nothing was pushed.` paragraph: its
 * first line is what the thread shows, the member's name kept. `own` is that text without the member's name: the
 * member's own reason, which the class and the steps read. A one-repository reason is both.
 */
export function blockHead(reason: string): { text: string; own: string } {
  const text = reason.startsWith(`${NOTHING_PUSHED}\n\n`) ? reason.slice(NOTHING_PUSHED.length + 2) : reason;
  return { text, own: text.replace(MEMBER_PREFIX, "") };
}

/** A block's class, read from its head's own reason (`blockHead`): a project's is its member's. */
export function classifyBlock(reason: string): BlockClass {
  return classifyOwn(blockHead(reason).own);
}

function classifyOwn(reason: string): BlockClass {
  if (reason === STOPPED_BY_USER || reason === STOPPED_BY_ADMIN) return "stopped";
  if (reason.startsWith(REVIEW_LIMIT_REASON)) return "review-limit";
  if (isBudgetReason(reason)) return isRunBudgetReason(reason) ? "budget-run" : "budget-day";
  if (reason.startsWith("session failed")) {
    if (PROVIDER_AUTH.test(reason)) return "provider-auth";
    if (PROVIDER_QUOTA.test(reason)) return "provider-quota";
    if (PROVIDER_RATE_LIMIT.test(reason)) return "provider-rate-limit";
    if (PROVIDER_UNAVAILABLE.test(reason)) return "provider-unavailable";
    return "other";
  }
  if (reason.startsWith("tests failed:") || reason === "tests timed out") return "tests";
  if (reason.startsWith("setup failed:") || reason === "setup timed out") return "setup";
  if (reason.startsWith(STALLED_REASON)) return "stalled";
  if (reason.startsWith("timed out")) return "timeout";
  if (reason.startsWith("permission request rejected")) return "permission";
  if (reason.startsWith(NO_CHANGES_REASON) || reason.startsWith(PLAN_NOT_WRITTEN)) return "no-changes";
  if (reason.startsWith("the diff or summary contains a credential-looking value")) return "secret";
  if (/^(?:push failed|commit failed|delivery failed|correction delivery failed|the branch was pushed but)/.test(reason)) {
    return "push";
  }
  if (reason.includes("could not start triage") || reason.includes(HELD_GONE)) return "workspace";
  if (reason.startsWith(QUESTIONS_REASON)) return "questions";
  return "other";
}

/** Who acts on a block: a person on the thread, an admin on the box, or nobody (it may pass). */
export type BlockActor = "person" | "admin" | "retry";

const ACTORS: Record<BlockClass, BlockActor> = {
  tests: "person",
  "no-changes": "person",
  "review-limit": "person",
  permission: "person",
  secret: "person",
  stopped: "person",
  questions: "person",
  "provider-auth": "admin",
  "provider-quota": "admin",
  push: "admin",
  setup: "admin",
  "budget-run": "admin",
  "budget-day": "admin",
  other: "admin",
  "provider-rate-limit": "retry",
  "provider-unavailable": "retry",
  timeout: "retry",
  stalled: "retry",
  workspace: "retry",
};

export function actorOf(cls: BlockClass): BlockActor {
  return ACTORS[cls];
}

/** A failed draft's reason carries the host's hint (its HostError's) after this, on a paragraph of its own. */
export const HOST_HINT = "The host says: ";

/** The host's hint at the end of a reason, raw (a comment masks it); null when there is none. */
function hostHintOf(reason: string): string | null {
  const at = reason.lastIndexOf(`\n\n${HOST_HINT}`);
  return at < 0 ? null : reason.slice(at + 2 + HOST_HINT.length);
}

/** What the steps name: the prefix, the source's words, the repo host's provider (its `auth test`). */
interface RecoveryContext {
  prefix?: string;
  words?: Words;
  host?: string;
}

/**
 * A block's steps, as plain lines ("What this means: …", "Recover: …"): agentd writes them once, on the
 * ledger's `blocked` event (`recover`, joined by a newline); `abox history RUN` and the web's run page show them.
 */
export function recoveryOf(whole: string, ctx: RecoveryContext = {}): string[] {
  // a project's steps read its member's own reason, as its class does
  const reason = blockHead(whole).own;
  const prefix = ctx.prefix ?? DEFAULT_PREFIX;
  const w = ctx.words ?? NEUTRAL_WORDS;
  // A reply retries a blocked task, as the block's words say
  const again = "reply to try again";
  const sync = "abox config validate && sudo abox config sync";
  switch (classifyOwn(reason)) {
    case "stopped":
      return ["What this means: a person asked abox to stop. Nothing further was pushed.", `Recover: comment ${prefix} on the ${w.thread} to run it again.`];
    case "budget-run":
    case "budget-day":
      return [
        "What this means: the run reached a spending limit, so it was stopped and nothing further was pushed. What it spent is counted in today's total.",
        isPlanBudgetReason(reason)
          ? `Recover: ${again}. abox then says which ${prefix} resume budget=+N continues it.`
          : isRunBudgetReason(reason)
          ? `Recover: if the task needs more than the per-run limit, raise limits.max_cost_per_run_usd in ~/.abox/config.json (0 removes the cap), run ${sync}, then ${again}.`
          : `Recover: the daily budget resets at 00:00 UTC, so ${again} after that; or raise limits.max_cost_per_day_usd in ~/.abox/config.json (0 removes the cap) and apply it with ${sync}.`,
      ];
    case "provider-auth":
      return [
        "What this means: the model provider rejected the API key, so no model work could run. Nothing was pushed.",
        `Recover: replace the key with sudo abox provider login <provider> (a replacement is checked before it is used; abox provider list names the providers), then ${again}.`,
      ];
    case "provider-quota":
      return [
        "What this means: the model provider says the account is out of balance or quota, so it refused the request. This is the provider's limit, not abox's budget (an abox limit says run budget reached or daily budget reached).",
        `Recover: add credit or raise the plan limit with the provider, then ${again}. Nothing in abox needs to change.`,
      ];
    case "provider-rate-limit":
      return [
        "What this means: the model provider is limiting how fast it answers this key, so the run could not finish.",
        `Recover: wait a few minutes and ${again}. If it keeps happening, check the rate limits on the provider's dashboard.`,
      ];
    case "provider-unavailable":
      return [
        "What this means: the model provider was unavailable or overloaded, so the run could not finish.",
        `Recover: ${again} in a few minutes. If it repeats, check the provider's status page.`,
      ];
    case "timeout":
      return [
        "What this means: the run took longer than its time limit, so it was stopped and nothing further was pushed.",
        reason.includes("unreachable")
          ? `Recover: abox could not reach the model server. Run sudo abox doctor, then ${again}.`
          : reason.includes("limits.max_run_min")
            ? `Recover: split a large task into smaller requests, or raise limits.max_run_min in ~/.abox/config.json (0 turns it off), run ${sync}, then ${again}.`
            : `Recover: split a large task into smaller requests, or raise timeout_min for this repository (repos[].timeout_min in ~/.abox/config.json), run ${sync}, then ${again}.`,
      ];
    case "stalled":
      return [
        "What this means: the agents did nothing (no message, tool call or tool result) for the box's stalled-run window, so the run was stopped and nothing further was pushed.",
        `Recover: if the work has long silent steps (a long build or test run), raise limits.stall_min in ~/.abox/config.json (0 turns the check off) and run ${sync}; then ${again}.`,
      ];
    case "permission":
      return [
        "What this means: the agent asked for a permission that abox does not grant. abox runs headless, so nothing can approve it, and the run was stopped.",
        `Recover: reply asking for a change that stays inside the repository's files, or make that change yourself and ${again}.`,
      ];
    case "no-changes":
      // A plan not written: its reason says how to plan again
      if (reason.startsWith(PLAN_NOT_WRITTEN)) return ["What this means: abox pushes the plan's folder alone. The planner wrote no file there, or wrote the plan under another name."];
      return [
        "What this means: the agent finished without changing any file. Either nothing needed to change, or the request was not specific enough to act on. What it said is in the reason, when it said anything.",
        "Recover: if a change is wanted, reply with more specific instructions: what to change, and where.",
      ];
    case "secret":
      return [
        "What this means: the change, or the summary of it, contains something that looks like a credential, so nothing was pushed.",
        `Recover: do not ask abox to write a secret into the repository; use a placeholder or a secret store. If a real value was already committed somewhere, rotate it. Then ${again}.`,
      ];
    case "push": {
      const hint = hostHintOf(reason);
      return [
        `What this means: the change passed its checks, but it could not be committed or pushed, or the ${w.change} could not be opened.`,
        hint !== null
          ? `Recover: ${hint.replace(/\s+/gu, " ").trim().slice(0, 300)} Then ${again}.`
          : `Recover: check that the token can push to this repository (sudo abox auth test${ctx.host ? ` ${ctx.host}` : ""}) and that the repository allows pushes to agent/ branches, then ${again}.`,
      ];
    }
    case "tests":
      return [
        "What this means: abox ran the repository's configured test command and it failed, so the change was not delivered. Tests are the gate, not a formality.",
        "Recover:",
        "1. Reproduce the command in the reason in the workspace (abox journal has the run).",
        "2. If the command itself is wrong (a fragment like test instead of test -d .git), edit repos[].test in ~/.abox/config.json. Each entry is one complete shell command.",
        `3. Validate and deploy: ${sync}, then ${again}.`,
      ];
    case "review-limit":
      return [
        `What this means: the reviewer still asked for changes after the review rounds that limits.max_fix_loops allows, so abox stopped the review loop; the repository's checks fail too, so no ${w.change} was opened. Nothing was pushed.`,
        `Recover: read the failing output in the reason, then reply with what to do differently (a smaller request usually helps). To allow more review rounds, raise limits.max_fix_loops in ~/.abox/config.json (0 turns the review limit off), run ${sync}, and ${again}.`,
      ];
    case "setup":
      return [
        "What this means: the repository's setup command failed before the tests ran, so the change was not delivered.",
        `Recover: reproduce the command in the reason, then fix repos[].setup in ~/.abox/config.json (one complete shell command per entry), run ${sync}, and ${again}.`,
      ];
    case "workspace":
      return [
        `What this means: the workspace could not be prepared, so no model work was attempted. This is usually leftover state from an earlier run, not a problem with the ${w.thread}.`,
        `Recover: ${again}; the next run resets the workspace before switching branches. If it repeats, run sudo abox doctor and read abox journal.`,
      ];
    case "questions":
      return [
        `What this means: triage still had questions after the rounds that limits.max_question_rounds allows, so no further automatic triage runs. The open questions are on the ${w.thread}.`,
        `Recover: a person replies with the answers, which triages again. To allow more rounds, raise limits.max_question_rounds in ~/.abox/config.json and run ${sync}.`,
      ];
    case "other":
      return [`Recover: run sudo abox doctor, read abox journal for the failing step, fix it, then ${again}.`];
  }
}
