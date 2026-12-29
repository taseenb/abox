// A lane: the place of one run, from the door it comes in by to the secrets proxy it leaves through. Its state is a shape before it
// is a colour:
//   working    the lane is lit from the door to its code, and an agent stands over the code
//   waiting    the code is dim, its station is framed, and the ring of a wait is tied to it
//   blocked    a plane is shut across the lane, where agentd stopped it; a cross is tied to it
//   cancelled  only the outline of the code is left
//   done       the lane is dark again, and what it made stands outside
import type { Box, Run, State, Unit } from "../data.ts";
import { aheadOf, changesOf, headOf, NAMES, ROLES, STATION_OF, STATIONS } from "../data.ts";
import { clamp, ease } from "../math.ts";
import { amid, comes, goes, LANDS, LONG_AGO } from "../motion.ts";
import { type Drawing, type Point, Road, type Tone, toneOf } from "../draw.ts";
import { agent, thereOf } from "./agent.ts";
import { code, type CodeLook, HOVER, plotsOf, raisedOf, scanAt, TOP } from "./code.ts";
import { memberRows, runRows } from "../status.ts";
import { through } from "./host.ts";
import { recall } from "./memory.ts";
import { papers } from "./papers.ts";
import { parcel } from "./parcel.ts";
import { ask, HIGH } from "./proxy.ts";
import { CELL, CHANGE, DOOR, GATE, GROUND, HULL, ICON, PAD, PLACE, PORT, SCAN, STATION, stationX, EDGE } from "./sizes.ts";

/** What lights a station: how much, and in what colour. */
interface Pad {
  tone: Tone;
  much: number;
}
/** The floor of a lane, lit from `from` to `to`; `been`: the station that its code is at; `takes`: how much agentd is at work in its place. */
export function floor(d: Drawing, from = DOOR, to = DOOR, pads: readonly Pad[] = [], been = 0, takes = 0): void {
  for (const side of [-1.5 * CELL, 1.5 * CELL]) {
    d.line([[DOOR, 0, side], [EDGE, 0, side]], "ink", 0.1, { floor: true });
    if (to > from) d.line([[from, 0, side], [to, 0, side]], "ink", 0.26 * ease(0, 1, to - from), { floor: true });
  }
  const awake = ease(0, 3, to - from);
  for (let s = 0; s < STATIONS; s++) {
    const x = stationX(s);
    const { tone, much } = pads[s] ?? { tone: "ink", much: 0 };
    const passed = awake * ease(s, s + 0.5, been) * (from > DOOR ? ease(from - STATION / 2, from + STATION / 2, x) : 1);
    const rest = 0.08 + 0.04 * awake + 0.12 * passed;
    d.wire([x, 0.02, 0], [PAD, 0, PAD], much > 0.02 ? tone : "ink", rest + (0.9 - rest) * much, { fill: 0.02 * passed + (tone === "ink" ? 0.05 : 0.17) * much });
  }
  d.wire([GATE, 0.02, 0], [PLACE - 0.1, 0, PLACE - 0.1], "ink", 0.09 + 0.13 * awake + 0.5 * takes, { fill: 0.08 * takes });
}

/** A run that cannot go on: a plane comes up across its lane, and a cross is tied to it. */
function shut(d: Drawing, at: Point, tone: Tone, much: number): void {
  d.wire([at[0], (HIGH * much) / 2, 0], [0, HIGH * much, 3 * CELL], tone, much, { fill: 0.4 });
  d.sign("cross", at, tone, { alpha: much });
}

/** agentd's steps, near by: a sign for each check, first to last, in a row under the place where it has the change. */
/** From one check to the next: a sign's width on a phone too. */
const BESIDE = 1.3 * CELL;
function checks(d: Drawing, run: Run): void {
  if (d.look.detail !== "near" || !run.checks?.length) return;
  const listed = run.checks.map(({ came }) => comes(came));
  const long = listed.reduce((sum, one) => sum + one, 0) - 1;
  const at = (n: number): Point => [GATE + (n - Math.max(long, 0) / 2) * BESIDE, 0, 1.5 * CELL + 1];
  d.line([[GATE, 0, PLACE / 2 - 0.05], [GATE, 0, at(0)[2]]], "ink", 0.6 * (listed[0] as number));
  d.line([at(0), at(Math.max(long, 0))], "ink", 0.6 * (listed[0] as number));
  run.checks.forEach((one, n) => {
    const tone: Tone = !d.look.states ? "ink" : one.state === "failed" ? "error" : one.state === "ok" ? "ok" : "ink";
    // The empty place, the ring in it while agentd is at it, then the result.
    const busy = one.state === "now" || one.began !== undefined ? comes(one.began ?? one.came, 0.3) : 0;
    const known = one.state === "ok" || one.state === "failed" ? comes(one.ended, 0.3) : 0;
    const put = (name: "wait" | "check" | "cross", alpha: number): void => { if (alpha > 0) d.sign(name, at(n), tone, { tied: false, small: true, alpha }); };
    d.wire(at(n), [0.3, 0, 0.3], "ink", 0.5 * (listed[n] as number) * (1 - Math.max(busy, known)), { dash: one.state === "skipped" });
    put("wait", busy * (1 - known));
    put(one.state === "failed" ? "cross" : "check", known);
    d.note(`check-${run.id}-${n}`, at(n), "near", 30 + n, one.name === "scan" ? "secret scan" : one.name, { next: "not yet", now: "agentd is at it", ok: "passed", failed: "failed", skipped: "left out" }[one.state], { r: 0.4 });
  });
}

