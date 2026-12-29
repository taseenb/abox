/**
 * The control socket: the control API for root (`abox-control.socket`, handed as `control`), which the `task.*` ops
 * call for the CLI and the web. `POST /control` reads and checks a request and hands it to the loop (`ControlInbox`).
 * Only the loop carries it out (`passControl`): between its ticks, at a tick's start and beside a run's step, as it
 * passes a pushed page (`pump.ts`), so one thread or slot is never claimed twice. The answer waits for the loop up to
 * `ANSWER_WAIT_MS`; past that it says the request is queued, and the request still runs. `GET /tasks` and `GET
 * /tasks/KEY` answer from memory; `GET /tasks/KEY/handoffs[/N]` read the handoff store and `GET /tasks/KEY/decisions`
 * the decision log, never through the loop. The server never marks the watchdog. With no socket handed nothing is
 * served; `ABOX_CONTROL_SOCKET` names a path to listen on instead (the tests). `skip`, the box's verb (no task), drops
 * every source's cursor: on standby, while agentd waits and at the tick, never beside a step (a source's pass may be in
 * flight then: it waits for the tick, as a retry does).
 */
import { createServer, type Server } from "node:http";

import { listen } from "../../../contracts/lib/listen.js";
import { jsonObject, readBody, send, type Json } from "../../../contracts/lib/serve.js";
import type { ActiveRun, DaemonState } from "../state.js";
import { verbsOf, type MessageMeaning, type TaskVerb } from "../task.js";
import { errorMessage } from "../util.js";
import { WAITS_FOR } from "./bound.js";
import { controlBox, type ControlAnswer, type ControlRequest, type SkipAnswer, type SkipRequest, type TaskView } from "./control.js";
import { skipSources } from "./cursor.js";
import type { Deps } from "./deps.js";
import { rotationOf } from "./handoffpoint.js";
import { oweAsks } from "./polling.js";
import { countHandoffs, listHandoffs, readHandoff } from "./handoffs.js";
import { tasksOf } from "./runstate.js";
import { RunStore } from "./runstore.js";
import { decisionsViewOf, extrasOf, type DecisionsView, type TaskExtras } from "./taskextras.js";
import { refOfKey } from "./threads.js";

/** The handed socket's name (the socket unit's FileDescriptorName=). */
const CONTROL_FD = "control";
const ANSWER_WAIT_MS = 10_000;
const CONTROL_BODY_MAX = 16 * 1024;
export const PAUSED_WHY = "The box is on standby. Run `sudo abox standby off` first.";
/** A queued request is held in memory only: a restart drops it, and the answer says so. */
export const BUSY_WHY = "agentd is busy. It acts on this at its next tick, unless it restarts first.";
const WAITING_WHY = `agentd waits for ${WAITS_FOR}, as no repo host is found. It acts on this when one is.`;
const RUN_ID = /^\d{17}-[0-9a-f]{8}$/;
const VERBS: readonly string[] = ["stop", "retry", "steer", "status", "pause", "resume", "go", "skip"];
/** The verbs that take a text: a retry's and a resume's direction, a steer's text. */
const WITH_TEXT: readonly string[] = ["retry", "steer", "resume"];
/** The verbs agentd takes beside a run's step, and on standby (a `skip` is taken first, before these are read). */
const BESIDE_STEP: readonly string[] = ["stop", "status"];

/** A request the socket takes: a task's, or the box's `skip`; a queued `skip` names no task. */
type SocketRequest = ControlRequest | SkipRequest;
type SocketAnswer = ControlAnswer | SkipAnswer | { answer: "queued"; why: string };

/**
 * A task as `GET /tasks` shows it: the control API's view, its cost (its live run's added), runs, steers, kept work,
 * and the verbs its state allows (`message`: what a plain message does), so a page offers only those.
 */
interface TaskDetail extends TaskView, TaskExtras {
  since?: string;
  verbs: readonly TaskVerb[];
  message?: MessageMeaning;
  cost_usd: number;
  runs: string[];
  steers: number;
  kept?: Array<{ repo: string; branch: string; base: string }>;
}

interface Held {
  request: SocketRequest;
  reply: (answer: SocketAnswer) => void;
  /** The loop saw it: it no longer wakes a wait (one it keeps for a later pass, a retry beside a step). */
  seen: boolean;
  replied: boolean;
  /** When the server read it (ms since the epoch): a skip's moment, the admin's, not the loop's pass. */
  at: number;
}

