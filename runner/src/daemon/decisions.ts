/**
 * A task's decision log: the questions its rounds asked (triage's, the lead's) and the people's answers,
 * `decisions/<task key>.json` in agentd's state folder (`0600`, written whole; the folder `0700`), every text field
 * masked with the run's secret values before it is written, gone with the record. The record keeps only the count
 * (`decisions`) and the last round (`round`: its number, its open questions). Only the core writes it: the questions
 * checked, the answers placed by code. `values`: the run's secrets (`context.ts`'s `secrets`, as the handoff store's).
 */
import { readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import type { Question } from "../../../contracts/agent-harness@1/types.js";
import { decisionLines, renderDecisions, type AnswerHow, type DecisionEntry } from "../run/decisions-prompt.js";
import type { RenderContext } from "../run/comments.js";
import { withoutUnseen } from "../run/round.js";
import { stripUnsafeChars } from "../safetext.js";
import type { TaskRound } from "../state-threads.js";
import { redact } from "../util.js";
import type { Deps } from "./deps.js";
import { sweepTasks, taskKey, taskPath, writeTaskFile, type StateDirOf, type TaskRef } from "./taskfile.js";

type StoreDeps = Pick<Deps, "paths" | "state" | "now">;

/** The entries a log keeps: past it the oldest answered go first. */
export const DECISIONS_KEPT = 100;
/** A question is cut at this many characters, an answer at this many; the topic, recommendation and options at the contract's. */
const DECISION_QUESTION_CHARS = 500;
const DECISION_ANSWER_CHARS = 2_000;
const TOPIC_CHARS = 60;
const RECOMMENDED_CHARS = 300;
const OPTION_CHARS = 200;
const OPTIONS = 4;

interface DecisionsFile {
  /** The next entry's number. */
  next: number;
  entries: DecisionEntry[];
}

const rootOf = (d: StateDirOf): string => join(d.paths.stateDir, "decisions");

export function decisionsFile(d: StateDirOf, at: TaskRef): string {
  return taskPath(rootOf(d), at, ".json");
}

const cut = (text: string, max: number): string => (text.length <= max ? text : `${text.slice(0, max - 1)}…`);
// characters a reader cannot see never reach the log, the comment or an answer
const masked = (text: string, values: readonly string[], max: number): string => cut(redact(stripUnsafeChars(String(text)), values), max);

const isCount = (value: unknown): value is number => typeof value === "number" && Number.isSafeInteger(value) && value > 0;
const isString = (value: unknown): value is string => typeof value === "string";

function isEntry(value: unknown): value is DecisionEntry {
  if (typeof value !== "object" || value === null) return false;
  const entry = value as Record<string, unknown>;
  return isCount(entry.n) && isCount(entry.round) && (entry.by === "triage" || entry.by === "lead") &&
    isString(entry.topic) && isString(entry.question) && isString(entry.recommended) &&
    (entry.answer === undefined || isString(entry.answer));
}

function load(d: StateDirOf, at: TaskRef): DecisionsFile {
  try {
    const parsed = JSON.parse(readFileSync(decisionsFile(d, at), "utf8")) as Partial<DecisionsFile>;
    const entries = Array.isArray(parsed.entries) ? parsed.entries.filter(isEntry) : [];
    const top = entries.reduce((max, entry) => Math.max(max, entry.n), 0);
    return { next: isCount(parsed.next) && parsed.next > top ? parsed.next : top + 1, entries };
  } catch {
    return { next: 1, entries: [] };
  }
}

/** The newest `DECISIONS_KEPT`: the oldest answered go first, then the oldest. */
function capped(entries: DecisionEntry[]): DecisionEntry[] {
  const out = [...entries];
  while (out.length > DECISIONS_KEPT) {
    const answered = out.findIndex((entry) => entry.answer !== undefined);
    out.splice(answered === -1 ? 0 : answered, 1);
  }
  return out;
}

function save(d: StateDirOf, at: TaskRef, file: DecisionsFile): DecisionsFile {
  const kept = { next: file.next, entries: capped(file.entries) };
  writeTaskFile(decisionsFile(d, at), kept);
  return kept;
}

const isoOf = (d: Pick<Deps, "now">): string => new Date(d.now()).toISOString();

/** The record's view of the log: its count, and the round's questions still open. */
function noteRecord(d: StoreDeps, at: TaskRef, file: DecisionsFile, round?: TaskRound): void {
  const record = d.state.data.threads[taskKey(at)];
  if (record === undefined) return;
  record.decisions = file.entries.length;
  const open = new Set(file.entries.filter((entry) => entry.answer === undefined).map((entry) => entry.n));
  const current = round ?? record.round;
  if (current !== undefined) record.round = { ...current, open: current.open.filter((n) => open.has(n)) };
  d.state.save();
}

/**
 * A new round: `questions` (checked by the caller: `checkQuestions`, or the verdict's) join the log as open entries,
 * numbered on from the task's last. Its number is the task's next; `roundsLeft` is the caller's check. Returns
 * the round and its entries (masked, as the round's comment shows them), or null when there is no question.
 * `ctx`: the comment's, so that a recommendation its readers cannot see is not kept (`withoutUnseen`).
 */
export function openRound(
  d: StoreDeps,
  at: TaskRef,
  by: "triage" | "lead",
  questions: readonly Question[],
  values: readonly string[],
  ctx?: RenderContext,
): { round: TaskRound; entries: DecisionEntry[] } | null {
  if (questions.length === 0) return null;
  const file = load(d, at);
  const record = d.state.data.threads[taskKey(at)];
  const n = file.entries.reduce((max, entry) => Math.max(max, entry.round), record?.round?.n ?? 0) + 1;
  const entries = questions.map((question, i): DecisionEntry => {
    const options = (question.options ?? []).slice(0, OPTIONS).map((option) => masked(option, values, OPTION_CHARS));
    return withoutUnseen({
      n: file.next + i,
      round: n,
      by,
      topic: masked(question.topic, values, TOPIC_CHARS),
      question: masked(question.question, values, DECISION_QUESTION_CHARS),
      recommended: masked(question.recommended, values, RECOMMENDED_CHARS),
      ...(options.length > 0 ? { options } : {}),
    }, ctx);
  });
  const kept = save(d, at, { next: file.next + entries.length, entries: [...file.entries, ...entries] });
  const round: TaskRound = { n, open: entries.map((entry) => entry.n), at: isoOf(d), by };
  noteRecord(d, at, kept, round);
  sweepTasks(d, rootOf(d), at, ".json");
  return { round, entries };
}

/** An open question answered (`how`: reply, yes, go); null when `n` is not open. */
export function answer(
  d: StoreDeps,
  at: TaskRef,
  n: number,
  text: string,
  how: Exclude<AnswerHow, "revised">,
  person: string | undefined,
  values: readonly string[],
): DecisionEntry | null {
  const file = load(d, at);
  const entry = file.entries.find((candidate) => candidate.n === n);
  if (entry === undefined || entry.answer !== undefined) return null;
  entry.answer = masked(text, values, DECISION_ANSWER_CHARS);
  entry.how = how;
  if (person) entry.person = masked(person, values, DECISION_ANSWER_CHARS);
  entry.at = isoOf(d);
  noteRecord(d, at, save(d, at, file));
  return entry;
}

/** A confirmed change to an answered question: the new answer, the earlier one kept in `was`; null when none. */
export function revise(
  d: StoreDeps,
  at: TaskRef,
  n: number,
  now: string,
  person: string | undefined,
  values: readonly string[],
): DecisionEntry | null {
  const file = load(d, at);
  const entry = file.entries.find((candidate) => candidate.n === n);
  if (entry === undefined || entry.answer === undefined) return null;
  entry.was = entry.answer;
  entry.answer = masked(now, values, DECISION_ANSWER_CHARS);
  entry.how = "revised";
  if (person) entry.person = masked(person, values, DECISION_ANSWER_CHARS);
  else delete entry.person;
  entry.at = isoOf(d);
  noteRecord(d, at, save(d, at, file));
  return entry;
}

/** The task's log, oldest first ([] when none). */
export function readDecisions(d: StateDirOf, at: TaskRef): DecisionEntry[] {
  return load(d, at).entries;
}

/** The questions not answered yet. */
export function openOf(d: StateDirOf, at: TaskRef): DecisionEntry[] {
  return readDecisions(d, at).filter((entry) => entry.answer === undefined);
}

/** The "## Decisions" section of a session's first prompt ("" when nothing is answered). */
export function decisionsSection(d: StateDirOf, at: TaskRef): string {
  return renderDecisions(readDecisions(d, at));
}

/** Triage's `{{DECISIONS}}`: the answered entries' lines ("" when none; the prompt says "(none)"). */
export function decisionLinesOf(d: StateDirOf, at: TaskRef): string {
  return decisionLines(readDecisions(d, at));
}

/** The question rounds the task may still ask: `limits.max_question_rounds` less its rounds so far (none: 0). */
export function roundsLeft(d: Pick<Deps, "state" | "config">, at: TaskRef): number {
  const asked = d.state.data.threads[taskKey(at)]?.round?.n ?? 0;
  return Math.max(0, d.config.limits.max_question_rounds - asked);
}

/** A new task on the thread starts with no decisions: the old log removed, the record's count and round cleared. */
export function forgetDecisions(d: Pick<Deps, "paths" | "state">, at: TaskRef): void {
  removeDecisions(d, at);
  const record = d.state.data.threads[taskKey(at)];
  if (record === undefined) return;
  delete record.decisions;
  delete record.round;
}

/** The task's log goes with its record. */
export function removeDecisions(d: Partial<Pick<Deps, "paths">>, at: TaskRef): void {
  // a caller with no state folder (a unit test's partial deps) has none to clean
  if (d.paths === undefined) return;
  rmSync(decisionsFile({ paths: d.paths }, at), { force: true });
}
