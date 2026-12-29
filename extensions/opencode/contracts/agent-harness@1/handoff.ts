// agent-harness@1's handoff (the fields a lead hands its next session) and the questions a lead asks the people
// (`ask_people`): their types, their bounds and one check for all who read one: abox's MCP server (its tools' input), the
// harnesses (the call they accept, kept on the session) and agentd (untrusted text). It imports nothing: abox's MCP server
// carries this file alone, each harness its kit (scripts/dev/kit.mjs).

/**
 * One question the lead asks the people (`ask_people`): `topic` (a few words), `question`, the answer it
 * recommends, and `options` (other answers), when it has some. Its check: `checkQuestions`.
 */
export interface Question {
  topic: string;
  question: string;
  recommended: string;
  options?: string[];
}

/**
 * What a lead hands its next session: `goal` (the goal and what done means), `done`, `next` (required);
 * the rest optional. Its check: `checkHandoff`.
 */
export interface Handoff {
  goal: string;
  done: string[];
  next: string[];
  decisions?: string[];
  findings?: string[];
  pitfalls?: string[];
  /** Commands that prove the work. */
  checks?: string[];
  /** Open questions. */
  questions?: string[];
  donts?: string[];
  unfinished?: string[];
}

/** At most this many items in a list. */
export const HANDOFF_ITEMS = 30;
/** At most this many characters in an item, and in `goal`. */
export const HANDOFF_ITEM_CHARS = 2_000;
/** At most this many bytes in all (the fields as JSON, UTF-8). */
export const HANDOFF_BYTES = 32 * 1024;

/**
 * A session's reminder, and its handoff below an ask, need its context this many tokens past its first
 * read (the harness's base: the system prompt, the tools, the first prompt), as well as at or past its point.
 */
export const MIN_SESSION_TOKENS = 20_000;

/** The lists a handoff must hold (`goal` is required too: text). */
export const HANDOFF_REQUIRED = ["done", "next"] as const;
/** The lists a handoff may hold. */
export const HANDOFF_OPTIONAL = ["decisions", "findings", "pitfalls", "checks", "questions", "donts", "unfinished"] as const;

const isObject = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === "object" && !Array.isArray(v);

function list(field: string, value: unknown): string[] | string {
  if (!Array.isArray(value)) return `${field} must be a list of text.`;
  if (value.length > HANDOFF_ITEMS) return `${field} has ${value.length} items. The limit is ${HANDOFF_ITEMS}.`;
  for (const [i, item] of value.entries()) {
    if (typeof item !== "string") return `${field}[${i}] must be text.`;
    if (item.length > HANDOFF_ITEM_CHARS) return `${field}[${i}] has ${item.length} characters. The limit is ${HANDOFF_ITEM_CHARS}.`;
  }
  return value as string[];
}

/**
 * A handoff checked: its fields (only the known ones, unknown fields dropped), or the first problem, which names the
 * field. A problem is a sentence the lead reads and can act on.
 */
export function checkHandoff(value: unknown): { handoff: Handoff } | { problem: string } {
  if (!isObject(value)) return { problem: "The handoff must be an object." };
  if (typeof value.goal !== "string" || value.goal.trim() === "") return { problem: "goal is missing. Write the goal and what done means." };
  if (value.goal.length > HANDOFF_ITEM_CHARS) return { problem: `goal has ${value.goal.length} characters. The limit is ${HANDOFF_ITEM_CHARS}.` };
  const handoff: Handoff = { goal: value.goal, done: [], next: [] };
  for (const field of HANDOFF_REQUIRED) {
    if (value[field] === undefined) return { problem: `${field} is missing. Give it as a list of text (it may be empty).` };
    const checked = list(field, value[field]);
    if (typeof checked === "string") return { problem: checked };
    handoff[field] = checked;
  }
  for (const field of HANDOFF_OPTIONAL) {
    if (value[field] === undefined) continue;
    const checked = list(field, value[field]);
    if (typeof checked === "string") return { problem: checked };
    handoff[field] = checked;
  }
  const bytes = Buffer.byteLength(JSON.stringify(handoff), "utf8");
  if (bytes > HANDOFF_BYTES) return { problem: `The handoff has ${bytes} bytes. The limit is ${HANDOFF_BYTES}. Shorten the longest fields.` };
  return { handoff };
}

/** The question rounds a task asks at most, triage and the lead together. */
export const MAX_QUESTION_ROUNDS = 5;
/** At most this many questions in a round. */
export const QUESTIONS_MAX = 5;
/** At most this many characters in a question's topic, its question and its recommended answer. */
export const QUESTION_TOPIC_CHARS = 60;
export const QUESTION_CHARS = 500;
export const QUESTION_RECOMMENDED_CHARS = 300;
/** At most this many options, each at most this many characters. */
export const QUESTION_OPTIONS = 4;
export const QUESTION_OPTION_CHARS = 200;

function text(field: string, value: unknown, max: number): string | null {
  if (typeof value !== "string" || value.trim() === "") return `${field} is missing. Give it as text.`;
  if (value.length > max) return `${field} has ${value.length} characters. The limit is ${max}.`;
  return null;
}

/**
 * The questions checked (the `ask_people` tool's input, `{questions: [...]}`, or its list): 1 to 5, each with `topic`,
 * `question` and `recommended` (text) and `options` (at most 4, optional); unknown fields dropped. Or the first
 * problem, which names the field: a sentence the lead reads and can act on.
 */
export function checkQuestions(value: unknown): { questions: Question[] } | { problem: string } {
  const list = isObject(value) ? value.questions : value;
  if (!Array.isArray(list)) return { problem: "questions must be a list of questions." };
  if (list.length === 0) return { problem: "questions is empty. Ask at least one question." };
  if (list.length > QUESTIONS_MAX) return { problem: `questions has ${list.length} questions. The limit is ${QUESTIONS_MAX}.` };
  const questions: Question[] = [];
  for (const [i, item] of list.entries()) {
    if (!isObject(item)) return { problem: `questions[${i}] must be an object.` };
    const problem = text(`questions[${i}].topic`, item.topic, QUESTION_TOPIC_CHARS)
      ?? text(`questions[${i}].question`, item.question, QUESTION_CHARS)
      ?? text(`questions[${i}].recommended`, item.recommended, QUESTION_RECOMMENDED_CHARS);
    if (problem !== null) return { problem };
    const question: Question = { topic: item.topic as string, question: item.question as string, recommended: item.recommended as string };
    if (item.options !== undefined) {
      if (!Array.isArray(item.options)) return { problem: `questions[${i}].options must be a list of text.` };
      if (item.options.length > QUESTION_OPTIONS) {
        return { problem: `questions[${i}].options has ${item.options.length} options. The limit is ${QUESTION_OPTIONS}.` };
      }
      for (const [j, option] of item.options.entries()) {
        const why = text(`questions[${i}].options[${j}]`, option, QUESTION_OPTION_CHARS);
        if (why !== null) return { problem: why };
      }
      question.options = item.options as string[];
    }
    questions.push(question);
  }
  return { questions };
}
