import { lstatSync, readFileSync } from "node:fs";
import { join } from "node:path";

import type { ThreadContext } from "../contracts.js";
import type { RepoConfig } from "../config.js";
import { DEFAULT_MAX_QUESTION_ROUNDS } from "../config-limits.js";
import { renderMaintainerInstruction } from "../feedback.js";
import type { RunTrigger } from "../state.js";
import { truncate } from "../util.js";
import type { Words } from "../words.js";
import { protectedList } from "./policy.js";
import { renderTemplate, type ProjectContext } from "./project-prompt.js";

/** An issue's context for the prompts: its source's (`context`), its number known. */
export type ThreadView = ThreadContext & { number: number };

const MAX_AGENTS_MD = 12_000;
const MAX_BODY = 12_000;
const MAX_COMMENTS = 6;
const MAX_COMMENT_BODY = 2_000;

export function promptDir(): string {
  return process.env.ABOX_AGENTD_PROMPTS ?? join(import.meta.dirname, "..", "..", "..", "config", "prompts");
}

/** Triage's line for a task that plans first. */
export const PLAN_MODE_LINE = "This task plans first: do not ask questions; the planner asks them.";

/** An admin's own prompt is checked against these (`cli/testdata/prompt-placeholders.json` holds them for the Go check). */
export const TRIAGE_PLACEHOLDERS = ["REPO", "ISSUE_JSON", "PROJECT_AGENTS_MD", "MAINTAINER_INSTRUCTION", "PROTECTED", "PROJECT", "DECISIONS", "MAX_ROUNDS", "PLAN_MODE"] as const;

/**
 * Replaced through a replacer function: string replacements interpret `$&` and `$'`, so untrusted issue text could
 * corrupt the prompt. Other `{{...}}` stay.
 */
export function fillPlaceholders(template: string, names: readonly string[], values: Record<string, string>): string {
  const pattern = new RegExp(`\\{\\{(${names.join("|")})\\}\\}`, "g");
  return template.replace(pattern, (_match, key: string) => values[key] ?? "");
}

/** `/etc/abox/prompts/run`, deployed and checked by `config sync`. */
export function promptOverrideDir(): string | undefined {
  return process.env.ABOX_AGENTD_PROMPT_OVERRIDES || undefined;
}

/** A regular file only (a link is never followed). A folder that cannot be looked into is an error, not a default. */
export function promptOverride(name: string): string | undefined {
  const dir = promptOverrideDir();
  if (!dir) return undefined;
  const file = join(dir, name);
  try {
    return lstatSync(file).isFile() ? file : undefined;
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (code === "ENOENT" || code === "ENOTDIR") return undefined;
    throw error;
  }
}

export function readPrompt(name: string): string {
  return readFileSync(promptOverride(name) ?? join(promptDir(), name), "utf8");
}

export function promptOverrideHint(name: string): string {
  let file: string | undefined;
  try {
    file = promptOverride(`${name}.md`);
  } catch {
    file = undefined;
  }
  return file ? `; the ${name} prompt is yours (\`abox prompts diff run/${name}\`)` : "";
}

/** The issue as a prompt shows it (`{{ISSUE_JSON}}`): its newest comments, each text cut. */
export function issueBlock(issue: ThreadView, repo: RepoConfig): Record<string, unknown> {
  const comments = (issue.comments ?? []).slice(-MAX_COMMENTS).map((comment) => ({
    author: comment.author,
    createdAt: comment.at || null,
    body: truncate(comment.body, MAX_COMMENT_BODY),
  }));
  return {
    repo: repo.slug,
    base_branch: repo.base,
    number: issue.number,
    title: issue.title,
    url: issue.url,
    author: issue.author,
    body: truncate(issue.body, MAX_BODY),
    labels: [...issue.labels],
    comments,
  };
}

export function buildPrompt(
  issue: ThreadView,
  repo: RepoConfig,
  projectAgentsMd: string | null,
  trigger?: RunTrigger,
  /** `decisions`: the decision log's answered lines (`decisionLines`), "" when none; `maxRounds`: the limit (default 5). */
  terms: { words?: Words; protected?: readonly string[]; decisions?: string; maxRounds?: number; plans?: boolean } = {},
  /** A project task's: `projectAgentsMd` is then the members' files, each already capped (`renderMembersAgentsMd`). */
  project?: ProjectContext,
): string {
  const template = readPrompt("triage.md");
  const values: Record<string, string> = {
    REPO: repo.slug,
    ISSUE_JSON: JSON.stringify(issueBlock(issue, repo), null, 2),
    PROJECT_AGENTS_MD: projectAgentsMd ? (project ? projectAgentsMd : truncate(projectAgentsMd, MAX_AGENTS_MD)) : "(no project AGENTS.md)",
    MAINTAINER_INSTRUCTION: renderMaintainerInstruction(trigger, terms.words),
    PROTECTED: protectedList(terms.protected),
    DECISIONS: terms.decisions || "(none)",
    MAX_ROUNDS: String(terms.maxRounds ?? DEFAULT_MAX_QUESTION_ROUNDS),
    // A task that plans first: triage asks nothing, the planner asks
    PLAN_MODE: terms.plans === true ? `\n\n${PLAN_MODE_LINE}` : "",
  };
  return renderTemplate(template, TRIAGE_PLACEHOLDERS, values, project);
}
