import { type DetailFacts, glideWorld, liveBox, type LiveFacts, type LiveRunFacts, recordOf, type TrailFacts } from "@brand/atlas/adapt.ts";
import type { AngleName } from "@brand/atlas/camera.ts";
import type { Box, World } from "@brand/atlas/data.ts";
import { mount, type Options } from "@brand/atlas/player.ts";
import { type Event, type Part, partsOf, realAt, runAt, type Tape, tapeOf } from "@brand/atlas/tape.ts";

/** The brand's player on what this box says: a chunk of its own, which `lanes.tsx` loads when a page has a figure. */

/** An answer of the box: its runs in flight, and the tool calls that are known of them. */
export interface LiveShown {
  runs: readonly LiveRunFacts[];
  calls: readonly TrailFacts[];
  /** What waits for its turn, the next one first. */
  queue?: LiveFacts["queue"];
  requests?: LiveFacts["requests"];
  sessions?: LiveFacts["sessions"];
}
/** The record of a run that ended, and what the box still has of it: its tool calls, and the text of its change. */
export interface RecordShown {
  detail: DetailFacts;
  calls?: readonly TrailFacts[];
  diff?: string;
}
/** A record as its bar shows it. `at`, `from`, `to`: the figure's seconds, which fold a long wait. `seconds`: the run's own. */
export interface Replay {
  length: number;
  seconds: number;
  parts: readonly (Part & { seconds: number })[];
  events: readonly { at: number; seconds: number; event: Event }[];
}

export interface Figure {
  shows: LiveShown | RecordShown;
  /** The box's name on this computer. */
  box: string;
  standby: boolean;
  memory: boolean;
  /** The run that is looked at, near by; null: the whole box. */
  run: string | null;
  angle?: AngleName | undefined;
  /** No words at all, for a picture beside an error. */
  silent?: boolean;
  /** The status, in its corner; false hides it. */
  status?: boolean;
  /** The data is invented, and the figure says so. */
  example?: boolean;
  motion: boolean;
  onRun?: ((id: string) => void) | undefined;
  /** A record's bar, each time the record is another. */
  onReplay?: ((replay: Replay) => void) | undefined;
}

/** Where a replay is: the figure's seconds, and the run's own. */
export type Moment = (at: number, seconds: number) => void;

export interface AtlasPlayer {
  set(figure: Figure): void;
  /** Plays the record, from its start where it is at its end; or holds it. */
  run(on: boolean): void;
  /** Goes to a moment of the record, and holds it there. */
  seek(at: number): void;
  /** Says each picture of a replay to one listener; null: to nobody. */
  listen(heard: Moment | null): void;
  destroy(): void;
}

const NONE: readonly TrailFacts[] = [];
/** Seconds from an answer until all that is new in it is there (`glide` in brand/atlas/adapt.ts). */
const SETTLES = 3.4;

function boxOf({ shows, box, standby, memory }: Figure, now: number, tape: Tape | null, at: number): Box {
  const live = "runs" in shows ? { ...shows, records: shows.calls } : { runs: [], records: shows.calls ?? NONE };
  const made = liveBox({ name: box, place: null }, live, now, { memory, state: standby ? "standby" : "on" });
  return "runs" in shows ? made : { ...made, runs: tape ? [runAt(tape, at)] : [] };
}
/** Nobody says where a repository's work lands: it is where its tasks come from. */
const worldOf = (figure: Figure, now: number, tape: Tape | null, at = tape?.length ?? 0): World => {
  const box = boxOf(figure, now, tape, at);
  const host = box.runs[0]?.source;
  return { client: "", ...(host ? { host } : {}), boxes: [box], ...(figure.example ? { example: true } : {}) };
};

