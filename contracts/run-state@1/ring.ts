// run-state@1's moments, kept and answered alike by every provider (agentd's own server and fake.ts): a ring of the
// newest EVENTS_KEPT, each with its seq, and the answers of the contract's operations. No dependency.
import { EVENTS_KEPT, EVENTS_MAX, type EventsAnswer, type HealthAnswer, type Moment, type RunInFlight, type RunsAnswer, type Task, type TasksAnswer } from "./types.ts";

/** A moment before its seq: the ring numbers it. */
export type NewMoment = Omit<Moment, "seq">;

export class MomentRing {
  readonly epoch: string;
  private readonly keep: number;
  private kept: Moment[] = [];
  private seq = 0;

  constructor(epoch: string, keep: number = EVENTS_KEPT) {
    this.epoch = epoch;
    this.keep = keep;
  }

  /** Keeps the moment with the next seq (the oldest dropped past the ring's size) and returns it. */
  add(moment: NewMoment): Moment {
    this.seq += 1;
    const kept: Moment = { seq: this.seq, ...moment };
    this.kept.push(kept);
    if (this.kept.length > this.keep) this.kept.shift();
    return kept;
  }

  /** The events answer for `after` (a cursor past the newest is another epoch's: read as 0). */
  events(after: number): EventsAnswer {
    const from = after > this.seq ? 0 : after;
    const events = this.kept.filter((m) => m.seq > from).slice(0, EVENTS_MAX);
    const oldest = this.kept[0]?.seq ?? this.seq + 1;
    return { epoch: this.epoch, events, next: events.at(-1)?.seq ?? from, gap: oldest > from + 1 };
  }
}

export function healthAnswer(epoch: string): HealthAnswer {
  return { status: "ok", epoch };
}

export function runsAnswer(epoch: string, runs: RunInFlight[]): RunsAnswer {
  return { epoch, runs: [...runs].sort((a, b) => a.started_at.localeCompare(b.started_at) || a.run_id.localeCompare(b.run_id)) };
}

export function tasksAnswer(epoch: string, tasks: Task[]): TasksAnswer {
  const key = (task: Task): string => `${task.source}:${task.thread}`;
  return { epoch, tasks: [...tasks].sort((a, b) => a.since.localeCompare(b.since) || key(a).localeCompare(key(b))) };
}

/** What a provider answers from: its moments' ring, the runs in flight, the tasks. */
export interface Facts {
  ring: MomentRing;
  runs: () => RunInFlight[];
  tasks: () => Task[];
}

/** `after` from a query's value: no value is 0; anything but a whole number from 0 up is null (refused). */
export function afterOf(value: string | null): number | null {
  if (value === null || value === "") return 0;
  if (!/^[0-9]{1,15}$/.test(value)) return null;
  return Number(value);
}

/**
 * The answer to a request: its method and its target as the request line gave it. A target that is no URL is a 400 and
 * a route that is no operation of run-state@1 a 404: a request never throws (a consumer's bad line never stops the
 * provider).
 */
export function answerOf(
  method: string,
  target: string,
  facts: Facts,
): { status: number; body: unknown } {
  let url: URL;
  try {
    url = new URL(target, "http://run-state");
  } catch {
    return { status: 400, body: { error: "the request's target is not a path" } };
  }
  return routeOf(method, url, facts) ?? { status: 404, body: { error: `${method} ${url.pathname} is not an operation of run-state@1` } };
}

function routeOf(
  method: string,
  url: URL,
  facts: Facts,
): { status: number; body: unknown } | null {
  if (method !== "GET") return null;
  switch (url.pathname) {
    case "/health":
      return { status: 200, body: healthAnswer(facts.ring.epoch) };
    case "/runs":
      return { status: 200, body: runsAnswer(facts.ring.epoch, facts.runs()) };
    case "/tasks":
      return { status: 200, body: tasksAnswer(facts.ring.epoch, facts.tasks()) };
    case "/events": {
      const after = afterOf(url.searchParams.get("after"));
      if (after === null) return { status: 400, body: { error: "after is a whole number from 0 up (the next of the last answer)" } };
      return { status: 200, body: facts.ring.events(after) };
    }
    default:
      return null;
  }
}
