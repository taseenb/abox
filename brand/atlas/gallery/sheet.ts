// The parts, each alone, as large as it is among many boxes, in one box and in one run. A part that a distance does not
// draw has no picture there.
import { turnOf } from "../motion.ts";
import { ANGLES, type Eye, projectionOf } from "../camera.ts";
import { paletteOf } from "../colour.ts";
import type { Unit } from "../data.ts";
import { type Detail, Drawing, type Point } from "../draw.ts";
import { boxOf, playedAt, REPOS, type Run, runAt, type StoryName, tape, worldAt } from "../index.ts";
import { canvasPen, paint } from "../paint.ts";
import { agent, driven } from "../parts/agent.ts";
import { code, type Part as CodePart } from "../parts/code.ts";
import { begins, ends } from "../parts/host.ts";
import { lane } from "../parts/lane.ts";
import { link } from "../parts/link.ts";
import { rack, recall } from "../parts/memory.ts";
import { papers } from "../parts/papers.ts";
import { area, ask } from "../parts/proxy.ts";
import { LAPTOP, laptop, session } from "../parts/session.ts";
import { AREA, BOT_IN, BOT_OUT, CHANGE, DOOR, EDGE, GITHUB_IN, GITHUB_OUT, ICON, PORT, PROXY, ROAD_IN, ROAD_OUT, SERVICE, TRIGGER } from "../parts/sizes.ts";
import { plot, TILE, tile } from "../parts/tile.ts";

const run = (name: StoryName, t: number): Run => runAt(tape(name), t);
/** A string that goes through its slot and back, over and over. */
const swing = (beat: number): { gone: number; swapped: number } => {
  const k = 0.5 - 0.5 * Math.cos(beat * 1.2);
  return { gone: 14 * k, swapped: k };
};
/** The last moment of a story at which something is so. */
const when = (name: StoryName, so: (one: Run) => boolean): Run => {
  for (let t = tape(name).length; t > 0; t -= 0.1) if (so(run(name, t))) return run(name, t);
  return run(name, 0);
};
const building = (one: Run): boolean => one.packed === 0 && one.agents.some(({ role, state }) => role === "builder" && state === "active");
const SHOP: Unit = { name: "shop", repos: ["acme/web", "acme/api"] };
const inLane = (d: Drawing, one: Run): void => {
  const box = boxOf(one);
  if (d.look.detail === "far") return plot(d, { ...box, repos: REPOS }, SHOP);
  lane(d, one, { box, unit: SHOP, into: [[TRIGGER, PORT, 0], [ROAD_IN, PORT, 0]], out: [[ROAD_OUT, PORT, 0], [ROAD_OUT, PORT, 0], [CHANGE, PORT, 0]], rack: null });
};

const partsOf = (one: Run): CodePart[] => one.members.map(({ repo, files }) => ({ repo, known: REPOS[repo], files, rows: [] }));

