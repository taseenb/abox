// What a person works from. A session is no run and has no lane: it works in the person's own folder, as the person's account,
// outside the agents' room. Its shell commands reach a service as the agents' do, through the secrets proxy: that is straight on
// from the code, and is there only while a request is on its way. It has a place of its own on the computer, and everything of it is on one straight line, in the middle of that place: the laptop outside the box, the terminal, the harness
// the person drives, half way from there to the code, and the border of the code's area. The laptop and the terminal show the
// same at the same moment. What goes along the line is a conversation: a prompt, the harness at the code, a reply that streams
// back, and the next prompt (`turnOf`). It is the same for every session, and says nothing of what is typed. In the view of
// many boxes the laptop is in the middle: each box is reached from it, and no box knows another.
import { type Box, repoIn, type Session } from "../data.ts";
import { sessionRows } from "../status.ts";
import { type Drawing, type Point, Road } from "../draw.ts";
import { clamp } from "../math.ts";
import { amid, AT_REST, passes, type Turn, turnOf } from "../motion.ts";
import { BLOCK, driven, FRAME, slides } from "./agent.ts";
import { code, STILL } from "./code.ts";
import { group } from "./group.ts";
import { area, ask, proxyName } from "./proxy.ts";
import { AREA, DOOR, HULL, PAD, PORT, PROXY, stationX } from "./sizes.ts";

/** What a screen shows: a prompt, then the lines of the reply, a little in. How long each is, in shares of the screen. */
const PROMPT = 0.52;
const REPLY = [0.7, 0.58, 0.34] as const;
const IN = 0.08;
/** A screen where nothing goes on: all is said, and the cursor waits. */
const QUIET: Pick<Turn, "cleared" | "typed" | "replied"> = { cleared: 0, typed: 0, replied: 1 };

/** A screen with the conversation on it: two that have the same turn show the same. */
function screen(d: Drawing, at: Point, wide: number, high: number, { cleared, typed, replied }: Pick<Turn, "cleared" | "typed" | "replied">): void {
  const busy = (typed > 0 && typed < 1) || (replied > 0 && replied < 1);
  d.solid(at, [0.12, high, wide], "ink", 0.2);
  d.wire(at, [0.12, high, wide], "ink", busy ? 0.95 : 0.6);
  const [x, left] = [at[0] + 0.08, at[2] + wide * 0.4];
  const rowAt = (n: number): number => at[1] + high * (0.31 - 0.205 * n);
  const put = (n: number, from: number, long: number, much: number): void => {
    if (long > 0.005 && much > 0.02) d.line([[x, rowAt(n), left - from * wide], [x, rowAt(n), left - (from + long) * wide]], "ink", much);
  };
  // The last exchange goes up and out, and the new one comes under it.
  const fresh = cleared >= 1;
  if (!fresh) [PROMPT, ...REPLY].forEach((long, n) => put(n - cleared, n ? IN : 0, long, (n ? 0.55 : 0.8) * (1 - cleared) ** 2));
  const said = replied * REPLY.length;
  if (fresh) put(0, 0, PROMPT * typed, replied > 0 ? 0.8 : 1);
  if (fresh) REPLY.forEach((long, n) => put(n + 1, IN, long * clamp(said - n), said - n < 1 ? 1 : 0.55 + 0.45 * clamp(2 - (said - n))));
  const row = !fresh && cleared === 0 ? 3 : replied > 0 ? Math.min(Math.floor(said), 2) + 1 : 0;
  const end = row ? IN + (REPLY[row - 1] as number) * (fresh ? clamp(said - row + 1) : 1) : PROMPT * typed;
  if (busy || Math.sin(d.look.beat * 6) > 0) d.solid([x, rowAt(row) + 0.02, left - end * wide - 0.12], [0.04, high * 0.11, 0.12], "ink", cleared > 0 && !fresh ? cleared : 1);
}
/** A laptop that is open towards the boxes. */
function machine(d: Drawing, k: number, turn: Pick<Turn, "cleared" | "typed" | "replied">): void {
  const [at, size]: [Point, Point] = [[0.4 * k, 0.12 * k, 0], [3 * k, 0.24 * k, 4.4 * k]];
  d.solid(at, size, "ink", 0.3);
  d.wire(at, size, "ink", 0.6);
  screen(d, [-1.1 * k, 1.6 * k, 0], 4.4 * k, 2.8 * k, turn);
}

