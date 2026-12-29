import { existsSync, mkdirSync } from "node:fs";
import { join } from "node:path";

import { costBreakdown, HIGH_RISK_MAX, unpricedModels, type RunCost } from "../budgets.js";
import { noticesTail, unpricedWarning } from "../notices.js";
import type { Finding, ReviewState } from "./reviews.js";
import { describeModels, type RepoConfig, type RoleModels } from "../config.js";
import { renderMaintainerInstruction, renderSteerPrompt, type Feedback } from "../feedback.js";
import type { Git } from "../git.js";
import type { RunTrigger } from "../state.js";
import { inlineCode, type PublicTextScope } from "../safetext.js";
import { changeAction, extrasBlock, postable, quoteTrigger, reviewLimitNotice, type LinkedChange, type RenderContext } from "./comments.js";
import { issueBlock, readPrompt, type ThreadView } from "./prompts.js";
import type { Verdict } from "./verdict.js";
import { redact, tidySummary, truncate } from "../util.js";
import { NEUTRAL_WORDS, type Words } from "../words.js";
import { protectedList } from "./policy.js";
import { commandsValue, projectAboxSlot, renderTemplate, type ProjectContext } from "./project-prompt.js";
import { withDecisions } from "./decisions-prompt.js";
import type { WorkspaceClient } from "../workspace.js";
import type { ProjectTarget } from "../workspace-proto.js";

const MAX_DIFF = 60_000;

export function teamLine(builders: number): string {
  if (!Number.isInteger(builders) || builders <= 1) return "";
  return `\n\nYou may run up to ${builders} builders at once (\`limits.max_builders_per_run\`): when the plan splits into parts\nthat touch disjoint files, follow "Working as a team" in your instructions.`;
}

export const BUILD_PLACEHOLDERS = [
  "REPO", "BRANCH", "BASE", "ISSUE_JSON", "TRIAGE_JSON", "MAINTAINER_INSTRUCTION", "SETUP", "TESTS", "SLOT", "TEAM", "CHANGE_WORD", "PROTECTED", "PROJECT",
] as const;
export const CORRECT_PLACEHOLDERS = [
  "REPO", "BRANCH", "BASE", "CHANGE", "CHANGE_WORD", "ISSUE_JSON", "CHANGE_DIFF", "FEEDBACK", "SETUP", "TESTS", "SLOT", "TEAM", "PROTECTED", "PROJECT",
] as const;

/**
 * The words and the host's protected paths a run prompt says (absent: the neutral words, the core's paths). A project
 * task passes its project: `repo` is then the issue's own member, and `slot` is ignored for the project's.
 */
interface PromptTerms {
  words?: Words;
  protected?: readonly string[];
  project?: ProjectContext;
  /** The "## Decisions" section (`renderDecisions`), after the prompt; "" or none: no section. */
  decisions?: string;
}

/** `{{SETUP}}`, `{{TESTS}}` and `{{SLOT}}`: the repository's, or in a project each member's commands and the project slot's. */
function commandValues(repo: RepoConfig, slot: number, project: ProjectContext | undefined): Record<string, string> {
  return {
    SETUP: commandsValue(project, repo.setup, (member) => member.repo.setup, "(none)"),
    TESTS: commandsValue(project, repo.test, (member) => member.repo.test, "(none configured)"),
    SLOT: String(project ? projectAboxSlot(project) : slot),
  };
}

export function buildBuildPrompt(options: {
  issue: ThreadView;
  repo: RepoConfig;
  verdict: Verdict | null;
  branch: string;
  trigger?: RunTrigger;
  slot: number;
  builders: number;
} & PromptTerms): string {
  const { issue, repo, verdict, branch, trigger } = options;
  const w = options.words ?? NEUTRAL_WORDS;
  const values: Record<string, string> = {
    REPO: repo.slug,
    BRANCH: branch,
    BASE: repo.base,
    ISSUE_JSON: JSON.stringify(issueBlock(issue, repo), null, 2),
    TRIAGE_JSON: verdict ? JSON.stringify(verdict, null, 2) : "{}",
    MAINTAINER_INSTRUCTION: renderMaintainerInstruction(trigger, w),
    ...commandValues(repo, options.slot, options.project),
    TEAM: teamLine(options.builders),
    CHANGE_WORD: w.change,
    PROTECTED: protectedList(options.protected),
  };
  return withDecisions(renderTemplate(readPrompt("build.md"), BUILD_PLACEHOLDERS, values, options.project), options.decisions);
}

