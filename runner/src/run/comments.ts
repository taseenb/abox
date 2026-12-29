import { costExtras, formatUSD } from "../budgets.js";
import type { ThreadMarks } from "../contracts.js";
import { DEFAULT_PREFIX } from "../config.js";
// the neutraliser of a model's words in the bodies (the source's: a reply is one text, with no parts of its own)
import { publicText } from "../publictext.js";
import { codeSpan, NO_SCOPE, type PublicTextOptions, type PublicTextScope } from "../safetext.js";
import type { RunPhase, RunTrigger } from "../state.js";
import { tidySummary, truncate } from "../util.js";
import { capital, NEUTRAL_WORDS, type Words } from "../words.js";
import { actorOf, blockHead, classifyBlock, questionsOf, type BlockActor } from "./blockclass.js";
import { shortRun } from "./footer.js";
import { VERB_LINES, VERBS } from "../grammar.js";

/** The mention prefix for hints, and the mention that started the run (quoted). */
export interface RenderContext {
  prefix?: string;
  trigger?: RunTrigger;
  cost?: { runUSD: number; unpriced: boolean; limitUSD?: number; unpricedModels?: readonly string[]; override?: string };
  stage?: string;
  models?: { label: string; value: string };
  /** Without it every link in model text shows as text. */
  scope?: PublicTextScope;
  reviewLimit?: { rounds: number };
  marks?: ThreadMarks;
  /** The thread's source is not the repo host's provider: a reply on it points at the change alone. */
  otherSource?: boolean;
  words?: Words;
  /** The repo host's provider (its `auth test` a failed push's recover names). */
  host?: string;
}

export const WITHHELD =
  "_The agent's text was not posted because it contained something that must not appear on a public thread (a credential-looking value, a run id, or the name of another repository)._";

/** `fallback` when there is nothing to say, `WITHHELD` when refused. */
export function postable(
  text: string,
  ctx: RenderContext | undefined,
  fallback = "",
  options: PublicTextOptions = {},
): string {
  const out = publicText(text, ctx?.scope ?? NO_SCOPE, options);
  return out === null ? WITHHELD : out === "" ? fallback : out;
}

export function stageName(phase: RunPhase): string {
  switch (phase) {
    case "triaging":
      return "triage";
    case "planning":
      return "plan";
    case "building":
      return "build";
    case "correcting":
      return "correction";
    case "delivering":
      return "delivery";
    case "waiting":
      return "wait";
  }
}

function prefixOf(ctx: RenderContext | undefined): string {
  return ctx?.prefix ?? DEFAULT_PREFIX;
}

function wordsIn(ctx: RenderContext | undefined): Words {
  return ctx?.words ?? NEUTRAL_WORDS;
}

/** Quoted lines never parse as a mention; the bot's own text must never start a line with the prefix. */
export function quoteTrigger(trigger: RunTrigger | undefined): string[] {
  const first = (trigger?.message ?? "")
    .split(/\r\n|\r|\n/)
    .map((line) => line.trim())
    .find((line) => line !== "");
  // an admin's retry from the box is not quoted on the thread: no author, and its words are the box's
  if (!trigger || !first || trigger.kind === "admin") return [];
  const clean = first.replace(/[\u0000-\u001f\u007f]/g, " ");
  const on = trigger.via_change ? ` on ${trigger.via_change.replace(/[\u0000-\u001f\u007f]/g, " ")}` : "";
  return [`> @${trigger.author}${on}: ${clean.length > 160 ? `${clean.slice(0, 157)}...` : clean}`, ""];
}

/** An answer: the quoted question and the answer (masked, cut). The poster adds the footer. */
export function renderAnswer(answer: string, ctx?: RenderContext): string {
  return [...quoteTrigger(ctx?.trigger), postable(answer, ctx, "(no answer)", { prepare: (clean) => truncate(clean, 6000) })].join("\n");
}