/** Its place on the floor: from the terminal to past its code, and how deep. */
const DESK = [DOOR + 0.1, stationX(2) + PAD / 2 + 0.6] as const;
export const DEEP = PAD + 0.6;
/** The laptop outside the box: how large it is, where it is, and where its line begins. */
const SMALL = 0.52;
export const LAPTOP = HULL.x0 - 3.6;
const PLUG = LAPTOP + 1.9 * SMALL;
/** Where the lines on the floor are. */
const FLOOR = 0.02;
export function session(d: Drawing, one: Session, box: Box, id: string): void {
  const x = stationX(2);
  d.wire([x, FLOOR, 0], [PAD, 0, PAD], "ink", 0.3);
  const seat = DOOR + 0.76;
  // A real box says that a session is there, and not that something goes on in it.
  const turn = box.real ? AT_REST : turnOf(d.look.beat, Number(id.slice(id.lastIndexOf("-") + 1)), one.calls !== undefined);
  d.at([x, 0, 0], () => void code(d, id, [{ repo: one.repo, known: repoIn(box, one.repo), files: null, rows: [] }], { ...STILL, awake: 0.7, wave: turn.wave, made: turn.made }));
  // The harness is half way between the terminal and the border of the code's place, where the line ends.
  const harness = (seat + x - PAD / 2) / 2;
  driven(d, [harness, FLOOR, 0], [x - PAD / 2, FLOOR, 0], turn);

  // Near by, the proxy is there between the requests too.
  const near = d.look.detail === "near";
  if (near) {
    area(d, -DEEP / 2, DEEP / 2);
    proxyName(d, [PROXY + AREA / 2, 0, -DEEP / 2], d.look.brief ? "right" : "back");
  }
  // A command's request leaves the code where its line would go on, and its answer comes back there.
  if (one.calls && turn.calls > 0 && turn.calls < 1) {
    const there = amid(turn.calls, 0.08);
    d.line([[x + PAD / 2, FLOOR, 0], [PROXY, FLOOR, 0]], "ink", 0.35 * there, { dash: true, floor: true });
    if (!near) area(d, -DEEP / 2, DEEP / 2, there);
    ask(d, id, { ...one.calls, along: turn.calls }, [x + PAD / 2, PORT, 0]);
  }

  // One line from the laptop, into the box and under the terminal, to the harness.
  const road = new Road([[PLUG, FLOOR, 0], [harness - FRAME, FLOOR, 0]]);
  d.line(road.points, "ink", 0.5, { floor: true });
  const { sent, stream } = turn;
  if (sent > 0 && sent < 1) slides(d, road, sent, 1, BLOCK * amid(sent, 0.06));
  for (const k of stream) slides(d, road, 1 - k, -1, BLOCK * 0.46 * amid(k, 0.08));
  // The connectors: at the laptop, on the box's side and at the terminal. Each lights up as something goes through it.
  const on = [...(sent > 0 && sent < 1 ? [road.point(sent)[0]] : []), ...stream.map((k) => road.point(1 - k)[0])];
  for (const [at, high, wide] of [[PLUG, 0.24, 0.62], [HULL.x0 - 0.16, 0.42, 0.9], [seat, 0.2, 0.62]] as const) {
    d.solid([at, high / 2, 0], [0.32, high, wide], "ink", 0.3 + 0.7 * Math.max(0, ...on.map((other) => passes(other, at, 0.7))));
  }
  d.stand([DOOR + 0.7, 0, 0], (own) => screen(own, [0, 0.95, 0], 2.3, 1.5, turn));
  d.stand([LAPTOP, 0, 0], (own) => machine(own, SMALL, turn));
  d.spot(`laptop-${id}`, [LAPTOP, 0.7, 0], 1.2, "your laptop", [{ text: "shows what the terminal on the box shows" }]);
  const name = "direct mode";
  // The name is at the end of its line, past the laptop.
  group(d, { id, title: name, rows: [{ text: one.repo }, ...sessionRows(one)], name, short: name, outer: true, x: DESK, z: [-DEEP / 2, DEEP / 2], on: 0, by: [[LAPTOP - 2.6, 0, 0], [LAPTOP - 2, 0, 0]] });
}

/** Where the person is, in the middle of their boxes. */
export function laptop(d: Drawing, name: string): void {
  d.stand([0, 0, 0], (own) => machine(own, 1, QUIET));
  d.note("client", [1.9, 0, 0], "past", 2, name, "abox CLI and web UI", { r: 0 });
  d.spot("client", [0, 1.2, 0], 2.4, name, [{ text: "abox CLI and web UI" }, { text: "reaches each box over SSH" }]);
}