export function buildCorrectionPrompt(options: {
  issue: ThreadView;
  repo: RepoConfig;
  branch: string;
  base: string;
  /** The change's number (its id when the host numbers none): the `CHANGE` placeholder (`#7`, or the id). */
  pr: number | string;
  diff: string;
  feedback: readonly Feedback[];
  slot: number;
  builders: number;
} & PromptTerms): string {
  const { issue, repo, branch, base, pr, diff, feedback } = options;
  const w = options.words ?? NEUTRAL_WORDS;
  const values: Record<string, string> = {
    REPO: repo.slug,
    BRANCH: branch,
    BASE: base,
    CHANGE: typeof pr === "number" ? `#${pr}` : pr,
    CHANGE_WORD: w.change,
    ISSUE_JSON: JSON.stringify(issueBlock(issue, { ...repo, base }), null, 2),
    CHANGE_DIFF: diff.trim() ? truncate(diff, MAX_DIFF) : "(diff unavailable; inspect the workspace directly)",
    FEEDBACK: renderSteerPrompt(feedback, w),
    ...commandValues(repo, options.slot, options.project),
    TEAM: teamLine(options.builders),
    PROTECTED: protectedList(options.protected),
  };
  return withDecisions(renderTemplate(readPrompt("correct.md"), CORRECT_PLACEHOLDERS, values, options.project), options.decisions);
}

/** agentd's git runs only in its own repository; the agents' tree is reached only through the workspace helper. */
export interface WorkspaceAccess {
  helper: Pick<WorkspaceClient, "prepare" | "export" | "validate" | "release" | "changes" | "files" | "slots">;
  repoDir: string;
  slot?: number;
  /** A project run's member: the project's slot and the member's folder in it. */
  project?: ProjectTarget;
}

export function preparedRef(branch: string): string {
  return `refs/abox/prepared/${branch}`;
}

/** Refused, never scanned in part. */
export const TOO_LARGE_TO_SCAN = "the change is too large to scan";

export const PREPARED_MISSING =
  "this run's workspace is gone or its repository was reset: send `/abox` again";

export async function ensureRepository(git: Git, repoDir: string, slug: string, log: (event: Record<string, unknown>) => void): Promise<void> {
  if (existsSync(join(repoDir, "HEAD"))) return;
  if (existsSync(repoDir)) {
    throw new Error(`agentd's repository exists but is not a git repository: ${repoDir}`);
  }
  log({ level: "info", msg: "cloning", repo: slug, dir: repoDir });
  mkdirSync(repoDir, { recursive: true, mode: 0o700 });
  await git.run(["init", "-q", "--bare"], { cwd: repoDir });
}

export async function markPrepared(git: Git, repoDir: string, branch: string, commit: string): Promise<void> {
  await git.run(["update-ref", preparedRef(branch), commit], { cwd: repoDir });
  await git.run(["update-ref", `refs/heads/${branch}`, commit], { cwd: repoDir });
}

export async function commitOf(git: Git, repoDir: string, ref: string): Promise<string> {
  return (await git.run(["rev-parse", "--verify", `${ref}^{commit}`], { cwd: repoDir })).trim();
}

