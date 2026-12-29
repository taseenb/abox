// A run over time: what happened, in order, and the run as it was at any moment of it. The names of the events are the
// ones agentd writes (`run_started`, `triage_started`, `build_waiting`, `blocked` ...) and, for what no box says yet, new
// ones (`file`, `request`, `memory`). A story and a finished run's record are the same list. Pure.
//
// A real run has long stretches where nothing moves. A tape plays each gap between two events in a time that grows with
// its length but much slower, so a run of a minute and one of an hour both play in about a minute or less, in the right order.
import type { Agent, Change, Check, File, Known, Member, Moves, Request, Role, Run, State, TaskType } from "./data.ts";
import { STATION_OF } from "./data.ts";
import { clamp, ease } from "./math.ts";
import { followsFor, LONG_AGO } from "./motion.ts";

/** `repo`: the repository of a file, where it is not the one of the task. `more`: how many others it has changed by then, that nobody named. */
export type Event = { at: number } & (
  | { stage: "run_started" }
  | { stage: "triage_started" | "build_started" | "correction_started" | "explore_started" }
  | { stage: "agent"; role: Role; state: Agent["state"]; model?: string; n?: number }
  | { stage: "handoff" }
  | { stage: "look"; role: Role; path: string; repo?: string; n?: number }
  | { stage: "file"; path: string; repo?: string; how: File["how"]; added: Known<number>; removed: Known<number>; n?: number; more?: number }
  | { stage: "request"; host: string; secret: string | null }
  | { stage: "memory"; recalled?: number; kept?: number; bank?: string }
  | { stage: "review"; verdict: Known<"approved" | "changes_requested">; marks?: { path: string; repo?: string }[] }
  | { stage: "step"; name: string; state: Check["state"] }
  | { stage: "build_waiting"; reason: string }
  | { stage: "build_resumed" }
  | { stage: "delivery"; changes: readonly { repo?: string; change: Change }[] }
  | { stage: "blocked"; reason: string; class: string }
  | { stage: "cancelled" }
  | { stage: "run_finished"; verdict: string }
);
export type StageName = Event["stage"];

/** What a run is, before anything happens in it, and what a record knows about it. */
export interface RunRecord {
  id: string;
  source?: string | undefined;
  ref: string;
  title: Known<string>;
  repo: string;
  project: Known<string>;
  kind: Run["kind"];
  /** What the triager finds the task to be. */
  type?: TaskType;
  /** The task's page at its source, and where the host has the repositories: the page of one is this and its name. */
  url?: string;
  root?: string;
  events: Event[];
  /** The whole cost; a moment has its share of it by time, since a record has no price for each event. */
  cost: Known<number>;
  /** What the source of the record can say; of its files, each as it changes, or all of them at the end. What it cannot is unknown in every moment, never none. */
  says: { files: "each" | "end" | "never"; requests: boolean; memory: boolean; checks: boolean; aim: boolean };
  /** A run that happened: `Run.real`. */
  real?: true;
}

/** The repositories a record works in, from all that happens in it: the one of its task first. */
export function membersOf({ repo, events }: RunRecord): string[] {
  const named = events.flatMap((event) => (event.stage === "look" || event.stage === "file" ? [event.repo] : event.stage === "delivery" ? event.changes.map((one) => one.repo) : []));
  return [...new Set([repo, ...named.filter((one) => one !== undefined)])];
}