function wake(): { promise: Promise<"control">; fire: () => void } {
  let fire = (): void => {};
  const promise = new Promise<"control">((resolve) => {
    fire = () => resolve("control");
  });
  return { promise, fire };
}

/** The requests the server read and the loop has not answered yet. */
export class ControlInbox {
  readonly held: Held[] = [];
  private woken = wake();

  private readonly now: () => number;

  constructor(now: () => number = Date.now) {
    this.now = now;
  }

  /** The server's side: held for the loop; the loop's first answer (a queued one too). */
  hand(request: ControlRequest): Promise<ControlAnswer>;
  hand(request: SocketRequest): Promise<SocketAnswer>;
  hand(request: SocketRequest): Promise<SocketAnswer> {
    return new Promise<SocketAnswer>((resolve) => {
      const held: Held = { request, seen: false, replied: false, at: this.now(), reply: (answer) => {
        if (held.replied) return;
        held.replied = true;
        resolve(answer);
      } };
      this.held.push(held);
      const fired = this.woken;
      this.woken = wake();
      fired.fire();
    });
  }

  /** A request the loop has not seen yet: its waits race this. */
  arrived(): Promise<"control"> {
    return this.held.some((held) => !held.seen) ? Promise.resolve("control") : this.woken.promise;
  }

  /** A paused agentd's start: whether a request it takes waits (a stop, a status, a skip), the others refused. */
  takenWhilePaused(view: (request: ControlRequest) => TaskView): boolean {
    for (const held of [...this.held]) {
      if (held.request.verb === "skip" || BESIDE_STEP.includes(held.request.verb)) continue;
      this.drop(held);
      held.reply({ answer: "refused", why: PAUSED_WHY, task: view(held.request) });
    }
    return this.held.length > 0;
  }

  drop(held: Held): void {
    const at = this.held.indexOf(held);
    if (at >= 0) this.held.splice(at, 1);
  }
}

/** A request's bare view: what it names, before agentd reads its task. */
export function namedView(request: ControlRequest): TaskView {
  if ("run" in request.task) return { key: "", source: "", thread: "", repo: "", state: "idle", run_id: request.task.run };
  return { key: `${request.task.source}:${request.task.thread}`, ...request.task, repo: "", state: "idle" };
}

/**
 * The loop's pass (only the loop calls it). `all`: each request carried out; `step`: beside a run's step, stops and
 * status only, the others wait for the tick; `paused`: stops, status and skips, the others refused; `waiting`: no repo
 * host, a skip carried out, the others answered queued and kept. A request answered `null` (nothing yet) or queued is
 * kept and passed again.
 */
export async function passControl(d: Deps, scope: "all" | "step" | "paused" | "waiting"): Promise<void> {
  for (const held of [...d.control.held]) {
    held.seen = true;
    const { request } = held;
    if (request.verb === "skip") {
      if (scope === "step") continue;
      d.control.drop(held);
      held.reply(skipBacklog(d, held.at));
      continue;
    }
    if (scope === "waiting") {
      held.reply({ answer: "queued", why: WAITING_WHY, task: namedView(request) });
      continue;
    }
    if (scope !== "all" && !BESIDE_STEP.includes(request.verb)) {
      if (scope === "step") continue;
      d.control.drop(held);
      held.reply({ answer: "refused", why: PAUSED_WHY, task: namedView(request) });
      continue;
    }
    let answer: ControlAnswer | null;
    try {
      answer = await controlBox(d, request);
    } catch (error) {
      d.control.drop(held);
      d.log({ level: "warn", msg: "a control request failed", verb: request.verb, error: errorMessage(error) });
      held.reply({ answer: "refused", why: "agentd could not act on this. Its log says why.", task: namedView(request) });
      continue;
    }
    if (answer === null) continue;
    // a steer's queued answer is final (kept for the task's next session); a retry's waits for its admission
    if (answer.answer !== "queued" || request.verb === "steer") d.control.drop(held);
    held.reply(answer);
  }
}

/**
 * `skip`: every source's cursor dropped and saved, each logged with its last acknowledgement's time. Each is owed an
 * ask at once (the tick's, or the next's: on standby, the first after it), so it reads from the skip's moment; one its
 * floor or a back-off holds says from when. That moment is when the request came, never later than now: a pass that
 * takes it later (a tick in flight) reads from the admin's command, not from itself.
 */
