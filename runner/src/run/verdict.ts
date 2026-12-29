import { checkQuestions } from "../../../contracts/agent-harness@1/handoff.js";
import type { Question } from "../../../contracts/agent-harness@1/types.js";
import { publicText } from "../publictext.js";
import { NO_SCOPE, type PublicTextScope } from "../safetext.js";
import { taskTypeOf, type TaskType } from "../task-type.js";
import { truncate } from "../util.js";

type Risk = "low" | "medium" | "high";

export interface Verdict {
  actionable: boolean;
  confidence: number;
  summary: string;
  reason: string;
  /** A not-actionable verdict's round: 1 to 5 items, checked as `ask_people`'s are (`checkQuestions`). */
  questions: Question[];
  plan: string[];
  risk: Risk;
  /** With `actionable` false: the request only asks a question, which the explorer answers. */
  question: boolean;
  /** Absent when the triager gave none, or a word that is not one of the list. */
  type?: TaskType;
  /** The scheduler's input. Empty or absent: such a build waits beside any other run. */
  areas?: string[];
  /** A project task's: the members' folders the plan expects to change. Absent outside a project. */
  members?: string[];
}

/** What a project task's verdict is checked against: its members' folders. */
interface VerdictProject {
  folders: readonly string[];
}

export const WHOLE_REPOSITORY = ".";
/** More than this counts as the whole repository, never cut. */
export const AREAS_MAX = 40;
const AREA_CHARS_MAX = 200;

/**
 * Data only, never opened as paths. Not a list: none. Too many entries, `.`, empty, or an entry with a `..` component,
 * a control character or over 200 characters: the whole repository (never dropped, which would under-report).
 * Duplicates go; the order is kept.
 */
export function normaliseAreas(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  if (raw.length > AREAS_MAX) return [WHOLE_REPOSITORY];
  const out: string[] = [];
  const add = (area: string) => {
    if (!out.includes(area)) out.push(area);
  };
  for (const entry of raw) {
    if (typeof entry !== "string") continue;
    let area = entry.replace(/`/g, "").trim();
    const quoted = /^(["'])(.*)\1$/s.exec(area);
    if (quoted) area = (quoted[2] as string).trim();
    if (area.length > AREA_CHARS_MAX || /[\u0000-\u001f\u007f]/.test(area)) {
      add(WHOLE_REPOSITORY);
      continue;
    }
    area = area.replace(/\\/g, "/");
    area = area.replace(/^\/+/, "");
    area = area.replace(/\/{2,}/g, "/");
    while (area.startsWith("./")) area = area.slice(2);
    const wildcard = area.search(/[*?[]/);
    if (wildcard >= 0) {
      const before = area.slice(0, wildcard);
      area = before.includes("/") ? before.slice(0, before.lastIndexOf("/")) : "";
    }
    area = area.replace(/\/+$/, "");
    if (area.split("/").includes("..") || area === "" || area === ".") area = WHOLE_REPOSITORY;
    add(area);
  }
  return out;
}

export function parseVerdict(text: string, project?: VerdictProject): Verdict {
  const cleaned = text.trim().replace(/^```(?:json)?\s*/i, "").replace(/```$/, "");
  const start = cleaned.indexOf("{");
  const end = cleaned.lastIndexOf("}");
  if (start === -1 || end === -1 || end <= start) throw new Error("no JSON object in model output");

  let parsed: unknown;
  try {
    parsed = JSON.parse(cleaned.slice(start, end + 1));
  } catch (error) {
    throw new Error(`invalid JSON from model: ${(error as Error).message}`);
  }
  return validateVerdict(parsed, project);
}

export function validateVerdict(raw: unknown, project?: VerdictProject): Verdict {
  if (!raw || typeof raw !== "object") throw new Error("verdict must be an object");
  const v = raw as Record<string, unknown>;

  if (typeof v.actionable !== "boolean") throw new Error("verdict.actionable must be a boolean");
  const confidence = typeof v.confidence === "number" ? v.confidence : 0;
  const summary = typeof v.summary === "string" ? v.summary.trim() : "";
  const reason = typeof v.reason === "string" ? v.reason.trim() : "";
  if (!summary) throw new Error("verdict.summary is required");

  const questions = v.actionable ? [] : verdictQuestions(v.questions);
  const plan = Array.isArray(v.plan) ? v.plan.filter((p): p is string => typeof p === "string") : [];
  const risk: Risk = v.risk === "high" || v.risk === "medium" || v.risk === "low" ? v.risk : "medium";

  const question = !v.actionable && v.question === true;
  if (!v.actionable && !reason && !question && questions.length === 0) {
    throw new Error("verdict.reason is required when actionable is false, there are no questions and it is not a question");
  }

  const verdict: Verdict = {
    actionable: v.actionable,
    confidence: Math.max(0, Math.min(1, confidence)),
    summary,
    reason,
    questions,
    plan,
    risk,
    question,
    areas: project ? projectAreas(v.areas, project) : normaliseAreas(v.areas),
  };
  const type = taskTypeOf(v.type);
  if (type !== null) verdict.type = type;
  // Outside a project, `members` is an unknown key: dropped, as every other one is.
  if (project && v.members !== undefined) verdict.members = verdictMembers(v.members, project);
  return verdict;
}

/**
 * A not-actionable verdict's questions: none (absent or `[]`), or round items checked by the contract's
 * one check (`checkQuestions`: 1 to 5, each with `topic`, `question`, `recommended`, `options` optional). Model text:
 * a plain string, or any other shape, makes the verdict invalid. An actionable verdict's are
 * never read.
 */
function verdictQuestions(raw: unknown): Question[] {
  if (raw === undefined || raw === null || (Array.isArray(raw) && raw.length === 0)) return [];
  const checked = checkQuestions(raw);
  if ("problem" in checked) throw new Error(`verdict.${checked.problem}`);
  return checked.questions;
}

/** The verdict's members: an entry that is not a folder of the project is dropped, as an unknown area is. */
function verdictMembers(raw: unknown, project: VerdictProject): string[] {
  const out: string[] = [];
  for (const entry of Array.isArray(raw) ? raw : []) {
    const folder = typeof entry === "string" ? entry.replace(/`/g, "").trim().replace(/\/+$/, "") : "";
    if (project.folders.includes(folder) && !out.includes(folder)) out.push(folder);
  }
  return out;
}

/** In a project, every area starts with a member's folder. An area outside them counts as the whole project (`.`). */
function projectAreas(raw: unknown, project: VerdictProject): string[] {
  const out: string[] = [];
  for (const area of normaliseAreas(raw)) {
    const inside = area !== WHOLE_REPOSITORY && project.folders.includes(area.split("/")[0]!);
    const kept = inside ? area : WHOLE_REPOSITORY;
    if (!out.includes(kept)) out.push(kept);
  }
  return out;
}

/** The questions a blocked comment lists (model text): each `topic: question`, public-safe and cut. */
export function postableQuestions(
  questions: readonly Question[],
  scope: PublicTextScope | undefined,
): { shown: string[]; withheld: boolean } {
  const shown: string[] = [];
  let withheld = false;
  for (const question of questions.slice(0, 20)) {
    const out = publicText(`${question.topic}: ${question.question}`, scope ?? NO_SCOPE, { inline: true, prepare: (clean) => truncate(clean, 600) });
    if (out === null) withheld = true;
    else if (out !== "") shown.push(out);
  }
  return { shown, withheld };
}