interface Part {
  name: string;
  says: string;
  /** Its middle, and how large it is drawn beside its size in a view. */
  at: Point;
  draw(d: Drawing): void;
  large?: number;
  /** The same, among many boxes. */
  far?: number;
  not?: Detail[];
}
/** A bank as a run uses it, with the code in front of it. */
const used = (d: Drawing, memory: NonNullable<Run["memory"]>): void => { rack(d, SHOP, [{ memory, stays: 1 }]); recall(d, SHOP, memory, 0.5, -2.6); };
const LANES = { at: [(DOOR + EDGE) / 2, 0.8, 0] as Point, large: 0.54 };
/** The middle of a session, from its laptop to the service that its request goes to. */
const OWN = (LAPTOP + SERVICE[0]) / 2;
const PARTS: Part[] = [
  { name: "an active run", says: "an agent over the code it has, and the lane lit up to it", ...LANES, draw: (d) => inLane(d, run("feature", 25)) },
  { name: "a run that waits", says: "the ring of a wait, tied to its station", ...LANES, draw: (d) => inLane(d, run("waiting", 14.2)) },
  { name: "a blocked run", says: "the lane is shut where it stopped, with a cross tied to it", ...LANES, draw: (d) => inLane(d, when("blocked", () => true)) },
  { name: "your session", says: "a prompt goes from your laptop to the harness you drive, the harness works on the code, a command's request goes through the secrets proxy to a service, and the reply streams back. The laptop and the terminal on the box show the same. It is on a plate of its own, outside the agents' room, and in no lane", at: [OWN, 0.8, 0], large: 0.34, far: 0.54, draw: (d) => (d.look.detail === "far" ? driven(d, [OWN, 0.01, 1.2], [OWN, 0.01, 0], turnOf(d.look.beat)) : session(d, { harness: "claude", repo: "acme/docs", project: null, seconds: 1260, calls: { host: "service.example", secret: "SERVICE_KEY" } }, boxOf(run("question", 0)), "s-0")) },
  { name: "code", says: "a cell is a file, a plot is a folder; what a run changed is up", at: [0, 1, 0], not: ["far"], draw: (d) => void code(d, "x", partsOf(when("feature", building)), { awake: 1, packed: 0, hollow: 0, scan: 0, scans: 0 }) },
  { name: "code of two repositories", says: "a run of a project can change more than one: each has its border, and half the plots", at: [0, 1, 0], not: ["far"], draw: (d) => void code(d, "x", partsOf(when("both", building)), { awake: 1, packed: 0, hollow: 0, scan: 0, scans: 0 }) },
  { name: "agents", says: "triager, lead, builder, reviewer, explorer: a colour and a shape each", at: [0, 0.6, 0], draw: (d) => (["triage", "lead", "builder", "reviewer", "explorer"] as const).forEach((role, n) => agent(d, role, [(n - 2) * (d.look.detail === "far" ? 2.6 : 1.7), 0.6, 0], null, 1)) },
  { name: "an agent's line", says: "as it leaves a file, on its way, as it lands, and at rest. The agent hangs still, its line goes from file to file, and the place it touches rings", at: [0, 1.4, 0], not: ["far"], draw: (d) => [0.08, 0.24, 0.5, 9].forEach((since, n) => { const x = (n - 1.5) * 2.4; agent(d, "builder", [x, 2.6, 0], { was: [x - 0.7, 0.2, 0.5], to: [x + 0.7, 0.2, -0.5], since }, 1); }) },
  { name: "secrets proxy", says: "an area: the secret joins a request in it, for the hosts it is for. A push doesn't use it: agentd scans a change before, at its own place", at: [PROXY + 2.6, 0.7, 0.9], large: 0.72, not: ["far"], draw: (d) => { area(d, -2.2, 2.2); ask(d, "x", { host: "llm.example", secret: "LLM_KEY", along: 0.29 }, [6, PORT, 0]); } },
  { name: "a secret is swapped", says: "a string goes through a slot: some of its letters slide up or down, and others come in their place. The letters are of no secret", at: [PROXY + AREA / 2, PORT, 0], large: 1.1, not: ["far"], draw: (d) => d.cipher([PROXY + AREA / 2, PORT, 0], { seed: 7, room: d.look.detail === "near" ? 14 : 9, open: 1, ...swing(d.look.beat) }) },
  { name: "a handoff", says: "a lead's note for the next session: written over the code, it waits there and goes into the lead that comes for it", at: [LANES.at[0], 1.7, 0], large: 0.48, not: ["far"], draw: (d) => inLane(d, when("feature", (one) => (one.moves?.note ?? 2) < 1.35)) },
  { name: "reviews", says: "a sheet of paper for each, at the beginning of the lane: bright while there is something to do, and with a tick when the reviewer approves", at: [DOOR + 0.85, 0.9, 0], large: 1.1, not: ["far"], draw: (d) => papers(d, when("feature", (one) => one.rounds === 2), [0, 0, 0], undefined, 0) },
  { name: "Memory, read", says: "a bank for each repository, and one for the project. The cards that are read come up, and what is in them goes to the code", at: [-1, 1, 0], not: ["far"], draw: (d) => used(d, { recalled: 3, last: 3, kept: 0, ago: 0.8, bank: "shop" }) },
  { name: "Memory, kept", says: "a card is made over the code and goes to the next free place, which is lit for it. The one before it has just come down in its own", at: [-1, 1, 0], not: ["far"], draw: (d) => used(d, { recalled: 0, last: 0, kept: 2, ago: 2.1, bank: "acme/web" }) },
  { name: "the way in", says: "GitHub, the message that starts a run, and the event listener", at: [(GITHUB_IN + BOT_IN) / 2, 0.4, 0], large: 0.74, not: ["far"], draw: (d) => begins(d, { host: "GitHub", run: null, lands: 1, apart: 0, busy: true }, { task: run("feature", 12), written: 1, queue: 0 }) },
  { name: "the way out", says: "the bot, the draft pull request, and GitHub", at: [(BOT_OUT + GITHUB_OUT) / 2, 0.4, 0], large: 0.85, not: ["far"], draw: (d) => { const one = when("feature", (other) => other.going >= 1); ends(d, { host: "GitHub", run: one, lands: 1, apart: 0, busy: false }, [one]); } },
  { name: "what a run left", says: "a queue: each draft comes out of the bot, goes to the nearest place and pushes the older ones on to GitHub. None lies over another", at: [(BOT_OUT + GITHUB_OUT) / 2 + 1.3, 0.4, 0], large: 0.72, not: ["far"], draw: (d) => { const t = tape("both"); const one = playedAt(t, t.length - 7 + (d.look.beat % 11)); ends(d, { host: "GitHub", places: 2, run: one, lands: 1, apart: 0, busy: one.going > 0 && one.going < 1 }, [one]); } },
  { name: "your laptop", says: "abox's client is there", at: [0.4, 1.8, 0], not: ["middle", "near"], draw: (d) => laptop(d, "your laptop") },
  { name: "the cable to a box", says: "one line from the laptop, with a square turn to each box, and a port on the box's side. A cube goes along it while you work there, and on a real box it is only lighter", at: [10, 0, -5], far: 0.36, not: ["middle", "near"], draw: (d) => { const [one] = worldAt(10).boxes; const at: Point = [16, 0, -8]; if (!one) return; laptop(d, ""); link(d, one, at, 0); d.at(at, () => { d.wire([0, 0.15, 0], [TILE, 0.3, TILE], "ink", 0.4); tile(d, one); }); } },
  { name: "icons and signs", says: "GitHub's mark and the bot are always in their place, so they have no border; what moves, comes or goes is on a plate with one. GitHub's mark alone faces you. A service outside is a globe that turns slowly", at: [0, 0, 0], not: ["far"], draw: (d) => { const step = d.look.detail === "near" ? 1.25 : 1.9; (["github", "bot", "message", "draft", "comment", "globe"] as const).forEach((name, n) => d.mark(name, [(n - 2.5) * step, 0, -step], ICON[name === "message" || name === "globe" ? name : "thread"], "ink", 0.95, { bare: name === "github" || name === "bot" || name === "globe" })); (["wait", "check", "cross"] as const).forEach((name, n) => d.sign(name, [(n - 1) * step, 0, 1.4 * step], "ink")); } },
];
const ZOOM: Record<Detail, number> = { far: 15, middle: 21, near: 38 };