const tapeIn = ({ shows }: Figure): Tape | null => ("runs" in shows ? null : tapeOf(recordOf(shows.detail, shows.calls, shows.diff)));
const replayOf = (tape: Tape): Replay => ({
  length: tape.length,
  seconds: realAt(tape, tape.length) - realAt(tape, 0),
  parts: partsOf(tape).map((part) => ({ ...part, seconds: Math.max(realAt(tape, part.to) - realAt(tape, part.from), 0) })),
  events: tape.record.events.map((event, n) => ({ at: tape.plays[n] as number, seconds: event.at - realAt(tape, 0), event })),
});

const sameData = (a: Figure, b: Figure): boolean => a.shows === b.shows && a.box === b.box && a.standby === b.standby && a.memory === b.memory;

export function play(host: HTMLElement, first: Figure, now: () => number = Date.now): AtlasPlayer {
  let figure = first;
  let clock = 0;
  let tape = tapeIn(first);
  /** An open session's time is in minutes, and no answer comes for one more. */
  const minuteOf = ({ shows }: Figure): number => ("runs" in shows && shows.sessions?.length ? Math.floor(now() / 60_000) : 0);
  let minute = minuteOf(first);
  let [was, world, came]: [World | null, World, number] = [null, worldOf(first, now(), tape), -SETTLES];
  /** The clock at the start of the record. Null: nobody played it yet, and it is a still of its end. */
  let start: number | null = null;
  let going = false;
  /** The moment it is held at, while it does not go on. */
  let held = 0;
  let heard: Moment | null = null;
  const moment = (): number => (going ? Math.min(Math.max(clock - (start ?? 0), 0), tape?.length ?? 0) : held);
  const drawn = (): World => (tape && start !== null ? worldOf(figure, 0, tape, moment()) : glideWorld(was, world, clock - came));
  /** An agent or agentd at work moves; a wait, a record and an idle box are still, and cost nothing. */
  const moves = (): boolean => going || figure.motion && start === null && (clock - came < SETTLES || ("runs" in figure.shows && world.boxes.some((box) => box.runs.some((run) => run.state === "working"))));
  let plays = moves();
  const options = (): Omit<Options, "world" | "still" | "focus"> => {
    plays = moves();
    return {
      angle: figure.angle,
      status: figure.status ?? true,
      labels: figure.silent ? "none" : "few",
      speed: plays ? 1 : 0,
      onOpen: (what) => what.startsWith("run:") && figure.onRun?.(what.slice(4)),
    };
  };
  const focusOf = ({ box, run }: Figure) => ({ box, run });
  const player = mount(host, {
    world: (at) => {
      clock = at;
      return drawn();
    },
    still: 0,
    focus: focusOf(first),
    ...options(),
    onClock: () => {
      if (tape && start !== null) {
        if (moment() >= tape.length) [going, held] = [false, tape.length];
        heard?.(moment(), realAt(tape, moment()) - realAt(tape, 0));
      }
      if (!plays || moves()) return;
      plays = false;
      queueMicrotask(() => player.set({ speed: 0 }));
    },
  });
  if (tape) first.onReplay?.(replayOf(tape));
  const seek = (at: number): void => {
    if (!tape) return;
    held = Math.min(Math.max(at, 0), tape.length);
    start = clock - held;
    player.set(options());
    player.seek(clock);
  };
  return {
    run(on) {
      if (!tape) return;
      const now = start === null ? tape.length : moment();
      going = on;
      seek(on && now >= tape.length ? 0 : now);
    },
    seek(at) {
      going = false;
      seek(at);
    },
    listen(next) {
      heard = next;
    },
    set(next) {
      const time = minuteOf(next);
      if (!sameData(figure, next) || time !== minute) {
        minute = time;
        was = figure.box === next.box ? drawn() : null;
        tape = tapeIn(next);
        [start, going] = [null, false];
        world = worldOf(next, now(), tape);
        if (tape) next.onReplay?.(replayOf(tape));
        came = clock;
      }
      // with no movement asked for, the figure is at once as the box says: the clock stands still then
      if (!next.motion) came = Math.min(came, clock - SETTLES);
      figure = next;
      player.set(options());
      player.go(focusOf(next));
    },
    destroy: () => player.destroy(),
  };
}