/** What a lead's note for the next session takes to be written, and to be taken. */
const NOTE = 1.3;
/** The seconds the picture needs to show an event, before the next one. What Memory gives is there, and what it gets is over its place, before the run goes on. */
const NEEDS: Partial<Record<StageName, number>> = {
  run_started: 1.9, triage_started: 1.1, build_started: 0.9, correction_started: 0.9, explore_started: 1.1, agent: 0.4, look: 0.6, file: 0.5, memory: 2.2, handoff: NOTE,
  review: 0.6, step: 0.55, build_waiting: 1.5, blocked: 1.5, request: 0.5,
};
/** agentd scans the change and pushes it while it moves: each half of a leg of its way has the time to be seen. */
const HALF = 0.85;
/** One that starts has its code brought to it, and then reads or writes; those that start together need it once. */
const START = 1.2;
const needOf = (event: Event, next?: Event): number => (event.stage === "agent" && event.state === "active" ? (next?.stage === "agent" && next.state === "active" ? 0.15 : START) : event.stage === "delivery" ? LEAVE * followsFor(event.changes.length) + 0.2 : event.stage === "step" && event.state !== "next" && event.name in SENT ? HALF : (NEEDS[event.stage] ?? 0.4));
/** Files that come at one moment, as a record's do at its end, come together: all of them within this long. */
const TOGETHER = 2;
/** Where a step has the change (`Run.sent`), and where it is once the step is done. A step that fails keeps it there. */
const SENT: Readonly<Record<string, readonly [number, number]>> = { scan: [0.5, 1], push: [1.5, 2] };
const PACK = 1.8;
/** A request's way to the host and back, on the picture's clock. */
const REQUEST = 8;
/** Before the first event: the task is written, and is there to read for a moment. */
export const LEAD = 2.6;
const WRITES = 1.9;
const ARRIVE = 1.8;
/** What one draft takes from the bot to its place; several follow each other. */
export const LEAVE = 2.2;
const SLIDE = 0.9;
/** How long the last picture holds before a story starts again, and the end of that, in which it makes room. */
export const REST = 3;
const CLEARS = 1.4;
/** An agent waits for its code, which comes to its station. */
const WAITS = 0.6;
/** Sent on, a change takes speed and loses it over this long. */
const SOFT = 0.5;

export interface Tape {
  record: RunRecord;
  /** Its repositories (`membersOf`), and those of them that it leaves a draft for. */
  members: string[];
  drafts: ReadonlySet<string>;
  /** When each event plays, in the picture's seconds. */
  plays: number[];
  length: number;
}

export function tapeOf(record: RunRecord): Tape {
  const plays: number[] = [];
  const files = new Map<number, number>();
  for (const { stage, at } of record.events) if (stage === "file") files.set(at, (files.get(at) ?? 0) + 1);
  const need = (event: Event, next: Event): number => (event.stage === "file" && next.stage === "file" && next.at === event.at ? Math.min(needOf(event), TOGETHER / (files.get(event.at) ?? 1)) : needOf(event, next));
  let t = LEAD;
  record.events.forEach((event, n) => {
    const before = record.events[n - 1];
    if (before) t += Math.max(need(before, event), 0.46 * Math.log2(1 + Math.max(event.at - before.at, 0) / 4));
    plays.push(t);
  });
  const last = record.events[record.events.length - 1];
  const drafts = new Set(record.events.flatMap((event) => (event.stage === "delivery" ? event.changes.flatMap(({ repo = record.repo, change }) => (change.what === "draft" ? [repo] : [])) : [])));
  return { record, members: membersOf(record), drafts, plays, length: t + (last ? needOf(last) : 0) + 1 };
}

/** The record's own time at a moment of the picture. */
export function realAt(tape: Tape, t: number): number {
  const { plays, record: { events } } = tape;
  let n = 0;
  while (n + 1 < plays.length && (plays[n + 1] as number) <= t) n++;
  const [here, next] = [events[n], events[n + 1]];
  if (!here) return 0;
  if (!next) return here.at;
  const [a, b] = [plays[n] as number, plays[n + 1] as number];
  return here.at + (next.at - here.at) * clamp((t - a) / Math.max(b - a, 0.001));
}

