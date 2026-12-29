/**
 * The words of a change that waits for a person's approval before its push (`daemon/pushwait.ts`): the
 * question, its approval, a push that failed after it. The files' diff is the agents' text on a public thread: left out
 * when it holds what a thread must not show, and its fence cannot be closed from inside.
 */
import { hasSecret, tidySummary, truncate } from "../util.js";
import { fenceFor, inlineCode, namesRepository, RUN_ID, stripUnsafeChars } from "../safetext.js";
import { HIGH_RISK_MAX } from "../budgets.js";
import { postable, type RenderContext } from "./comments.js";
import { HELD_GONE, type HeldMember } from "./held.js";

const LINE_ENDS = /\r\n|\r|\u2028|\u2029/gu;

export interface HeldQuestion {
  /** The thread's repository: a file in another one names it. */
  repo: string;
  members: ReadonlyArray<Pick<HeldMember, "repo" | "guarded">>;
  /** The files' diff in the task's own repository, masked and cut. */
  shown: string;
  summary: string;
  tested: boolean;
  /** A project's repositories whose part an earlier pass pushed. */
  pushed?: readonly string[];
  note?: string;
  /** The change the push goes to; none: the push opens a draft. */
  existing: boolean;
  prefix: string;
}

function fileLines({ members, repo }: HeldQuestion): string[] {
  const named = members.some((member) => member.repo !== repo);
  const files = members.flatMap((member) => member.guarded.map((path) => `- ${inlineCode(path)}${named ? ` in ${member.repo}` : ""}`));
  return files.length > HIGH_RISK_MAX ? [...files.slice(0, HIGH_RISK_MAX), `- … and ${files.length - HIGH_RISK_MAX} more`] : files;
}

/** The files' diff as a fold; none when a thread must not show it. */
function diffFold(shown: string, otherRepos: readonly string[]): string[] {
  const text = stripUnsafeChars(shown).trimEnd();
  const hidden = text !== shown.replace(LINE_ENDS, "\n").trimEnd();
  if (text === "" || hasSecret(text) || RUN_ID.test(text) || namesRepository(text, otherRepos)) return [];
  const fence = fenceFor(text, 3);
  return ["", "<details><summary>What changes in these files</summary>", "", `${fence}diff`, text, fence, "", "</details>", ...(hidden ? ["", "**These files hold hidden characters**, which are left out here."] : [])];
}

/** What the thread does not show of the files, and where a person reads it. */
function notShown({ members, repo }: HeldQuestion, fold: readonly string[]): string[] {
  const repos = members.filter((member) => member.repo !== repo || fold.length === 0).map((member) => member.repo);
  if (repos.length === 0) return [];
  const where = members.some((member) => member.repo !== repo) ? ` in ${repos.join(", ")}` : "";
  return ["", `**The change to the files${where} is not shown here.** Read it on the run's page in the web UI before you approve it.`];
}

/** The question on the thread: the files, what was checked, what a push can do, and how to answer. */
export function renderHeld(question: HeldQuestion, ctx: RenderContext): string {
  const change = ctx.words?.change ?? "change";
  const p = question.prefix;
  const runs = question.members.some((member) => member.guarded.some((path) => !/(^|\/)CODEOWNERS$/.test(path)));
  const fold = diffFold(question.shown, ctx.scope?.otherRepos ?? []);
  const state = question.pushed?.length ? `abox already pushed its part in ${question.pushed.join(", ")}, and pushes nothing more yet.` : "Nothing is pushed yet.";
  const count = question.members.reduce((sum, member) => sum + member.guarded.length, 0);
  return [
    `**This work needs your approval before abox pushes it.** It changes ${count === 1 ? "a security-sensitive file" : "security-sensitive files"}:`,
    "",
    ...fileLines(question),
    "",
    `${question.tested ? "The tests passed. " : "No tests are configured. "}abox found no secret in the change. ${state}${runs ? " A changed CI file can run as soon as abox pushes it, with the repository's secrets." : ""}`,
    ...(question.note !== undefined ? ["", `**This push will fail:** ${question.note}`] : []),
    "",
    postable(question.summary, ctx, "", { prepare: (clean) => truncate(tidySummary(clean, 5), 1_000) }),
    ...fold,
    ...notShown(question, fold),
    "",
    `\`${p} go\` approves it: abox pushes this change${question.existing ? "" : ` and opens a draft ${change}`}. Reply to ask for something else, or \`${p} stop\` to end the task.`,
  ].join("\n").replace(/\n{3,}/g, "\n\n");
}

/** Its approval, in one line; a person mentioned by the reply is not named again. */
export function approvedPushText(name: string | undefined): string {
  return `Approved${name !== undefined ? ` by ${name}` : ""}. abox pushes the change now.`;
}

/** Whether the same change can be pushed once a person fixed the cause: not one gone, with a secret, or on a branch that moved. */
export function canPushAgain(reason: string): boolean {
  return !reason.includes(HELD_GONE) && !/credential-looking value/.test(reason) && !/non-fast-forward|\(fetch first\)|Open a new issue for this work/.test(reason);
}

/** A refused push's cause out of git's words: the host's own message, else the ref's; else the first line. */
export function pushCause(reason: string): string {
  const member = /^([\w.-]+\/[\w.-]+): push failed: /u.exec(reason)?.[1];
  const ref = /! \[(?:remote )?rejected\][^\n]*\(([^\n]*)\)/u.exec(reason)?.[1];
  const remote = /\bremote: (?:error: )?([^\n]+)/u.exec(reason)?.[1];
  const cause = ref === undefined || (/hook declined/.test(ref) && remote !== undefined) ? remote : ref;
  if (cause === undefined) return reason.split(/\r\n|\r|\n/u)[0] ?? "";
  return `${member !== undefined ? `${member}: ` : ""}${cause.trim()}`;
}

/** An approved push that failed: why (one masked line), and what a person can do. */
export function pushFailedText(reason: string, p: string, again = true): string {
  const why = reason.replace(/^push failed: /, "");
  return `abox could not push the approved change: ${why}${/[.!?]$/u.test(why) ? "" : "."} ${again ? `Fix the cause, then \`${p} go\` tries again. ` : "The same change cannot be pushed again. "}Reply to ask for something else, or \`${p} stop\` to end the task.`;
}

/** What a task that waits for its push takes, for a verb it does not. */
export function pushWaitRefusal(p: string): string {
  return `Its change waits for your approval. \`${p} go\` pushes it, a reply asks for something else, and \`${p} stop\` ends the task.`;
}

/** Words that only agree with the change: how to approve it. */
export function agreedText(p: string): string {
  return `To approve this change, comment \`${p} go\`. abox pushes it only then.`;
}

/** An approval written before the change it would push. */
export function olderText(p: string): string {
  return `The change is newer than this comment. Read the files it names, then comment \`${p} go\` to approve it.`;
}

/** The box's approval names the change its person read: without its id, or with another change's. */
export function whichChange(key: string, id: string, named: boolean): string {
  return named
    ? "The change is not the one you read: another one waits now. Read it, then approve it."
    : `Name the change that you approve: \`sudo abox tasks go ${key} --change ${id}\`. \`abox tasks ${key}\` shows its files.`;
}