/** Seeds a tree on the base branch when the agents have none; an existing one is left alone. */
export async function seedWorkspace(options: {
  git: Git;
  access: WorkspaceAccess;
  repo: RepoConfig;
  log: (event: Record<string, unknown>) => void;
}): Promise<boolean> {
  const { git, access, repo, log } = options;
  const ref = `refs/remotes/origin/${repo.base}`;
  const known = existsSync(join(access.repoDir, "HEAD"))
    ? await git.tryRun(["rev-parse", "-q", "--verify", `${ref}^{commit}`], { cwd: access.repoDir })
    : { code: 1 };
  if (known.code !== 0) {
    await ensureRepository(git, access.repoDir, repo.slug, log);
    await git.fetch(access.repoDir);
  }
  await commitOf(git, access.repoDir, ref);
  const result = await access.helper.prepare({ git, repoDir: access.repoDir, repo: repo.slug, branch: repo.base, mode: "seed", target: ref });
  return result.prepared;
}

/** AGENTS.md as committed (never the agents' tree): a regular file only, a link is not followed. */
export async function projectAgentsMd(git: Git, repoDir: string, commit: string): Promise<string | null> {
  const entry = await git.tryRun(["ls-tree", commit, "--", "AGENTS.md"], { cwd: repoDir });
  if (entry.code !== 0) return null;
  const match = /^(?:100644|100755) blob ([0-9a-f]+)\tAGENTS\.md$/.exec(entry.stdout.trim());
  if (!match) return null;
  const blob = await git.tryRun(["cat-file", "blob", match[1]!], { cwd: repoDir });
  return blob.code === 0 ? blob.stdout : null;
}

export function addedLines(diff: string): string {
  // A file's header runs from `diff --git` to its first `@@`; inside a hunk every `+` line is content, even `++ b/`.
  const added: string[] = [];
  let inHunk = false;
  for (const line of diff.split("\n")) {
    if (line.startsWith("diff --git ")) inHunk = false;
    else if (line.startsWith("@@")) inHunk = true;
    else if (inHunk && line.startsWith("+")) added.push(line.slice(1));
  }
  return added.join("\n");
}

export interface CommandResult {
  command: string;
  code: number;
  output: string;
  timedOut: boolean;
  ms?: number;
}

export interface ReviewLimitView {
  rounds: number;
  reason: "rounds" | "repeated";
  findings: Finding[];
}

/** The PR body's cost lines: the run total and one per stage and model, so they visibly add up. */
function prCostLines(cost: RunCost): string[] {
  // A model with no price counts as $0; the warning below says so.
  const lines = [`- Cost: $${cost.totalUSD.toFixed(4)}${noticesTail()}`];
  for (const stage of costBreakdown(cost)) {
    const count = stage.sessions > 1 ? ` x${stage.sessions}` : "";
    const model = stage.model ? ` (${stage.model})` : "";
    lines.push(`  - ${stage.agent}${count}${model}: $${stage.costUSD.toFixed(4)}`);
  }
  if (cost.unpriced) lines.push(`- ${unpricedWarning(unpricedModels(cost))}`);
  return lines;
}

const REVIEW_WORDS: Record<string, string> = {
  approve: "approved",
  changes_requested: "changes requested",
  unknown: "verdict not readable",
};

const LIMIT_FINDINGS_SHOWN = 10;

/** The review-limit caveat. Findings are model text: each goes through `publicText`; at most ten. */
export function prReviewLimitLines(limit: ReviewLimitView | undefined, scope: PublicTextScope | undefined): string[] {
  if (!limit) return [];
  const count = `${limit.rounds} review round${limit.rounds === 1 ? "" : "s"}`;
  const why =
    limit.reason === "repeated"
      ? "The reviewer sent back the same blocking findings twice in a row"
      : `The review loop ended after ${count} with the reviewer still asking for changes`;
  const lines = [
    "> [!WARNING]",
    `> **Review limit reached.** ${why} (\`limits.max_fix_loops\`), and this draft is what there was at that point. The repository's checks pass, but the last review did not approve: the points below were still open at that review. Treat this as unfinished.`,
  ];
  if (limit.findings.length === 0) return lines;
  lines.push("", "Open findings (the reviewer's last round):");
  for (const finding of limit.findings.slice(0, LIMIT_FINDINGS_SHOWN)) {
    const place = finding.file ? ` (${inlineCode(finding.line ? `${finding.file}:${finding.line}` : finding.file)})` : "";
    const message = postable(finding.message, scope ? { scope } : undefined, "", {
      inline: true,
      prepare: (clean) => truncate(clean, 300),
    });
    lines.push(`- ${inlineCode(finding.id)}${place}${message ? `: ${message}` : ""}`);
  }
  if (limit.findings.length > LIMIT_FINDINGS_SHOWN) {
    lines.push(`- … and ${limit.findings.length - LIMIT_FINDINGS_SHOWN} more`);
  }
  return lines;
}

