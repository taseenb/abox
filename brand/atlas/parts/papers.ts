// What the reviewer writes: a sheet of paper for each review, in its colour. It is written while the change is read, goes to
// where the lane begins and stands there with the ones before it, because it is about the whole lane: what is still to do. It is
// bright while something it sent back is not made again, and dim after that. The one that approves has a tick, and no lines. Pure.
import type { Run } from "../data.ts";
import { ease } from "../math.ts";
import { amid, goes, LONG_AGO } from "../motion.ts";
import { between, type Drawing, type Point } from "../draw.ts";
import { count, type Row } from "../status.ts";
import { HOVER } from "./code.ts";
import { DOOR, ICON } from "./sizes.ts";

/** Where they stand, at the middle of the lane; from one to the next, the newest in front; the most that are drawn; and how long one is on its way. */
const HOME: Point = [DOOR + 0.85, 0.95, 0];
const [STEP, MOST, TAKES] = [0.62, 5, 1.1];

/** `from`: where the reviewer writes. `reads`: how much it has read, where that is known, and `there` how much of it is there. */
export function papers(d: Drawing, run: Run, from: Point, reads: number | undefined, there: number): void {
  const { round = LONG_AGO, approved, note = 0 } = run.moves ?? {};
  const rounds = run.rounds ?? 0;
  const files = run.members.flatMap((one) => one.files ?? []);
  const back = files.filter((file) => file.marked).length;
  const todo = Math.max(0, ...files.map((file) => (file.marked ? 1 : file.healed ? goes(file.ago ?? undefined, 0.6) : 0)));
  const good = approved !== undefined && approved === round;
  const drawn = Math.min(rounds, MOST);
  // The others make room for the one that comes.
  const k = ease(0, TAKES, round);
  const last = drawn - (rounds > MOST ? 1 : 2 - k);
  const home = (n: number): Point => [HOME[0], HOME[1], (n - last / 2) * STEP];
  for (let n = 0; n < drawn; n++) {
    const newest = n === drawn - 1;
    const lit = newest ? Math.max(todo, good ? 0.5 : 0, 1 - k) : 0;
    // It goes over the code and the lane, and is there before it stands still.
    const [x, y, z] = newest ? between(from, home(n), k) : home(n);
    d.mark(newest && good ? "approval" : "paper", [x, y + (newest ? 0.6 * Math.sin(Math.PI * k) : 0), z], ICON.paper, "reviewer", 0.5 + 0.5 * lit, { moves: true });
  }
  if (reads !== undefined && reads < 1 && there > 0) d.mark("paper", from, ICON.paper * ease(0.05, 0.3, reads) * there, "reviewer", 1, { moves: true, typed: ease(0.2, 0.95, reads) });
  // A lead's note for the next session: it waits over the code, and goes into the lead that comes for it.
  const on = amid(note / 2, 0.2);
  if (on > 0) d.mark("paper", [from[0], HOVER + 1.55 - 1.55 * ease(1.3, 2, note), 0], ICON.paper * on, "lead", 1, { moves: true, typed: ease(0.2, 1, note) });
  const says: Row[] = good ? [{ text: "the last one approves the change", who: "reviewer" }] : back ? [{ text: `${count(back, "file")} sent back`, who: "reviewer" }] : [];
  if (drawn) d.spot(`reviews-${run.id}`, HOME, 0.8, count(rounds, "review"), says);
}
