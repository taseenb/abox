/**
 * A task's decision log as its prompts show it: "## Decisions" (the people's answers so far) in every new
 * session's first prompt, and "## Answers to your questions" (one round's) for the session that asked them. Pure: the
 * entries are the log's (`daemon/decisions.ts`), masked when they were written.
 */

/** How a question was answered: a person's words (or an option), a `yes` to the recommendation, `go`, a confirmed change. */
export type AnswerHow = "reply" | "yes" | "go" | "revised";

/** One question in a task's decision log, numbered from 1 across the task's rounds. With no `answer` it is open. */
export interface DecisionEntry {
  n: number;
  round: number;
  by: "triage" | "lead";
  topic: string;
  question: string;
  recommended: string;
  options?: string[];
  answer?: string;
  how?: AnswerHow;
  /** Who answered: the source's person id. */
  person?: string;
  /** When it was answered (ISO). */
  at?: string;
  /** A revised answer's earlier answer. */
  was?: string;
}

/** A prompt holds the newest answered entries that fit in this many bytes. */
const DECISIONS_PROMPT_BYTES = 16 * 1024;

const answered = (entries: readonly DecisionEntry[]): DecisionEntry[] =>
  entries.filter((entry) => typeof entry.answer === "string").sort((a, b) => a.n - b.n);

/** An answer's later lines are indented under its number. */
const indented = (text: string): string => text.trim().split("\n").join("\n   ");

/** The answered entries as `N. Topic: answer`, oldest first: the newest that fit in 16 KiB. "" when none is answered. */
export function decisionLines(entries: readonly DecisionEntry[]): string {
  const lines: string[] = [];
  let bytes = 0;
  for (const entry of answered(entries).reverse()) {
    const line = `${entry.n}. ${entry.topic}: ${indented(entry.answer ?? "")}`;
    const size = Buffer.byteLength(line, "utf8") + 1;
    if (bytes + size > DECISIONS_PROMPT_BYTES) break;
    lines.unshift(line);
    bytes += size;
  }
  return lines.join("\n");
}

/** The words above the decisions: they are the people's. */
const DECISIONS_FRAME =
  "The people on this task answered these questions. Each answer is their decision: follow it, and do not ask about it again.";

/** The "## Decisions" section of a session's first prompt; "" when the log has no answered entry. */
export function renderDecisions(entries: readonly DecisionEntry[]): string {
  const lines = decisionLines(entries);
  return lines === "" ? "" : `## Decisions\n\n${DECISIONS_FRAME}\n\n${lines}`;
}

/** A prompt with the decisions section after it (none: the prompt as is). */
export function withDecisions(prompt: string, section: string | undefined): string {
  return section ? `${prompt}\n\n${section}` : prompt;
}

/** The "## Answers to your questions" section: round `round`'s answered entries, "" when none. */
export function renderAnswers(entries: readonly DecisionEntry[], round: number): string {
  const of = answered(entries).filter((entry) => entry.round === round);
  if (of.length === 0) return "";
  const lines = of.map((entry) => `${entry.n}. ${entry.topic}: ${indented(entry.question)}\n   Answer: ${indented(entry.answer ?? "")}`);
  return `## Answers to your questions\n\nThe people answered the questions you asked. Each answer is their decision: follow it.\n\n${lines.join("\n")}`;
}