function skipBacklog(d: Deps, asked: number): SkipAnswer {
  const dropped = skipSources(d.state.data, new Date(Math.min(asked, d.now())).toISOString());
  d.state.save();
  const held = oweAsks(d, dropped.map(({ source }) => source));
  const skipped = dropped.map((entry) => {
    const from = held.get(entry.source);
    return from === undefined ? entry : { ...entry, from: new Date(from).toISOString() };
  });
  for (const { source, at, from } of skipped) {
    d.log({ level: "info", msg: "skipped the backlog", source, ...(at !== undefined ? { at } : {}), ...(from !== undefined ? { from } : {}) });
  }
  return { answer: "done", skipped };
}

/** A request's body as the control API's request, or why not (strict keys). */
export function parseControl(body: Json | null): SocketRequest | string {
  if (body === null) return "The body is not a JSON object.";
  const unknown = Object.keys(body).filter((key) => !["verb", "task", "via", "text", "options"].includes(key));
  if (unknown.length > 0) return `Unknown fields: ${unknown.join(", ")}.`;
  const { verb, task, via, text, options } = body;
  if (typeof verb !== "string" || !VERBS.includes(verb)) return `The verb must be one of ${VERBS.join(", ")}.`;
  if (via !== "cli" && via !== "web") return "The via must be cli or web.";
  if (verb === "skip") return task === undefined && text === undefined && options === undefined ? { verb, by: { via } } : "A skip takes no task, text or options.";
  if (text !== undefined && (typeof text !== "string" || text.trim() === "" || !WITH_TEXT.includes(verb))) {
    return "Only a retry, a steer or a resume takes a text, and it must not be empty.";
  }
  if (verb === "steer" && text === undefined) return "A steer needs its text.";
  const opts = optionsOf(verb, options);
  if (typeof opts === "string") return opts;
  const t = task !== null && typeof task === "object" && !Array.isArray(task) ? (task as Record<string, unknown>) : null;
  const keys = t ? Object.keys(t).sort().join(",") : "";
  let named: ControlRequest["task"];
  if (t && keys === "run" && typeof t.run === "string" && RUN_ID.test(t.run)) named = { run: t.run };
  else if (t && keys === "source,thread" && typeof t.source === "string" && t.source !== "" && typeof t.thread === "string" && t.thread !== "") {
    named = { source: t.source, thread: t.thread };
  } else return "The task must be {source, thread} or {run} with a run id.";
  return { verb: verb as ControlRequest["verb"], task: named, by: { via }, ...(typeof text === "string" ? { text } : {}),
    ...(opts !== null ? { options: opts } : {}) };
}

/**
 * A request's `options`, else none; or why not: a resume's `budget` (whole USD, 1 to 100); a `go`'s `budget` (1 to
 * 500), `gates` (`phase`) and `change` (a held change's id), each optional.
 */
function optionsOf(verb: string, options: unknown): NonNullable<ControlRequest["options"]> | null | string {
  if (options === undefined) return null;
  const o = options !== null && typeof options === "object" && !Array.isArray(options) ? (options as Record<string, unknown>) : null;
  if (verb === "go") {
    if (o === null || Object.keys(o).some((key) => key !== "budget" && key !== "gates" && key !== "change")) return "A go takes options: {budget, gates, change}.";
    const { budget, gates, change } = o;
    if (budget !== undefined && (typeof budget !== "number" || !Number.isInteger(budget) || budget < 1 || budget > 500)) return "A go's budget is a whole number of dollars from 1 to 500.";
    if (gates !== undefined && gates !== "phase") return "A go's gates is phase.";
    if (change !== undefined && (typeof change !== "string" || !/^[0-9a-f]{10}$/.test(change))) return "A go's change is the id that the task shows.";
    return { ...(typeof budget === "number" ? { budget } : {}), ...(gates === "phase" ? { gates } : {}), ...(typeof change === "string" ? { change } : {}) };
  }
  if (verb !== "resume" || o === null || Object.keys(o).join(",") !== "budget") return "Only a resume and a go take options: a resume's {budget}, a go's {budget, gates, change}.";
  const { budget } = o;
  if (typeof budget !== "number" || !Number.isInteger(budget) || budget < 1 || budget > 100) return "A resume's budget is a whole number of dollars from 1 to 100.";
  return { budget };
}

/**
 * What `GET /tasks` reads: the state file's at agentd's start, the daemon's own once it runs (`viewsOf`); `stateDir`:
 * agentd's state folder, where the handoffs are.
 */