const linesOf = (file: File | undefined): number => (file?.added ?? 0) + (file?.removed ?? 0);
/** How much a reviewer that starts with the `n`th event has read at `t`: one pass, from when its code is there to what it says of it. */
function readAt({ record: { events }, plays, length }: Tape, n: number, t: number): number {
  const end = events.findIndex((event, m) => m > n && (event.stage === "review" || event.stage === "step" || (event.stage === "agent" && event.role === "reviewer")));
  const [from, to] = [(plays[n] as number) + START - 0.3, plays[end] ?? length];
  return clamp((t - from) / Math.max(to - from, 0.5));
}
/** What the next review sends back. */
function marksAfter({ record: { events }, plays }: Tape, t: number): readonly { path: string; repo?: string }[] {
  const next = events.find((event, n) => (plays[n] as number) > t && event.stage === "review");
  return next?.stage === "review" ? (next.marks ?? []) : [];
}

/** The run of a tape that plays again and again: after its end the last picture holds, and then makes room for the first. `hold`: for how long in all. */
export function playedAt(tape: Tape, t: number, hold = REST): Run {
  const run = runAt(tape, Math.min(t, tape.length));
  return { ...run, moves: { ...run.moves, ...(run.moves?.left === undefined ? {} : { left: run.moves.left + Math.max(t - tape.length, 0) }), cleared: clamp((t - tape.length - hold + CLEARS) / CLEARS) } };
}