/** How awake a run's code is in a state. */
const awakeOf = (state: State): number => (state === "done" ? 0 : state === "working" || state === "queued" ? 1 : 0.35);
/** Between two agents of a kind over one code. */
const APART = 1.3;
/** Over all that comes and goes in a lane: its agents, their signs and the sheet of a review. */
const CROWN = HOVER + 1;
/** Where the reviewer stays: at a corner of its scan. */
const CORNER = 1.75;

export interface LaneLook {
  box: Box;
  unit: Unit;
  /** From its trigger to this lane's door, and from past the secrets proxy to where its change lands. */
  into: Point[];
  out: Point[];
  /** Where the bay's memory is, from the lane; none where there is no Memory. */
  rack: number | null;
}

/** A run in its lane. */
export function lane(d: Drawing, run: Run, { box, unit, into, out, rack }: LaneLook): void {
  const { detail, states, beat } = d.look;
  const near = detail === "near";
  const cx = stationX(run.at);
  const live = run.state === "working";
  const lead = aheadOf(run);
  const { state: ago = LONG_AGO, from: before = run.state, here, approved, read, cleared = 0 } = run.moves ?? {};
  const turned = comes(ago, 0.6);
  const rest = 1 - ease(0, 0.7, cleared);
  // An active agent that waits for the one it started is not drawn: that one has the code.
  const shown = run.agents.map((one) => ({ one, there: one.state !== "active" || one.role === lead?.role ? thereOf(one) : 0 })).filter(({ there }) => there > 0);

  const way = new Road([...into, [DOOR, PORT, 0], [cx, PORT, 0]]);
  const door = way.at[way.at.length - 2] as number;
  const arrived = run.coming >= 1;
  const to = run.state === "queued" ? DOOR : arrived ? cx + (GATE - cx) * run.packed : DOOR + (cx - DOOR) * clamp((run.coming - door) / Math.max(1 - door, 0.01));
  // The light goes out behind what leaves.
  const dark = Math.max(ease(0, 0.9, run.going), run.state === "done" ? turned : 0, ease(0, 1, cleared));
  const pads = Array.from({ length: STATIONS }, (_none, s): Pad => {
    const [first] = shown.filter(({ one }) => STATION_OF[one.role] === s).sort((a, b) => b.there - a.there);
    return first ? { tone: toneOf(first.one.role), much: first.there } : { tone: "ink", much: 0 };
  });
  floor(d, DOOR + (to - DOOR) * dark, to, pads, run.at, ease(0.6, 1, run.packed) * (1 - ease(0, 0.6, Math.max(run.sent, run.going))) * rest);

  if (run.coming > 0 && (!arrived || (here ?? LONG_AGO) < 0.4)) {
    if (!arrived) way.tail(d, run.coming, 1, 0.9);
    const at = way.point(run.coming);
    d.mark("message", at, ICON.sent * through(at[0]), "ink", arrived ? goes(here, 0.4) : 1, { moves: true });
  }

  // One pass for each review. Where nobody says how long it takes, it goes up and down, and says no more than that it reads.
  const reviewer = shown.find(({ one }) => one.role === "reviewer");
  const passed = read ?? 0.5 - 0.5 * Math.cos(beat * 1.1 + 2);
  const scan = scanAt(passed);
  const scans = (reviewer?.there ?? 0) * (read === undefined ? 1 : amid(read, 0.15));
  const awake = awakeOf(run.state) + (awakeOf(before) - awakeOf(run.state)) * (1 - turned);
  const hollow = run.state === "cancelled" ? clamp(ago / 1.1) : 0;
  const look: CodeLook = {
    awake, packed: run.packed, hollow, scan, scans, approved, here, gone: hollow || cleared,
    gazes: shown.flatMap(({ one, there }) => [
      ...(one.file ? [{ ...one.file, tone: toneOf(one.role), much: there * ease(LANDS - 0.12, LANDS + 0.16, one.since) }] : []),
      ...(one.was && one.since < 1.6 ? [{ ...one.was, tone: toneOf(one.role), much: there * Math.exp(-one.since / 0.4) }] : []),
    ]),
  };
  d.at([0, 0, 0], () => parcel(d, run, cx, out, (repo) => {
    const n = run.members.findIndex((one) => one.repo === repo);
    const [known, files] = [box.repos[repo], run.members[n]?.files];
    return known && files ? raisedOf(known, files, plotsOf(n, run.members.length)) : [];
  }, look), rest);

  if (run.state !== "queued" && (arrived || !live)) d.at([cx, 0, 0], () => {
    const find = code(d, run.id, run.members.map((one) => ({ repo: one.repo, known: box.repos[one.repo], files: one.files, rows: memberRows(box, one) })), look);
    if (scans > 0) d.wire([0, scan, 0], [2 * CORNER, 0, 2 * CORNER], "reviewer", 0.95 * scans, { fill: 0.12 });
    shown.forEach(({ one, there }, n) => {
      // It is over the middle of the code, and stays there: it comes down to its place, and goes up from it. Two of a kind are side by side.
      const same = shown.filter((other) => other.one.role === one.role);
      const [before, all] = [same.slice(0, same.findIndex((other) => other.one === one)), same].map((some) => some.reduce((sum, other) => sum + other.there, 0)) as [number, number];
      const aside = APART * (before + (there - all) / 2);
      const place: Point = [aside, HOVER + 0.4 * (1 - there), 0];
      const rests: Point = [aside, TOP[1], 0];
      const [was, to] = [one.was, one.file].map((file) => (file && find(file)) ?? rests) as [Point, Point];
      // What leaves stays at its station, and the code goes on.
      const stays = one.state === "active" ? 0 : stationX(STATION_OF[one.role]) - cx;
      const reads = one.role === "reviewer";
      d.at([stays, 0, 0], () => agent(d, one.role, reads ? [CORNER, scan + 0.25, -CORNER] : place, reads ? null : { was, to, since: one.since }, there, n + ROLES.indexOf(one.role)));
    });
  }, run.state === "cancelled" ? rest : 1);

  d.at([0, 0, 0], () => {
    papers(d, run, [cx, scanAt(1) + 1.1, 0], reviewer ? read : undefined, reviewer?.there ?? 0);
    checks(d, run);
  }, rest);
  const left = changesOf(run).length;
  // What the run's caption is tied to: its state's sign, the agent that has it, what it left, or its code. While one looks it keeps to a place that is over them all.
  const landed = near && run.state === "done" && left > 0;
  const tie: Point = run.state === "blocked" ? [run.packed > 0.5 ? SCAN : cx + STATION / 2, HIGH, 0] : landed ? [CHANGE, PORT, 0] : [cx, run.state === "waiting" ? TOP[1] : lead ? HOVER + 0.65 : 2.2, 0];
  const waits = rest * (run.state === "waiting" ? comes(ago) : before === "waiting" ? goes(ago) : 0);
  if (waits > 0) {
    d.wire([cx, 0.03, 0], [PAD, 0, PAD], states ? "warn" : "ink", 0.9 * waits);
    d.sign("wait", run.state === "waiting" ? tie : [cx, TOP[1], 0], states ? "warn" : "ink", { alpha: waits });
  }
  if (run.state === "blocked") shut(d, tie, states ? "error" : "ink", rest * comes(ago));

  run.requests?.forEach((one) => ask(d, run.id, one, [cx + PAD / 2, PORT, 0]));
  if (rack !== null && run.memory) recall(d, unit, run.memory, cx, rack);

  const opens = `run:${run.id}`;
  // Near by, the status says it all; a pointer on the run still says it at the place.
  if (!near) d.note(`run-${run.id}`, [HULL.x0, 0, 0], "far", 1, `${run.ref} ${run.repo}`, runRows(run), { opens, few: run.ref, r: 0 });
  d.spot(`run-${run.id}`, [cx, 1.2, 0], 1.6, headOf(run), runRows(run), opens, { tie, root: [0, 0, 0], ...(landed ? {} : { over: [tie[0], CROWN, 0] }), ...(near ? {} : { ground: GROUND }) });
  if (near) {
    for (const role of ROLES) if (role !== "explorer") d.note(`station-${role}`, [stationX(STATION_OF[role]), 0, 1.5 * CELL], "near", 20, run.kind === "question" && role === "triage" ? "explorer" : NAMES[role], "", { r: 1 });
    if (!run.checks?.length) d.note("station-agentd", [GATE, 0, PLACE / 2], "near", 21, "agentd", "checks, commits and delivers");
  }
}
