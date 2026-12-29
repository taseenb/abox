/**
 * A phase's prompt: config/prompts/phase.md filled. The phase's file (its path in the session's folder and
 * its text) and the plan's README come from the pushed commit (`daemon/planread.ts`); the progress is the record's
 * (masked titles, counts); the decisions are the log's answered lines; `AGAIN` names the items a first run left open.
 * A plan file is the model's text: it is only quoted back to the agent, never run, read as a verb or posted. The
 * shipped template only: the phase's prompt is not one of `abox prompts`.
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { phaseTitle } from "./plan-text.js";
import { fenceFor } from "../safetext.js";
import { fillPlaceholders, promptDir } from "./prompts.js";

const PHASE_PLACEHOLDERS = ["PHASE_FILE", "PLAN_DIR", "README", "PROGRESS", "DECISIONS", "AGAIN"] as const;

/** The most open items `AGAIN` lists, and an item's characters. */
const MAX_AGAIN_ITEMS = 50;
const MAX_ITEM = 300;
const OPEN_BOX = /^\s*[-*] \[ \] (\S.*)$/;

interface PhaseProgress {
  title: string;
  done: number;
  total: number;
}

interface PhasePromptInput {
  /** The phase (from 1). */
  n: number;
  /** The plan's folder as the session sees it (`sessionDirOf`). */
  dir: string;
  file: string;
  /** The phase file's and the README's text at the pushed commit; "" when they could not be read. */
  phaseText: string;
  readme: string;
  phases: readonly PhaseProgress[];
  /** The decision log's answered lines, "" when none. */
  decisions: string;
  /** A second run's: the items the first left open. */
  open?: readonly string[];
}

/** A phase file's open checkboxes' text, in order (at most 50, each cut at 300 characters). */
export function openItems(text: string): string[] {
  const items: string[] = [];
  for (const line of text.split(/\r?\n/)) {
    const match = OPEN_BOX.exec(line);
    if (match) items.push([...match[1]!.trim()].slice(0, MAX_ITEM).join(""));
    if (items.length === MAX_AGAIN_ITEMS) break;
  }
  return items;
}

function fenced(text: string): string {
  const fence = fenceFor(text, 3);
  return `${fence}markdown\n${text.replace(/\s+$/, "")}\n${fence}`;
}

export function buildPhasePrompt(input: PhasePromptInput): string {
  const template = readFileSync(join(promptDir(), "phase.md"), "utf8");
  const path = `${input.dir}/${input.file}`;
  const unread = (file: string): string => `(abox could not read it: read \`${file}\` yourself.)`;
  const progress = input.phases.map((phase, index) => `- Phase ${index + 1}: ${phaseTitle(phase.title)}: ${phase.done} of ${phase.total} items done${index + 1 === input.n ? " (this phase)" : ""}`);
  const open = input.open ?? [];
  const values: Record<string, string> = {
    PHASE_FILE: `Phase ${input.n}, \`${path}\`:\n\n${input.phaseText.trim() === "" ? unread(path) : fenced(input.phaseText)}`,
    PLAN_DIR: input.dir,
    README: input.readme.trim() === "" ? unread(`${input.dir}/README.md`) : fenced(input.readme),
    PROGRESS: progress.length > 0 ? progress.join("\n") : "(none)",
    DECISIONS: input.decisions || "(none)",
    AGAIN: open.length === 0 ? "" : `\n## A second run\n\nThis phase ran once and left these items open:\n\n${open.map((item) => `- ${item}`).join("\n")}\n`,
  };
  return fillPlaceholders(template, PHASE_PLACEHOLDERS, values);
}