/** Who acts, in the block's last words: a reply retries; an admin's names the run. */
function actorWords(actor: BlockActor, runID: string): string {
  switch (actor) {
    case "person":
      return "Reply with the fix or a decision, and abox tries again.";
    case "admin":
      return `An admin can see the steps: \`abox history ${shortRun(runID)}\`. Reply once it is fixed.`;
    case "retry":
      return "Reply to try again.";
  }
}

/**
 * At most 200 characters of one line, cut with `...`. The cut falls at the last whitespace at or before
 * 197 when that keeps 120 characters or more (a word or a link whole), else at 197; a code span the cut leaves open
 * (an odd count of backticks) is dropped from its backtick.
 */
function line200(clean: string): string {
  if (clean.length <= 200) return clean;
  const space = clean.slice(0, 198).search(/\s\S*$/u);
  let kept = clean.slice(0, space >= 120 ? space : 197);
  if ((kept.match(/`/gu)?.length ?? 0) % 2 === 1) kept = kept.slice(0, kept.lastIndexOf("`")).trimEnd();
  return `${kept}...`;
}

/**
 * Triage's open questions under its block: each masked like the reason and on one line, at most 5 lines
 * (the fifth `- …` when more are open). A question the thread must not see is left out.
 */
function questionLines(reason: string, ctx: RenderContext | undefined): string[] {
  const shown = questionsOf(reason)
    .map((question) => publicText(question, ctx?.scope ?? NO_SCOPE, { inline: true, prepare: line200 }))
    .filter((question): question is string => question !== null && question !== "");
  const kept = shown.length > 5 ? [...shown.slice(0, 4), "…"] : shown;
  return kept.map((question) => `- ${question}`);
}

/**
 * A block's comment, in one line: its head's first line (masked, at most 200 characters; a project's names
 * the member, `blockHead`) and who acts. Triage's open questions follow it as a list: a person answers them.
 * The poster adds the footer; the steps are on the box (`recoveryOf`, the ledger's `blocked` event).
 */
export function renderBlocked(reason: string, runID: string, ctx?: RenderContext): string {
  const first = blockHead(reason).text.split(/\r\n|\r|\n/u)[0] ?? "";
  const shown = publicText(first, ctx?.scope ?? NO_SCOPE, { inline: true, prepare: line200 });
  const said = (shown === null ? "its reason is on the box" : shown === "" ? "no reason given" : shown).trimEnd();
  const cls = classifyBlock(reason);
  const acts = cls === "questions" ? "Reply with the answers, and abox tries again." : actorWords(actorOf(cls), runID);
  const line = `abox cannot continue: ${said}${/[.!?]$/u.test(said) ? "" : "."} ${acts}`;
  const questions = cls === "questions" ? questionLines(reason, ctx) : [];
  return questions.length === 0 ? line : [line, "", ...questions].join("\n");
}

/** Fixed words only, never the reviewer's text. */
export function reviewLimitNotice(ctx: RenderContext | undefined, where: string): string[] {
  const limit = ctx?.reviewLimit;
  if (!limit) return [];
  const count = `${limit.rounds} review round${limit.rounds === 1 ? "" : "s"}`;
  return [
    "",
    `**Review limit reached:** the review loop ended after ${count} with the reviewer still asking for changes. Treat this as unfinished: ${where}.`,
  ];
}

/** A change a comment links: its id as shown (`#179`, another repository's `o/b#3`) and its link. */
export interface LinkedChange {
  id: string;
  url: string;
}

/** The line of what a person can do once a change is in review: a correction on the thread, else on the change. */
export function changeAction(ctx: RenderContext | undefined): string {
  return ctx?.otherSource ? `Ask for changes on the ${wordsIn(ctx).short}.` : `Comment \`${prefixOf(ctx)}\` with a change to make.`;
}

/** A cost's extras as a comment's lines (one line and a blank one), none when there are none. */
export function extrasBlock(ctx: RenderContext | undefined): string[] {
  const line = costExtras(ctx?.cost);
  return line ? [line, ""] : [];
}

/**
 * A build's delivery: the draft's link (a project's every member's), at most 5 summary lines (the full
 * summary, the tests and the cost are in its body), the review limit's warning, the cost's extras and what to do now.
 */
export function renderDelivered(changes: readonly LinkedChange[], summary: string, ctx?: RenderContext): string {
  const w = wordsIn(ctx);
  const one = changes.length === 1 ? changes[0] : undefined;
  return [
    one !== undefined
      ? `Draft ${w.short} [${one.id}](${one.url}) is ready for review.`
      : `Draft ${w.short}s are ready for review: ${changes.map((change) => `[${change.id}](${change.url})`).join(", ")}.`,
    "",
    postable(summary, ctx, "Delivered the requested change.", { prepare: (clean) => truncate(tidySummary(clean, 5), 1500) }),
    ...reviewLimitNotice(ctx, `the open points are in the ${w.change} description`),
    "",
    ...extrasBlock(ctx),
    changeAction(ctx),
  ].join("\n");
}

/**
 * The reply to a person not on the people list: the source writes their mention before it (`reply`'s
 * `mention`, in its channel's syntax). Never starts a line with the mention prefix.
 */
export function renderRefusal(): string {
  return "is not on this box's people list. An admin can add you.";
}

/** `text` as one POSIX shell word: single-quoted, each `'` in it as `'\''`. */
function shellQuote(text: string): string {
  return `'${text.replace(/'/g, "'\\''")}'`;
}

/**
 * How to follow a task: the CLI's `abox tasks` (the thread, quoted) and the web's task page (its key
 * `SOURCE:THREAD`, encoded). abox posts no status on the thread: the CLI and the web show it. A
 * source's thread id is not checked: both commands are copied into a shell, so the thread is one quoted word, and the
 * page too when its encoding leaves a shell's character (`'`, `(`).
 */
function followText(source: string, thread: string): string {
  const page = `/tasks/${encodeURIComponent(`${source}:${thread}`)}`;
  return `Follow it: ${codeSpan(`abox tasks ${shellQuote(thread)}`)} or \`abox web --open ${/^[\w%./-]+$/.test(page) ? page : shellQuote(page)}\``;
}

/** The start comment, once per task's start: what it does first, and how to follow it. */
export function renderStarted(plan: boolean, source: string, thread: string): string {
  return `${plan ? "Planning first." : "Working on it."} ${followText(source, thread)}`;
}

/** `/abox status`'s one line: the task's state (the task table's words), its run's phase, its spend. */
export function renderStatusLine(view: { state: string; phase?: string; spentUSD?: number; source: string; thread: string }): string {
  const head = [capital(view.state), ...(view.phase ? [view.phase] : []), ...(view.spentUSD !== undefined ? [`${formatUSD(view.spentUSD)} so far`] : [])];
  return `${head.join(" · ")}. ${followText(view.source, view.thread)}`;
}

/**
 * `/abox help`'s reply, built from the grammar's verb table: how to start, each verb with its line, the
 * options. `prefix` is `mentions.prefix`; `w` the thread's source's words.
 */
export function renderHelp(prefix: string, w: Pick<Words, "thread"> = NEUTRAL_WORDS): string {
  return [
    `- \`${prefix} <request>\`: start work on this ${w.thread}, or steer a run in progress`,
    ...VERBS.map((verb) => `- \`${prefix} ${verb}\`: ${VERB_LINES[verb](w.thread)}`),
    "",
    "Options, on the command's first line: `model=`, `variant=`, `harness=`, `budget=` and `gates=` (`resume budget=+N`, `go budget=N gates=phase`).",
  ].join("\n");
}

/** The new-thread hint: how to start, and how to plan first. */
export function renderHint(prefix: string): string {
  return `Comment \`${prefix}\` to start, or \`${prefix} plan\` to plan first.`;
}