interface TaskViews {
  tasks(): TaskDetail[];
  task(key: string): TaskDetail | null;
  /** The task's decision log: null when it has none (or no record). */
  decisions(key: string): DecisionsView | null;
  stateDir: string;
}

/** The states whose view shows the budget: an ended run's cost is in `cost_usd`, not carried there. */
const BUDGET_SHOWN: ReadonlySet<string> = new Set(["working", "queued", "paused", "waiting"]);

/**
 * Each record's detail (`key` given: that record's, in any state; else those `tasksOf` shows), with the lead's session,
 * the budget (its live run's cost added; `BUDGET_SHOWN`), the pause and the handoffs kept.
 */

function detailsOf(state: Pick<DaemonState, "threads" | "mentions">, runs: readonly ActiveRun[], stateDir: string, key?: string): TaskDetail[] {
  const entries = key === undefined ? Object.entries(state.threads) : Object.hasOwn(state.threads, key) ? [[key, state.threads[key]!] as const] : [];
  const details: TaskDetail[] = [];
  for (const [at, record] of entries) {
    const shown = tasksOf({ threads: { [at]: record } }, runs, "")[0];
    if (!shown && key === undefined) continue;
    const { source, thread } = refOfKey(at);
    const run = runs.find((entry) => entry.source === source && entry.thread === thread);
    // the plan's numbers (`tasksOf`) give way to its detail (`extrasOf`)
    const { since, plan: _numbers, ...task } = shown ?? { source, thread, repo: record.repo ?? "", state: record.state, since: "", plan: undefined };
    const queued = state.mentions.pending.findIndex((entry) => entry.source === source && entry.thread === thread);
    const rotation = run ? rotationOf(run) : null;
    const handoffs = countHandoffs({ paths: { stateDir } }, { source, thread });
    details.push({
      key: at,
      ...task,
      ...(rotation ? { session: { n: rotation.n, tokens: rotation.tokens ?? 0, point: rotation.point } } : {}),
      ...(record.budget && BUDGET_SHOWN.has(task.state) ? { budget: { limit_usd: record.budget.limit_usd, spent_usd: record.budget.spent_usd + (run?.cost_usd ?? 0) } } : {}),
      ...(record.state === "paused" && record.paused ? { paused: { ...record.paused } } : {}),
      ...(handoffs > 0 ? { handoffs } : {}),
      ...(since ? { since } : {}),
      ...verbsOf(task.state, task.on),
      ...(queued >= 0 ? { position: queued + 1 } : {}),
      cost_usd: (record.cost_usd ?? 0) + (run?.cost_usd ?? 0),
      runs: [...(record.runs ?? []), ...(run && !(record.runs ?? []).includes(run.run_id) ? [run.run_id] : [])].slice(-20),
      steers: record.steers?.length ?? 0,
      ...(record.kept ? { kept: record.kept } : {}),
      ...extrasOf(record),
    });
  }
  return details;
}

export function viewsOf(read: () => { state: Pick<DaemonState, "threads" | "mentions">; runs: readonly ActiveRun[] }, stateDir: string): TaskViews {
  return {
    stateDir,
    tasks: () => {
      const { state, runs } = read();
      return detailsOf(state, runs, stateDir);
    },
    task: (key) => {
      const { state, runs } = read();
      return detailsOf(state, runs, stateDir, key)[0] ?? null;
    },
    decisions: (key) => decisionsViewOf(stateDir, key, read().state.threads),
  };
}

/** The state file's views (agentd's start): none when it cannot be read. */
export function startViews(load: () => DaemonState, stateDir: string): TaskViews {
  return viewsOf(() => {
    try {
      const data = load();
      return { state: data, runs: new RunStore({ data, save: () => undefined }).list() };
    } catch {
      return { state: { threads: {}, mentions: { pending: [] } as unknown as DaemonState["mentions"] }, runs: [] };
    }
  }, stateDir);
}

export interface ControlServer {
  inbox: ControlInbox;
  /** Swapped for the daemon's own at its run. */
  views: TaskViews;
  close(): Promise<void>;
}