export function prReviewLines(review: ReviewState | undefined): string[] {
  if (!review || review.rounds === 0) return [];
  const last = review.lastVerdict ? `, last: ${REVIEW_WORDS[review.lastVerdict] ?? "verdict not readable"}` : "";
  return [`- Review: ${review.rounds} round${review.rounds === 1 ? "" : "s"}${last}`];
}

/** At most `HIGH_RISK_MAX` paths as a list, then how many more. */
function pathLines(paths: readonly string[]): string[] {
  const rest = Math.max(0, paths.length - HIGH_RISK_MAX);
  return [
    ...paths.slice(0, HIGH_RISK_MAX).map((path) => `- ${inlineCode(path)}`),
    ...(rest > 0 ? [`- … and ${rest} more`] : []),
  ];
}

/**
 * What a reviewer reads first: the security-sensitive files with who approved their push, then the other
 * high-risk files (dependencies, containers, release and deploy scripts).
 */
export function riskLines(guarded: readonly string[], highRisk: readonly string[], approvedBy?: string): string[] {
  const others = highRisk.filter((path) => !guarded.includes(path));
  const by = approvedBy !== undefined ? `, and ${approvedBy} approved the push` : "";
  return [
    ...(guarded.length > 0 ? ["## Security-sensitive changes", "", `This change touches CI or ownership files${by}. Review them first:`, "", ...pathLines(guarded), ""] : []),
    ...(others.length > 0 ? ["## High-risk changes", "", "These files can change what is installed, built or released:", "", ...pathLines(others), ""] : []),
  ];
}

export function renderPrBody(options: {
  issue: ThreadView;
  runID: string;
  summary: string;
  validation: CommandResult[];
  highRisk: string[];
  guarded?: string[];
  approvedBy?: string;
  testsConfigured: boolean;
  models: RoleModels;
  cost: RunCost;
  review?: ReviewState;
  reviewLimit?: ReviewLimitView;
  durationMs: number;
  modelKeys: string[];
  scope?: PublicTextScope;
  /** A project's PR: a sibling's `Part of OWNER/REPO#N` (in place of `Closes #N`), its other repositories' line; a phase's plan link. */
  project?: { partOf?: string; also?: string; plan?: string };
}): string {
  const summary = redact(
    postable(options.summary, { scope: options.scope }, "Implemented the requested change.", {
      prepare: (clean) => truncate(tidySummary(clean, 12), 6000),
    }),
    options.modelKeys,
  );
  const models = describeModels(options.models, (ref) => `\`${ref}\``);
  const caveat = prReviewLimitLines(options.reviewLimit, options.scope);
  const lines = [
    // a thread with no number (an outside source's: its context names none) closes nothing: no line, never `#0`
    ...(options.project?.partOf !== undefined
      ? [`Part of ${options.project.partOf}`, ...(options.project.plan !== undefined ? [`The plan: ${options.project.plan}`] : []), ""]
      : options.issue.number > 0
        ? [`Closes #${options.issue.number}`, ""]
        : []),
    ...(options.project?.also !== undefined ? [options.project.also, ""] : []),
    ...riskLines(options.guarded ?? [], options.highRisk, options.approvedBy),
    ...(caveat.length > 0 ? [...caveat, ""] : []),
    summary || "(no summary)",
    "",
    "## Validation",
  ];
  for (const result of options.validation) {
    lines.push(`- \`${result.command}\` → exit ${result.code}`);
  }
  if (!options.testsConfigured) lines.push("- No tests configured.");
  lines.push(
    "",
    "## Run",
    `- ${models.label}: ${models.value}`,
    `- Duration: ${Math.round(options.durationMs / 1000)}s`,
    ...prReviewLines(options.review),
    ...prCostLines(options.cost),
    `- Run: \`${options.runID}\``,
    "",
    "_The reviewer is a lead-controlled subagent; tests and a human merge are the gate._",
  );
  return redact(lines.join("\n"), options.modelKeys);
}

