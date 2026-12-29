// The figures of abox's pages, by surface: what each shows, and its sizes. The website, the docs, the README and the gallery
// all read this table, so what the gallery shows is what a page has. The stories in them are invented (stories.ts). Pure.
import type { World } from "./data.ts";
import type { Figure } from "./figure.ts";
import type { Focus } from "./scene.ts";
import { boxOf, STORIES, type StoryName, tape, worldAt } from "./stories.ts";
import { playedAt, REST, runAt } from "./tape.ts";

export interface Shown extends Figure {
  /** What it is, for the gallery. */
  name: string;
  /** Its width and height in a wide page, in a narrower one, and on a phone. */
  sizes: { wide: Size; medium?: Size; narrow?: Size };
}
export type Size = readonly [number, number];

const BOX: Focus = { box: "office-pc", run: null };
const alone = (run: ReturnType<typeof runAt>): World => ({ client: "your laptop", host: "GitHub", boxes: [boxOf(run)] });
/** One story, over and over, near by. */
const run = (story: StoryName, still: number, sizes: Shown["sizes"], name: string, more: Partial<Shown> = {}): Shown => ({
  name, sizes, still, focus: { box: "abox-01", run: STORIES[story].id }, world: (clock) => alone(playedAt(tape(story), clock % (tape(story).length + REST))), ...more,
});
const LANE: Shown["sizes"] = { wide: [720, 380], narrow: [358, 580] };
/** A story's last picture, which stays. */
const ended = (story: StoryName, name: string, more: Partial<Shown> = {}): Shown => run(story, 0, LANE, name, { world: () => alone(runAt(tape(story), Infinity)), speed: 0, ...more });
/** What a request on its way out has beside it. */
const ASKED: NonNullable<Figure["labels"]> = ["proxy", "service"];
const GATE: Partial<Figure> = { focus: { box: "abox-01", run: STORIES.fix.id, part: "gate" }, labels: ASKED };
const gate = (still: number, name: string): Shown => run("fix", still, { wide: [320, 216] }, name, { ...GATE, speed: 0 });

/** The two modes side by side: a run in its lane, and a session. */
const PAIR: Shown["sizes"] = { wide: [536, 320], medium: [336, 250], narrow: [350, 250] };
const SESSION = { world: () => worldAt(0), still: 0, beat: 8.75, focus: { ...BOX, part: "session" }, status: false } satisfies Partial<Shown>;

// Each call says that it is pure, so a page's bundle leaves out the figures that it does not show.
export const WEBSITE = {
  hero: { name: "First screen", world: worldAt, still: 10, focus: BOX, sizes: { wide: [1120, 530], medium: [720, 520], narrow: [350, 560] } },
  autonomous: /* @__PURE__ */ run("fix", 16, PAIR, "Autonomous mode", { status: false, labels: ["service"] }),
  direct: { ...SESSION, name: "Direct mode", labels: ["service"], sizes: PAIR },
  how: /* @__PURE__ */ run("feature", 25, { wide: [640, 400], medium: [720, 420], narrow: [350, 580] }, "Autonomous run"),
  control: /* @__PURE__ */ run("fix", 16.95, { wide: [536, 340], medium: [720, 400], narrow: [350, 260] }, "Control", GATE),
  session: { ...SESSION, name: "Harnesses", labels: ASKED, sizes: { wide: [1120, 480], medium: [720, 340], narrow: [350, 560] } },
  boxes: { name: "Your boxes", world: worldAt, still: 24, sizes: { wide: [1120, 700], medium: [720, 500], narrow: [350, 560] } },
} satisfies Record<string, Shown>;

export const DOCS = {
  box: { name: "Home: one box", world: worldAt, still: 10, focus: BOX, sizes: { wide: [720, 520], narrow: [358, 560] } },
  map: { name: "What abox is: one box from above, with its labels", world: worldAt, still: 24, focus: BOX, angle: "above", labels: ["github", "bot", "proxy"], speed: 0, sizes: { wide: [720, 510], narrow: [358, 560] } },
  run: /* @__PURE__ */ run("feature", 25, LANE, "A run"),
  plan: /* @__PURE__ */ run("plan", 14, LANE, "A plan"),
  question: /* @__PURE__ */ run("question", 8, LANE, "A question"),
  correction: /* @__PURE__ */ run("correction", 12, LANE, "A correction"),
  waiting: /* @__PURE__ */ ended("waiting", "New: a run that waits for a person"),
  blocked: /* @__PURE__ */ ended("blocked", "New: a blocked run"),
  "secret-ask": /* @__PURE__ */ gate(15.7, "Secrets, 1: the request leaves"),
  "secret-added": /* @__PURE__ */ gate(16.95, "Secrets, 2: the secret joins it"),
  "secret-answer": /* @__PURE__ */ gate(18.7, "Secrets, 3: the service gets it"),
  "secret-clean": /* @__PURE__ */ gate(22.1, "Secrets, 4: the answer has none"),
  boxes: { name: "New: many boxes", world: worldAt, still: 24, sizes: { wide: [720, 480], narrow: [358, 520] } },
} satisfies Record<string, Shown>;

export const README = { box: { name: "One box, a still", world: worldAt, still: 10, focus: BOX, speed: 0, sizes: { wide: [830, 540] } } } satisfies Record<string, Shown>;

const PAGE = { wide: [900, 420], narrow: [358, 560] } satisfies Shown["sizes"];
export const WEB_UI = {
  overview: { name: "Overview: one box from above", world: worldAt, still: 24, focus: BOX, angle: "above", sizes: PAGE },
  swarm: { name: "Swarm: one box", world: worldAt, still: 24, focus: BOX, sizes: { wide: [1180, 640], narrow: PAGE.narrow } },
  run: /* @__PURE__ */ ended("blocked", "A run's page", { sizes: PAGE }),
} satisfies Record<string, Shown>;