export function sheet(table: HTMLElement): () => void {
  const paints: (() => void)[] = [];
  for (const { name, says, at, draw, large = 1, far = 1, not = [] } of PARTS) {
    const row = document.createElement("div");
    row.className = "part";
    row.innerHTML = `<p><b></b><span></span></p>`;
    (row.querySelector("b") as HTMLElement).textContent = name;
    (row.querySelector("span") as HTMLElement).textContent = says;
    for (const detail of ["far", "middle", "near"] as const) {
      const canvas = document.createElement("canvas");
      row.append(canvas);
      if (not.includes(detail)) continue;
      canvas.title = `${name}, ${detail}`;
      paints.push(() => {
        const [width, height, ratio] = [canvas.clientWidth, canvas.clientHeight, Math.min(devicePixelRatio, 2)];
        [canvas.width, canvas.height] = [width * ratio, height * ratio];
        const d = new Drawing({ detail, states: true, labels: "none", brief: false, beat: 1 });
        draw(d);
        const { azimuth, elevation } = ANGLES.corner.box;
        const eye: Eye = { azimuth, elevation, at: detail === "far" && large === LANES.large ? [0, 1, 0] : at, zoom: ZOOM[detail] * (detail === "far" ? far : large) };
        const g = canvas.getContext("2d") as CanvasRenderingContext2D;
        const styles = getComputedStyle(canvas);
        g.setTransform(ratio, 0, 0, ratio, 0, 0);
        paint(d, projectionOf(eye, width, height), canvasPen(g, paletteOf((key) => styles.getPropertyValue(key))));
      });
    }
    table.append(row);
  }
  const all = (): void => paints.forEach((one) => one());
  all();
  return all;
}
