// What a run made, on its one way out. Where it changed several repositories there is one of these for each, side by side
// all the way, because each gets a commit and a draft of its own. Of one: the changed files leave the code one after another
// and come together at agentd's place, which tests them. At the end of that place agentd scans them for secrets, and they come
// out as one whole block, the commit. It crosses the secrets proxy's area, which has nothing to do with a push, and goes into
// the bot. There it becomes a draft, which is of the road outside (host.ts). It is one thing on one line from the code to GitHub: each step starts where the last
// one was. Pure.
import { answers, type Member, type Run } from "../data.ts";
import { ease } from "../math.ts";
import { comes, follows, goes, inTurn, passes } from "../motion.ts";
import { between, type Drawing, type Point, Road } from "../draw.ts";
import { changeIcon, toBot, through } from "./host.ts";
import { cellOf, type CodeLook, type Raised } from "./code.ts";
import { BOT_OUT, EDGE, GATE, ICON, PORT, SCAN } from "./sizes.ts";

/** A file in the bundle, the room each has there, and the whole block. */
const [FILE, ROOM, WHOLE] = [0.31, 0.35, 0.7];
/** A file's place in the bundle: two by two, and the first ones low. */
const placeOf = (n: number): Point => [(n % 2 ? 0.5 : -0.5) * ROOM, (n % 8 < 4 ? -0.5 : 0.5) * ROOM, (n % 4 < 2 ? 0.5 : -0.5) * ROOM];

/** Past the scan a change is whole after this long, half way to the secrets proxy: it stands there clear of both. */
export const WHOLE_AT = (EDGE - SCAN) / 2;

/** The repositories whose change is on its way: those the run changed, and where nobody says which, the one of its task. */
export const leavesOf = (run: Run): Member[] => {
  const changed = run.members.filter((one) => one.changed);
  return changed.length && !answers(run) ? changed : run.members.slice(0, 1);
};
/** Between two of `of`, side by side: they fit between the secrets proxy and the bot, where the road turns. */
const pitchOf = (of: number): number => Math.min(0.9, 1.98 / of);

/**
 * The way out of a lane for the `n`th of `of` changes, to the bot, and where on it that is. `out`: from past the secrets proxy to where
 * a draft lands. Several keep their sides also round the corners, and come together only in the bot, one after another.
 */
export function wayOut(run: Run, cx: number, out: readonly Point[], n = 0, of = 1): { way: Road; share: number; at: Point } {
  const [past, corner] = out as [Point, Point, Point];
  const answer = answers(run);
  const side = (n - (of - 1) / 2) * pitchOf(of);
  const beside = ([x, y, z]: Point): Point => [x + side, y, z + side];
  const way = new Road([[cx, PORT, 0], [GATE, PORT, side], [SCAN, PORT, side], [SCAN + WHOLE_AT, PORT, side], beside(past), beside(corner), [BOT_OUT, corner[1], corner[2]]]);
  const [, gate, edge, clear, , , bot] = way.at as [number, number, number, number, number, number, number];
  // `sent`: 0.5 it is in agentd's scan, 1 it is through, 2 the bot has it.
  const legs = [gate, edge, clear, (clear + bot) / 2, bot];
  const leg = Math.min(Math.floor(run.sent * 2), 3);
  const here = answer ? 0 : (legs[leg] as number) + ((legs[leg + 1] as number) - (legs[leg] as number)) * (run.sent * 2 - leg);
  const share = here + (1 - here) * ease(0, Math.max(toBot(run), 1e-6), follows(run.going, n, of));
  const at = way.point(share);
  // While it gathers it comes down from over the code.
  return { way, share, at: answer || run.packed >= 1 ? at : between([cx, 2.1, 0], [GATE, PORT, side], run.packed) };
}

/** A block, or as much of it as is before the scan or past it. */
function part([x, y, z]: Point, [sx, sy, sz]: Point, side: "before" | "past", draw: (at: Point, size: Point) => void): void {
  const [from, to] = side === "before" ? [x - sx / 2, Math.min(x + sx / 2, SCAN)] : [Math.max(x - sx / 2, SCAN), x + sx / 2];
  if (to - from > 0.01) draw([(from + to) / 2, y, z], [to - from, sy, sz]);
}

/** `raised`: a repository's changed files, where they stand over the code; none where nobody says which they are. */
export function parcel(d: Drawing, run: Run, cx: number, out: readonly Point[], raised: (repo: string) => readonly Raised[], look: CodeLook): void {
  if (run.packed <= 0 || run.going >= 1 || run.state === "cancelled") return;
  leavesOf(run).forEach((one, n, { length }) => bundle(d, run, cx, wayOut(run, cx, out, n, length), one, raised(one.repo), look, Math.min((pitchOf(length) - 0.08) / WHOLE, 1)));
}