/** A correction's comment's facts: its summary, its outcome, the tests that ran and the risk. */
interface CorrectionOptions {
  summary: string;
  changed: boolean;
  validation: ReadonlyArray<{ command: string; code: number }>;
  highRisk: string[];
  highRiskMore?: number;
  guarded?: string[];
  approvedBy?: string;
  modelKeys: string[];
  context?: RenderContext;
  /** Asked on the thread: the comment there is short and names the change that holds the full summary. */
  fullOn?: LinkedChange;
}

function correctionSummary(options: CorrectionOptions, max: number): string {
  const fallback = options.changed ? "Addressed the reviewer feedback." : "Answered the reviewer feedback.";
  const summary = postable(options.summary, options.context, fallback, { prepare: (clean) => truncate(tidySummary(clean, max), 6000) });
  return redact(summary, options.modelKeys) || "(no summary)";
}

/** The outcome when nothing changed, one line of the tests when they ran, one of the security-sensitive files and one of the high-risk ones when any. */
function correctionFacts(options: CorrectionOptions): string[] {
  const guarded = (options.guarded ?? []).map(inlineCode).join(", ");
  const ran = options.validation.map((result) => inlineCode(result.command)).join(", ");
  const risky = options.highRisk.filter((path) => options.guarded?.includes(path) !== true).slice(0, HIGH_RISK_MAX).map(inlineCode).join(", ");
  const more = (options.highRiskMore ?? 0) + Math.max(0, options.highRisk.length - HIGH_RISK_MAX);
  return [
    ...(options.changed ? [] : ["", "No code change was needed."]),
    ...(ran !== "" ? ["", `Tests passed: ${ran}.`] : []),
    ...(guarded !== "" ? ["", `**Security-sensitive changes:** ${guarded}${options.approvedBy !== undefined ? ` (approved by ${options.approvedBy})` : ""}.`] : []),
    ...(risky !== "" ? ["", `High-risk paths: ${risky}${more > 0 ? ` and ${more} more` : ""}.`] : []),
  ];
}

/**
 * A correction's (and a phase's) comment on the thread it was asked on: the quote, the summary (up to 10
 * lines), its facts, the review limit's warning, the cost's extras and what to do now. With `fullOn` (asked on the
 * thread): at most 5 summary lines and the change that holds the rest (`renderCorrectionSummary`).
 */
export function renderCorrectionComment(options: CorrectionOptions): string {
  const full = options.fullOn;
  const short = options.context?.words?.short ?? NEUTRAL_WORDS.short;
  const lines = [
    ...quoteTrigger(options.context?.trigger),
    correctionSummary(options, full ? 5 : 10),
    ...(full === undefined
      ? correctionFacts(options)
      : ["", `The full summary is on ${full.url ? `[${short} ${full.id}](${full.url})` : `${short} ${full.id}`}.`]),
    ...reviewLimitNotice(options.context, "the points still open are listed in the summary above"),
    "",
    ...extrasBlock(options.context),
    changeAction(options.context),
  ];
  return redact(lines.join("\n"), options.modelKeys);
}

/** A correction asked on the thread: its full summary and facts, on the change. */
export function renderCorrectionSummary(options: CorrectionOptions): string {
  return redact([correctionSummary(options, 10), ...correctionFacts(options)].join("\n"), options.modelKeys);
}
