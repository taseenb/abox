/**
 * The planner's prompt: config/prompts/plan.md filled. The issue is the JSON triage reads; the folder is
 * the core's (`planDir`); the decisions are the log's answered lines; the rounds left are the task's; the direction is
 * a revision's words, empty otherwise. The shipped template only: the planner's prompt is not one of `abox prompts`.
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";

import type { RepoConfig } from "../config.js";
import { fillPlaceholders, issueBlock, promptDir, type ThreadView } from "./prompts.js";

const PLAN_PLACEHOLDERS = ["ISSUE_JSON", "PLAN_DIR", "DECISIONS", "ROUNDS_LEFT", "DIRECTION"] as const;

interface PlanPromptInput {
  issue: ThreadView;
  repo: RepoConfig;
  /** The plan's folder in the repository. */
  dir: string;
  /** The decision log's answered lines, "" when none. */
  decisions: string;
  /** The question rounds the task may still ask. */
  roundsLeft: number;
  /** A revision's words: the people's messages on the plan, in the steer's frame. */
  direction?: string;
}

export function buildPlanPrompt(input: PlanPromptInput): string {
  const template = readFileSync(join(promptDir(), "plan.md"), "utf8");
  const direction = input.direction?.trim() ?? "";
  const values: Record<string, string> = {
    ISSUE_JSON: JSON.stringify(issueBlock(input.issue, input.repo), null, 2),
    PLAN_DIR: input.dir,
    DECISIONS: input.decisions || "(none)",
    ROUNDS_LEFT: String(Math.max(0, input.roundsLeft)),
    DIRECTION: direction === "" ? "" : `\n## A new direction\n\n${direction}\n`,
  };
  return fillPlaceholders(template, PLAN_PLACEHOLDERS, values);
}