/** agentd's scan of a thing of a size, at the end of its place: a frame is there from a little before the thing comes to it. */
function scan(d: Drawing, [x, y, z]: Point, size: number): void {
  const much = 1 - ease(size * 0.3, size / 2 + 0.25, Math.abs(x - SCAN));
  if (much > 0) d.wire([SCAN, y, z], [0, size + 0.26, size + 0.26], "ink", 0.95 * much, { fill: 0.16 * much });
}

/** agentd's tests: a frame goes up and down over what is tested, while a test is on. How much of it is there. */
function tested(run: Run): number {
  if (run.state !== "working" || run.going > 0) return 0;
  const there = ease(0.8, 1, run.packed);
  // A box says that agentd verifies, and not yet which of its checks it is at.
  if (!run.checks) return run.sent > 0 ? 0 : there;
  return there * Math.max(0, ...run.checks.filter(({ name }) => name !== "scan" && name !== "push").map(({ state, began, ended }) => (state === "next" ? 0 : state === "now" ? comes(began, 0.3) : goes(ended, 0.3))));
}

/** One repository's change. `scale`: how large it is, where several need their room. */
function bundle(d: Drawing, run: Run, cx: number, { way, share, at }: ReturnType<typeof wayOut>, { change }: Member, raised: readonly Raised[], look: CodeLook, scale: number): void {
  // The bot has it: from there on it is a draft, or the answer.
  if (run.going > 0 && share > 1 - 1e-6) return;
  if (run.going > 0) way.tail(d, share, 1, 0.9 * ease(0, 0.15, run.going));
  if (change?.what === "answer") {
    if (run.going > 0) d.mark(changeIcon(change), at, ICON.thread * through(at[0]), "ink", ease(0, 0.2, run.going), { moves: true });
    return;
  }
  const file = FILE * scale;
  const inIt = (n: number): Point => placeOf(n).map((v) => v * scale) as Point;
  const much = tested(run);
  const frame = PORT + 0.45 * scale * Math.cos((run.moves?.taken ?? d.look.beat) * 3.6);
  const rests = (y: number): number => (run.state === "blocked" ? 0.55 : 0.8) + 0.2 * much * passes(y, frame, 0.2);
  if (raised.length) raised.forEach((one, n) => {
    const k = inTurn(run.packed, n, raised.length);
    const { tone, mix, lit, hollow } = cellOf(one, d.look.beat, look);
    const [dx, dy, dz] = inIt(n);
    const size = one.size.map((side) => side * one.up + (file - side * one.up) * k) as Point;
    const [x, y, z] = between([cx + one.at[0], one.at[1], one.at[2]], [at[0] + dx, at[1] + dy, at[2] + dz], k);
    // It is lifted off the code, and then set down.
    part([x, y + 0.5 * Math.sin(Math.PI * k), z], size, "before", (where, of) => (hollow > 0.5 ? d.wire(where, of, tone, 0.9, { mix: mix * (1 - k) }) : d.solid(where, of, tone, lit + (rests(y) - lit) * k, mix * (1 - k))));
  });
  else for (let n = 0; n < 8; n++) {
    const [dx, dy, dz] = inIt(n);
    const side = file * inTurn(run.packed, n, 8);
    part([at[0] + dx, at[1] + dy, at[2] + dz], [side, side, side], "before", (where, of) => d.solid(where, of, "ink", rests(at[1] + dy)));
  }
  if (much > 0) d.wire([at[0], frame, at[2]], [ROOM * 2 * scale + 0.2, 0, ROOM * 2 * scale + 0.2], "ink", 0.95 * much, { fill: 0.1 });
  if (run.packed >= 1) scan(d, at, WHOLE * scale);
  // What did not pass the scan does not come out.
  if (run.checks?.some(({ name, state }) => name === "scan" && state === "failed")) return;
  // Its cells close into one block as it leaves the scan.
  const closed = ease(0.05, WHOLE_AT, (share - (way.at[2] as number)) * way.long);
  const whole = WHOLE * scale * through(at[0]);
  if (closed >= 1) d.solid(at, [whole, whole, whole], "ink", 1);
  else for (let n = 0; n < 8; n++) {
    const side = (whole / 2) * (0.86 + 0.14 * closed);
    const [dx, dy, dz] = placeOf(n).map((v) => (v / ROOM) * (whole / 2)) as Point;
    part([at[0] + dx, at[1] + dy, at[2] + dz], [side, side, side], "past", (where, of) => d.solid(where, of, "ink", 0.85 + 0.15 * closed));
  }
}