/** The run at a moment of the picture's clock. */
export function runAt(tape: Tape, t: number): Run {
  const { record, plays } = tape;
  const { says } = record;
  let state: State = "queued";
  const moves: Moves = {};
  let why: string | null = null;
  // Where the code was, where it goes and since when.
  let [from, to, moved] = [0, 0, -10];
  const agents = new Map<string, Agent>();
  // A repository's files by their paths.
  const files = new Map(tape.members.map((repo) => [repo, new Map<string, File>()]));
  const filesIn = (repo = record.repo): Map<string, File> => files.get(repo) as Map<string, File>;
  const unnamed = new Map<string, number>();
  const requests: Request[] = [];
  const checks = new Map<string, Check>();
  let memory: NonNullable<Run["memory"]> = { recalled: 0, last: 0, kept: 0, ago: 99, bank: record.project ?? record.repo };
  let rounds = 0;
  // What the person asked for says its own type; any other is known when the triager is done.
  let type: TaskType | null = record.kind === "run" ? null : record.kind;
  const changes = new Map<string, Change>();
  let [started, gone] = [-1, -1];
  // When the lead wrote for the next session, and when that one's lead came.
  let [wrote, takes] = [-1, -1];
  const go = (station: number, p: number): void => {
    if (station === to) return;
    from = from + (to - from) * ease(0, SLIDE, p - moved);
    [to, moved] = [station, p];
  };
  // What is made goes to the end of the lane, and the code stays where it is.
  let packing = -1;
  const pack = (p: number): void => {
    if (packing < 0) packing = p;
  };
  // Each time it is sent on: from where, how far and when. It goes on from where it is, so a step that follows at once makes no stop.
  const sends: { left: number; aim: number; from: number; at: number }[] = [{ left: 0, aim: 0, from: 0, at: 0 }];
  const sentAt = (p: number): number => {
    const { left, aim, from } = sends.findLast(({ at }) => at <= p) ?? (sends[0] as (typeof sends)[0]);
    return Math.min(left + Math.max(p - from, 0) * (0.5 / HALF), aim);
  };
  const send = (to: number, p: number): void => {
    sends.push({ left: sentAt(p), aim: Math.max(to, sends.at(-1)?.aim ?? 0), from: Math.max(p, packing + PACK), at: p });
  };
  /** Where it was in the last moments, taken together: so it starts and stops softly. */
  const softly = (p: number): number => Array.from({ length: 10 }, (_none, n) => sentAt(p - (SOFT * (n + 0.5)) / 10)).reduce((sum, one) => sum + one, 0) / 10;
  const become = (next: State, p: number): void => {
    [moves.from, moves.state] = [state, t - p];
    state = next;
  };
  const onto = (key: string, { path, repo = record.repo }: { path: string; repo?: string }, p: number): void => {
    const one = agents.get(key);
    if (one && says.aim) agents.set(key, { ...one, was: one.file, file: { repo, path }, since: t - p });
  };
  const rest = (p: number): void => {
    for (const [key, one] of agents) if (one.state === "active") agents.set(key, { ...one, state: "idle", went: t - p });
  };

  record.events.forEach((event, n) => {
    const p = plays[n] as number;
    if (p > t) return;
    switch (event.stage) {
      case "run_started":
        started = p;
        become("working", p);
        moves.here = t - p - ARRIVE;
        if (record.kind === "correction") [from, to] = [1, 1];
        break;
      case "triage_started":
      case "explore_started":
        go(0, p);
        break;
      case "build_started":
      case "correction_started":
        go(1, p);
        break;
      case "agent": {
        const key = `${event.role}-${event.n ?? 0}`;
        const was = agents.get(key);
        const model = event.model ?? was?.model ?? null;
        if (event.state === "active") {
          const slides = to !== STATION_OF[event.role] || p - moved < WAITS;
          agents.set(key, { role: event.role, state: "active", file: null, was: null, since: LONG_AGO, came: t - p - (slides ? WAITS : 0), model });
          go(STATION_OF[event.role], p);
          if (event.role === "lead" && wrote > takes) takes = p;
          if (event.role === "reviewer") moves.read = readAt(tape, n, t);
        } else agents.set(key, { role: event.role, file: null, was: null, since: LONG_AGO, came: LONG_AGO, ...was, state: event.state, went: was?.state === "active" ? t - p : (was?.went ?? LONG_AGO), model });
        if (event.role === "triage" && event.state === "done") type ??= record.type ?? null;
        break;
      }
      case "handoff":
        wrote = p;
        break;
      case "look":
        onto(`${event.role}-${event.n ?? 0}`, event, p);
        break;
      case "file": {
        const was = filesIn(event.repo).get(event.path);
        filesIn(event.repo).set(event.path, { path: event.path, how: was?.how === "added" ? "added" : event.how, added: event.added, removed: event.removed, ago: t - p, marked: false, first: was?.first ?? t - p, before: linesOf(was), healed: was?.marked ?? false });
        if (event.more !== undefined) unnamed.set(event.repo ?? record.repo, event.more);
        onto(record.kind === "plan" ? "lead-0" : `builder-${event.n ?? 0}`, event, p);
        break;
      }
      case "request":
        if (t - p < REQUEST) requests.push({ host: event.host, secret: event.secret, along: (t - p) / REQUEST });
        break;
      case "memory":
        memory = { recalled: memory.recalled + (event.recalled ?? 0), last: event.recalled ?? 0, kept: record.real ? null : (memory.kept ?? 0) + (event.kept ?? 0), ago: t - p, bank: event.bank ?? memory.bank };
        break;
      case "review":
        rounds++;
        moves.round = t - p;
        moves.approved = event.verdict === "approved" ? t - p : LONG_AGO;
        for (const { path, repo } of event.marks ?? []) {
          const file = filesIn(repo).get(path);
          if (file) filesIn(repo).set(path, { ...file, marked: true });
        }
        break;
      case "step":
        if (!checks.has(event.name) || event.state !== "next") {
          const { began, came = t - p } = checks.get(event.name) ?? {};
          checks.set(event.name, { name: event.name, state: event.state, came, ...(event.state === "next" ? {} : event.state === "now" ? { began: t - p } : { ...(began === undefined ? {} : { began }), ended: t - p }) });
        }
        rest(p);
        pack(p);
        if (event.state !== "next") send(SENT[event.name]?.[event.state === "ok" || event.state === "skipped" ? 1 : 0] ?? 0, p);
        break;
      case "build_waiting":
        become("waiting", p);
        why = event.reason;
        rest(p);
        break;
      case "build_resumed":
        become("working", p);
        why = null;
        break;
      case "delivery":
        for (const { repo = record.repo, change } of event.changes) changes.set(repo, change);
        gone = p;
        rest(p);
        pack(p);
        // From here it goes all the way.
        sends.push({ left: sentAt(p), aim: sentAt(p), from: p, at: p });
        break;
      case "blocked":
        become("blocked", p);
        why = event.reason;
        rest(p);
        break;
      case "cancelled":
        become("cancelled", p);
        rest(p);
        break;
      case "run_finished":
        become("done", p);
        rest(p);
        break;
    }
  });

  const members = tape.members.map((repo): Member => {
    const mine = [...filesIn(repo).values()];
    // Which repositories it changed is known with their files, or once agentd takes what was made.
    const changed = mine.length > 0 || (packing >= 0 && tape.drafts.has(repo)) ? true : says.files === "each" || (packing >= 0 && tape.drafts.size > 0) ? false : null;
    return { repo, changed, files: mine.length ? mine : changed === false ? [] : null, ...(unnamed.get(repo) ? { more: unnamed.get(repo) as number } : {}), change: changes.get(repo) ?? null, ...(record.root ? { url: record.root + repo } : {}) };
  });
  // What the review that goes on will send back: it is seen as the scan passes it.
  if (moves.read !== undefined && moves.read < 1) for (const { path, repo } of marksAfter(tape, t)) {
    const file = filesIn(repo).get(path);
    if (file) file.found = true;
  }
  if (wrote >= 0) moves.note = clamp((t - wrote) / NOTE) + (takes > wrote ? clamp((t - takes) / NOTE) : 0);
  if (packing >= 0) moves.taken = t - packing;
  if (gone >= 0) moves.left = t - gone;
  const real = realAt(tape, t) - (record.events[0]?.at ?? 0);
  const whole = Math.max((record.events[record.events.length - 1]?.at ?? 0) - (record.events[0]?.at ?? 0), 1);
  return {
    id: record.id, source: record.source, ref: record.ref, title: record.title, type, repo: record.repo, project: record.project, kind: record.kind,
    state, why, doing: null, at: from + (to - from) * ease(0, SLIDE, t - moved), packed: packing < 0 ? 0 : ease(0, PACK, t - packing), sent: softly(t), agents: [...agents.values()],
    members, rounds,
    requests: says.requests ? requests : null, memory: says.memory ? memory : null, checks: says.checks ? [...checks.values()] : null,
    asked: clamp(t / WRITES), coming: started >= 0 ? ease(0, ARRIVE, t - started) : 0, going: gone >= 0 ? clamp((t - gone) / (LEAVE * followsFor(tape.drafts.size))) : 0,
    cost: record.cost === null ? null : record.cost * clamp(real / whole), seconds: real, moves, ...(record.url ? { url: record.url } : {}), ...(record.real ? { real: true } : {}),
  };
}

/** The parts of the tape's bar: who had the run, from when to when. */
export interface Part {
  who: Role | "agentd" | "waits" | "none";
  from: number;
  to: number;
}
export function partsOf(tape: Tape): Part[] {
  const parts: Part[] = [];
  const put = (who: Part["who"], p: number): void => {
    const last = parts[parts.length - 1];
    if (last?.who === who) return;
    if (last) last.to = p;
    parts.push({ who, from: p, to: tape.length });
  };
  put("none", 0);
  tape.record.events.forEach((event, n) => {
    const p = tape.plays[n] as number;
    if (event.stage === "agent" && event.state === "active") put(event.role, p);
    else if (event.stage === "step" || event.stage === "delivery") put(tape.record.kind === "question" ? "none" : "agentd", p);
    else if (event.stage === "build_waiting") put("waits", p);
    else if (event.stage === "blocked" || event.stage === "cancelled" || event.stage === "run_finished") put("none", p);
  });
  return parts.filter((part) => part.to - part.from > 0.01);
}