/** Served from agentd's start, before it waits (paused, for a harness, for the repo host); null when not served. */
export async function serveControl(
  views: TaskViews,
  log: Deps["log"],
  env: NodeJS.ProcessEnv,
  waitMs: number = ANSWER_WAIT_MS,
): Promise<ControlServer | null> {
  const handed = env.LISTEN_PID === String(process.pid) && (env.LISTEN_FDNAMES ?? "").split(":").includes(CONTROL_FD);
  const path = env.ABOX_CONTROL_SOCKET ?? "";
  if (!handed && path === "") return null;
  const inbox = new ControlInbox();
  const served: ControlServer = { inbox, views, close: async () => {} };
  const server: Server = createServer((req, res) => {
    answer(req.method ?? "", req.url ?? "/", served, waitMs, () => readBody(req, CONTROL_BODY_MAX))
      .then(({ status, body }) => send(res, status, body))
      .catch((error: unknown) => send(res, 500, { error: errorMessage(error) }));
  });
  try {
    const listening = await listen(server, CONTROL_FD, path);
    log({ level: "info", msg: "the control API served", at: listening.at });
    served.close = () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections();
        server.close(() => {
          listening.release();
          resolve();
        });
      });
    return served;
  } catch (error) {
    log({ level: "warn", msg: "the control API is not served", error: errorMessage(error) });
    return null;
  }
}

async function answer(
  method: string,
  url: string,
  served: ControlServer,
  waitMs: number,
  body: () => Promise<string | null>,
): Promise<{ status: number; body: unknown }> {
  const path = new URL(url, "http://control").pathname;
  if (method === "GET" && path === "/tasks") return { status: 200, body: { tasks: served.views.tasks() } };
  if (method === "GET" && path.startsWith("/tasks/")) return readTask(path.slice("/tasks/".length).split("/"), served.views);
  if (method === "POST" && path === "/control") {
    const text = await body();
    if (text === null) return { status: 400, body: { error: `The body is larger than ${CONTROL_BODY_MAX} bytes.` } };
    const request = parseControl(jsonObject(text));
    if (typeof request === "string") return { status: 400, body: { error: request } };
    let timer: NodeJS.Timeout | undefined;
    const busy = new Promise<SocketAnswer>((resolve) => {
      const queued = { answer: "queued" as const, why: BUSY_WHY };
      timer = setTimeout(() => resolve(request.verb === "skip" ? queued : { ...queued, task: busyView(served, request) }), waitMs);
    });
    const answered = await Promise.race([served.inbox.hand(request), busy]);
    clearTimeout(timer);
    return { status: 200, body: answered };
  }
  return { status: 404, body: { error: "not found" } };
}

/** `GET /tasks/KEY`, `GET /tasks/KEY/handoffs` (the list), `GET /tasks/KEY/handoffs/N` (one) and `GET /tasks/KEY/decisions`. */
function readTask(parts: string[], views: TaskViews): { status: number; body: unknown } {
  const [encoded = "", sub, n, ...more] = parts;
  if ((sub !== undefined && sub !== "handoffs" && sub !== "decisions") || more.length > 0 || (sub === "decisions" && n !== undefined)) return { status: 404, body: { error: "not found" } };
  let key: string;
  try {
    key = decodeURIComponent(encoded);
  } catch {
    return { status: 400, body: { error: "The task's key is not well encoded." } };
  }
  const task = views.task(key);
  if (!task) return { status: 404, body: { error: "no such task" } };
  if (sub === undefined) return { status: 200, body: task };
  if (sub === "decisions") {
    const log = views.decisions(key);
    return log ? { status: 200, body: log } : { status: 404, body: { error: "The task has no decisions." } };
  }
  const at = { source: task.source, thread: task.thread };
  const d = { paths: { stateDir: views.stateDir } };
  if (n === undefined) return { status: 200, body: { handoffs: listHandoffs(d, at) } };
  if (!/^[1-9]\d{0,5}$/.test(n)) return { status: 400, body: { error: "A handoff's number is a whole number from 1." } };
  const stored = readHandoff(d, at, Number(n));
  return stored ? { status: 200, body: { handoff: { n: Number(n), ...stored } } } : { status: 404, body: { error: `The task has no handoff ${n}.` } };
}

/** The task a queued answer names: the thread's, or the one whose run it is (from memory). */
function busyView(served: ControlServer, request: ControlRequest): TaskView {
  const named = namedView(request);
  const run = "run" in request.task ? request.task.run : undefined;
  const found = run === undefined ? served.views.task(named.key) : served.views.tasks().find((task) => task.run_id === run || task.runs.includes(run));
  const fallback: TaskDetail = { ...named, verbs: [], cost_usd: 0, runs: [], steers: 0 };
  const { since: _since, verbs: _verbs, message: _message, cost_usd: _cost, runs: _runs, steers: _steers, kept: _kept, ...view } = found ?? fallback;
  return view;
}
