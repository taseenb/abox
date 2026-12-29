// The example data: written runs on example repositories, as records in the format of a real one (tape.ts), and three boxes
// that play them. Names, hosts and prices are invented. The order of the steps, and how long each takes beside the others,
// follow a real box: the triager reads for some seconds and its verdict takes longer, the lead reads and calls the builder,
// who has most of the run, the reviewer is quick, and agentd's own steps are seconds. Pure.
import { type Box, type Place, type Repo, type Role, type Run, type Unit, unitOf, type World } from "./data.ts";
import { LANES } from "./motion.ts";
import { type Event, playedAt, REST, runAt, type RunRecord, type Tape, tapeOf } from "./tape.ts";

const repo = (name: string, more: number, folders: Record<string, string>): Repo => ({
  name, more, paths: Object.entries(folders).flatMap(([folder, names]) => names.split(" ").map((file) => (folder === "." ? file : `${folder}/${file}`))),
});

export const REPOS: Readonly<Record<string, Repo>> = Object.fromEntries([
  repo("acme/web", 0, {
    "src/cart": "cart.tsx line.tsx total.ts tax.ts empty.tsx summary.tsx coupon.ts store.ts index.ts format.ts hooks.ts badge.tsx",
    "src/checkout": "address.tsx pay.tsx review.tsx steps.ts done.tsx errors.ts form.tsx shipping.ts index.ts validate.ts",
    "src/ui": "button.tsx field.tsx modal.tsx price.tsx icon.tsx list.tsx tabs.tsx toast.tsx theme.ts grid.tsx card.tsx tag.tsx link.tsx table.tsx avatar.tsx menu.tsx date.tsx select.tsx",
    test: "cart.test.ts total.test.ts pay.test.ts tax.test.ts store.test.ts form.test.ts price.test.ts",
    ".": "package.json tsconfig.json README.md vite.config.ts",
  }),
  repo("acme/api", 0, {
    "src/orders": "create.go list.go totals.go refund.go store.go money.go events.go lines.go status.go cancel.go",
    "src/payments": "client.go charge.go webhook.go retry.go keys.go refund.go types.go idempotency.go",
    "src/http": "router.go auth.go errors.go json.go limits.go health.go log.go cors.go",
    test: "totals_test.go charge_test.go webhook_test.go router_test.go refund_test.go",
    ".": "go.mod go.sum main.go README.md",
  }),
  repo("acme/docs", 0, {
    guides: "start.md orders.md refunds.md taxes.md webhooks.md testing.md errors.md",
    reference: "orders.md payments.md events.md limits.md money.md auth.md",
    images: "flow.svg refund.svg keys.svg",
    ".": "index.md config.json README.md",
  }),
  repo("acme/app", 0, {
    "src/ui": "price.tsx button.tsx list.tsx tabs.tsx theme.ts sheet.tsx icon.tsx card.tsx",
    "src/cart": "format.ts cart.tsx store.ts badge.tsx line.tsx total.ts",
    "src/screens": "home.tsx search.tsx order.tsx profile.tsx login.tsx",
    test: "price.test.ts format.test.ts cart.test.ts",
    ".": "package.json app.json README.md",
  }),
  repo("acme/cli", 0, {
    "src/payments": "client.go charge.go webhook.go retry.go keys.go types.go idempotency.go",
    "src/orders": "refund.go invoice.go totals.go tax.go events.go",
    "src/http": "router.go auth.go errors.go health.go",
    test: "charge_test.go webhook_test.go refund_test.go",
    ".": "go.mod go.sum main.go README.md",
  }),
  // A large one: the folders that matter, and how many files are left out.
  repo("acme/infra", 1840, {
    "modules/network": "main.tf vars.tf out.tf rules.tf dns.tf peering.tf",
    "modules/db": "main.tf vars.tf out.tf backup.tf roles.tf",
    envs: "prod.tf staging.tf dev.tf shared.tf",
    ".": "main.tf versions.tf README.md",
  }),
].map((one) => [one.name, one]));

const ALL: RunRecord["says"] = { files: "each", requests: true, memory: true, checks: true, aim: true };
/** A story is written as pairs: how many seconds after the one before, and what happened. */
type Beat = Event extends infer E ? (E extends Event ? Omit<E, "at"> : never) : never;
const story = (about: Omit<RunRecord, "events" | "says">, ...beats: [number, Beat][]): RunRecord => {
  let at = 0;
  return { ...about, says: ALL, events: beats.map(([after, beat]) => ({ ...beat, at: (at += after) }) as Event) };
};
const on = (role: Role, model = "", n = 0): Beat => ({ stage: "agent", role, state: "active", ...(model ? { model } : {}), ...(n ? { n } : {}) });
const off = (role: Role, state: "idle" | "done" = "done", n = 0): Beat => ({ stage: "agent", role, state, ...(n ? { n } : {}) });
const look = (role: Role, path: string): Beat => ({ stage: "look", role, path });
const edit = (path: string, added: number, removed: number, n = 0): Beat => ({ stage: "file", path, how: "edited", added, removed, ...(n ? { n } : {}) });
const add = (path: string, added: number, n = 0): Beat => ({ stage: "file", path, how: "added", added, removed: 0, ...(n ? { n } : {}) });
const del = (path: string, removed: number): Beat => ({ stage: "file", path, how: "deleted", added: 0, removed });
/** The same in another repository of the project. */
const inside = (repo: string, beat: Beat): Beat => ({ ...beat, repo }) as Beat;
const ask = (host: string, secret: string | null): Beat => ({ stage: "request", host, secret });
const step = (name: string, state: "next" | "now" | "ok" | "failed"): Beat => ({ stage: "step", name, state });
const CHECKS: [number, Beat][] = [[4, step("tests", "now")], [0, step("scan", "next")], [0, step("push", "next")]];
const PASS: [number, Beat][] = [...CHECKS, [48, step("tests", "ok")], [1, step("scan", "now")], [3, step("scan", "ok")], [1, step("push", "now")], [4, step("push", "ok")]];
const [SMALL, LARGE] = ["small", "large"];
const BEGIN: [number, Beat][] = [[0, { stage: "run_started" }], [2, { stage: "triage_started" }], [1, on("triage", SMALL)]];

export const STORIES = {
  feature: story({ id: "r-142", ref: "#142", title: "Gift cards in the cart", repo: "acme/web", project: "shop", kind: "run", type: "feature", cost: 1.84 },
    ...BEGIN, [1, { stage: "memory", recalled: 3 }], [1, look("triage", "src/cart/cart.tsx")], [2, look("triage", "src/checkout/pay.tsx")],
    [2, off("triage")], [15, { stage: "build_started" }], [1, on("lead", LARGE)], [3, look("lead", "src/cart/total.ts")], [4, look("lead", "src/checkout/steps.ts")], [3, look("lead", "src/cart/store.ts")],
    [5, { stage: "handoff" }], [1, off("lead")], [9, on("lead", LARGE, 1)], [5, { ...look("lead", "src/cart/summary.tsx"), n: 1 } as Beat], [6, off("lead", "idle", 1)], [1, on("builder", LARGE)], [0, on("builder", LARGE, 1)], [20, ask("llm.example", "LLM_KEY")], [18, add("src/cart/gift-card.tsx", 84)], [26, add("src/cart/gift-card.ts", 52)],
    [22, edit("src/cart/total.ts", 24, 6, 1)], [31, edit("src/cart/store.ts", 18, 2)], [24, edit("src/checkout/pay.tsx", 31, 9, 1)], [28, edit("src/cart/summary.tsx", 12, 3)], [40, add("test/gift-card.test.ts", 96, 1)], [21, edit("package.json", 1, 0)],
    [35, off("builder")], [0, off("builder", "done", 1)], [2, on("reviewer", LARGE)], [5, look("reviewer", "src/cart/gift-card.ts")], [6, look("reviewer", "src/cart/total.ts")], [7, look("reviewer", "src/checkout/pay.tsx")],
    [6, { stage: "review", verdict: "changes_requested", marks: [{ path: "src/cart/total.ts" }, { path: "src/checkout/pay.tsx" }] }], [1, off("reviewer", "idle")], [1, on("builder", LARGE)], [30, edit("src/cart/total.ts", 29, 8)], [34, edit("src/checkout/pay.tsx", 35, 9)],
    [20, off("builder")], [1, on("reviewer", LARGE)], [5, look("reviewer", "src/cart/total.ts")], [6, look("reviewer", "src/checkout/pay.tsx")], [5, { stage: "review", verdict: "approved" }], [1, off("reviewer")], [2, { stage: "memory", kept: 2, bank: "acme/web" }],
    ...PASS, [2, { stage: "delivery", changes: [{ change: { ref: "#151", what: "draft", branch: "abox/142-gift-cards", commits: 1 } }] }], [4, { stage: "run_finished", verdict: "delivered" }]),

  // A project's run that changes two of its repositories: a draft for each.
  both: story({ id: "r-163", ref: "#163", title: "Refund an order from its page", repo: "acme/web", project: "shop", kind: "run", type: "feature", cost: 1.37 },
    ...BEGIN, [1, { stage: "memory", recalled: 2 }], [1, look("triage", "src/checkout/done.tsx")], [2, inside("acme/api", look("triage", "src/orders/refund.go"))],
    [2, off("triage")], [15, { stage: "build_started" }], [1, on("lead", LARGE)], [4, inside("acme/api", look("lead", "src/orders/refund.go"))], [4, look("lead", "src/checkout/done.tsx")], [5, off("lead", "idle")],
    [1, on("builder", LARGE)], [0, on("builder", LARGE, 1)], [24, inside("acme/api", edit("src/orders/refund.go", 38, 11))], [20, add("src/checkout/refund.tsx", 71, 1)], [18, inside("acme/api", edit("src/http/router.go", 6, 0))],
    [22, edit("src/checkout/done.tsx", 14, 3, 1)], [21, inside("acme/api", edit("test/refund_test.go", 42, 4))], [16, edit("README.md", 5, 1, 1)], [12, inside("acme/api", edit("README.md", 9, 2))], [24, off("builder")], [0, off("builder", "done", 1)],
    [2, on("reviewer", LARGE)], [6, inside("acme/api", look("reviewer", "src/orders/refund.go"))], [7, look("reviewer", "src/checkout/refund.tsx")], [6, { stage: "review", verdict: "approved" }], [1, off("reviewer")],
    ...PASS, [2, { stage: "delivery", changes: [{ change: { ref: "#164", what: "draft", branch: "abox/163-refunds", commits: 1 } }, { repo: "acme/api", change: { ref: "#92", what: "draft", branch: "abox/163-refunds", commits: 1 } }] }], [4, { stage: "run_finished", verdict: "delivered" }]),

  fix: story({ id: "r-87", ref: "#87", title: "Totals off by a cent", repo: "acme/api", project: "shop", kind: "run", type: "bug", cost: 0.42 },
    ...BEGIN, [1, { stage: "memory", recalled: 1 }], [1, look("triage", "src/orders/totals.go")], [2, off("triage")],
    [14, { stage: "build_started" }], [1, on("lead", LARGE)], [4, look("lead", "src/orders/totals.go")], [6, off("lead", "idle")], [1, on("builder", LARGE)], [1, ask("service.example", "SERVICE_KEY")], [9, look("builder", "src/orders/money.go")], [14, look("builder", "src/orders/lines.go")],
    [15, edit("src/orders/money.go", 9, 4)], [12, edit("src/orders/totals.go", 6, 7)], [20, edit("test/totals_test.go", 28, 0)], [23, off("builder")],
    [1, on("reviewer", LARGE)], [6, look("reviewer", "src/orders/money.go")], [7, look("reviewer", "src/orders/totals.go")], [8, { stage: "review", verdict: "approved" }], [1, off("reviewer")],
    ...PASS, [2, { stage: "delivery", changes: [{ change: { ref: "#89", what: "draft", branch: "abox/87-totals", commits: 1 } }] }], [4, { stage: "run_finished", verdict: "delivered" }]),

  blocked: story({ id: "r-93", ref: "#93", title: "Move to the new payment API", repo: "acme/cli", project: null, kind: "run", type: "refactor", cost: 2.1 },
    ...BEGIN, [2, look("triage", "src/payments/client.go")], [2, off("triage")],
    [14, { stage: "build_started" }], [1, on("lead", LARGE)], [4, look("lead", "src/payments/charge.go")], [4, look("lead", "src/payments/webhook.go")], [3, off("lead", "idle")], [1, on("builder", LARGE)], [8, ask("service.example", "SERVICE_KEY")],
    [22, edit("src/payments/client.go", 61, 48)], [30, edit("src/payments/charge.go", 37, 52)], [28, edit("src/payments/webhook.go", 44, 31)], [18, del("src/payments/retry.go", 72)], [24, edit("src/orders/refund.go", 12, 10)], [22, edit("go.mod", 1, 1)], [30, off("builder")],
    [1, on("reviewer", LARGE)], [7, look("reviewer", "src/payments/charge.go")], [8, look("reviewer", "src/payments/webhook.go")], [6, { stage: "review", verdict: "approved" }], [1, off("reviewer")],
    ...CHECKS, [52, step("tests", "failed")], [1, { stage: "blocked", reason: "tests failed", class: "tests" }]),

  waiting: story({ id: "r-104", ref: "#104", title: "Show prices in two currencies", repo: "acme/app", project: null, kind: "run", type: "feature", cost: 0.31 },
    ...BEGIN, [2, look("triage", "src/ui/price.tsx")], [2, off("triage")],
    [14, { stage: "build_started" }], [1, on("lead", LARGE)], [4, look("lead", "src/ui/price.tsx")], [5, look("lead", "src/cart/format.ts")], [5, off("lead", "idle")], [1, { stage: "build_waiting", reason: "which currency first?" }]),

  plan: story({ id: "r-31", ref: "#31", title: "Split the network module", repo: "acme/infra", project: null, kind: "plan", cost: 0.66 },
    ...BEGIN, [2, look("triage", "modules/network/main.tf")], [2, off("triage")],
    [14, { stage: "build_started" }], [1, on("lead", LARGE)], [22, look("lead", "modules/network/main.tf")], [26, look("lead", "modules/network/rules.tf")], [24, look("lead", "envs/prod.tf")], [30, look("lead", "modules/network/peering.tf")], [22, add("PLAN.md", 74)], [8, off("lead")],
    [2, step("scan", "now")], [0, step("push", "next")], [3, step("scan", "ok")], [1, step("push", "now")], [4, step("push", "ok")], [2, { stage: "delivery", changes: [{ change: { ref: "#32", what: "draft", branch: "abox/31-plan", commits: 1 } }] }], [4, { stage: "run_finished", verdict: "delivered" }]),

  question: story({ id: "r-60", ref: "#60", title: "When is a refund final?", repo: "acme/docs", project: null, kind: "question", cost: 0.03 },
    [0, { stage: "run_started" }], [1, { stage: "explore_started" }], [1, on("explorer", SMALL)], [4, look("explorer", "guides/refunds.md")], [6, look("explorer", "reference/payments.md")], [5, look("explorer", "reference/events.md")], [7, off("explorer")],
    [1, { stage: "delivery", changes: [{ change: { ref: "#60", what: "answer", branch: null, commits: null } }] }], [2, { stage: "run_finished", verdict: "answered" }]),

  correction: story({ id: "r-151", ref: "#151", title: "Say why a card is refused", repo: "acme/web", project: "shop", kind: "correction", cost: 0.27 },
    [0, { stage: "run_started" }], [2, { stage: "correction_started" }], [1, on("lead", LARGE)], [12, look("lead", "src/checkout/errors.ts")], [9, off("lead", "idle")], [1, on("builder", LARGE)], [16, edit("src/checkout/errors.ts", 14, 3)], [14, edit("src/checkout/pay.tsx", 7, 2)], [12, off("builder")],
    [1, on("reviewer", LARGE)], [14, look("reviewer", "src/checkout/errors.ts")], [10, { stage: "review", verdict: "approved" }], [1, off("reviewer")],
    ...PASS, [2, { stage: "delivery", changes: [{ change: { ref: "#151", what: "draft", branch: "abox/142-gift-cards", commits: 2 } }] }], [4, { stage: "run_finished", verdict: "delivered" }]),

  cancelled: story({ id: "r-77", ref: "#77", title: "Rewrite the tax table", repo: "acme/web", project: "shop", kind: "run", type: "refactor", cost: 0.52 },
    ...BEGIN, [9, off("triage")], [1, { stage: "build_started" }], [1, on("lead", LARGE)], [22, look("lead", "src/cart/tax.ts")], [15, off("lead", "idle")],
    [1, on("builder", LARGE)], [24, edit("src/cart/tax.ts", 40, 66)], [18, edit("test/tax.test.ts", 22, 14)], [20, { stage: "cancelled" }]),
} satisfies Record<string, RunRecord>;
export type StoryName = keyof typeof STORIES;

const BRANCHES: Box["branches"] = Object.fromEntries(Object.keys(REPOS).map((name) => [name, "main"]));

const tapes = new Map<RunRecord, Tape>();
export function tape(name: StoryName): Tape {
  const record = STORIES[name];
  let known = tapes.get(record);
  if (!known) tapes.set(record, (known = tapeOf(record)));
  return known;
}

/** What a repository plays, one after another, for ever; `hold`: how long the picture stays on the last moment of each, `away`: how long there is no run and so no lane. */
interface Turn {
  plays: StoryName[];
  from: number;
  hold?: number;
  away?: number;
}
function turnAt({ plays, from, hold = REST, away = 5 }: Turn, clock: number): Run | null {
  const longOf = (name: StoryName): number => tape(name).length + hold + 2 * LANES + away;
  const all = plays.reduce((sum, name) => sum + longOf(name), 0);
  let t = (((clock + from) % all) + all) % all;
  for (const [n, name] of plays.entries()) {
    const long = longOf(name);
    if (t >= long) {
      t -= long;
      continue;
    }
    const over = t - tape(name).length - hold;
    const next = plays[(n + 1) % plays.length] as StoryName;
    // The lane is open while its run is there: it closes behind it, and opens before the next one comes.
    const [run, lane] = over < LANES + away ? [playedAt(tape(name), t, hold), 1 - over / LANES] : [runAt(tape(next), 0), 1 + (t - long) / LANES];
    return lane > 0 ? { ...run, moves: { ...run.moves, ...(lane < 1 ? { lane } : {}) } } : null;
  }
  return null;
}

/** No repository has two runs at a time, as on a box with its default limits. A session is beside the runs, whatever it works on. */
interface Cast {
  name: string;
  place: Place;
  /** With all its lanes open, and its sessions. */
  deep: number;
  memory: boolean;
  units: Unit[];
  turns: Turn[];
  sessions?: Box["sessions"];
  queue?: Box["queue"];
  today: number;
}
const alone = (...names: string[]): Unit[] => names.map((name) => ({ name, repos: [name] }));
const SHOP: Unit = { name: "shop", repos: ["acme/web", "acme/api"] };
/** They start apart, so that one lane opens or closes at a time and `office-pc` has three or four. */
const CAST: Cast[] = [
  { name: "vm-1", place: "here", deep: 10.2, memory: false, units: alone("acme/docs", "acme/infra"), today: 0.74, turns: [{ plays: ["question", "plan"], from: 4 }], sessions: [{ harness: "claude", repo: "acme/docs", project: null, seconds: 1260 }] },
  {
    name: "office-pc", place: "network", deep: 27.9, memory: true, units: [SHOP, ...alone("acme/cli", "acme/app", "acme/docs", "acme/infra")], today: 6.12,
    turns: [{ plays: ["feature", "correction"], from: 10 }, { plays: ["waiting"], from: 22, hold: 60 }, { plays: ["fix"], from: 9 }, { plays: ["blocked"], from: 59, hold: 40 }],
    sessions: [{ harness: "opencode", repo: "acme/api", project: "shop", seconds: 2820, calls: { host: "service.example", secret: "SERVICE_KEY" } }], queue: [{ ref: "#97", repo: "acme/api", title: "Refunds are sent twice", type: "bug" }, { ref: "#158", repo: "acme/web", title: "Plan a dark theme", type: "plan" }],
  },
  { name: "cloud-1", place: "cloud", deep: 11.4, memory: false, units: [SHOP, ...alone("acme/infra", "acme/docs")], today: 2.05, turns: [{ plays: ["plan", "question"], from: 0, away: 3 }, { plays: ["fix", "correction"], from: 40, away: 3 }] },
];

/** The three boxes at a moment of the picture's clock. */
export function worldAt(clock: number): World {
  return {
    client: "your laptop", host: "GitHub",
    boxes: CAST.map(({ name, place, deep, memory, units, turns, sessions = [], queue = [], today }) => ({
      name, place, state: "on", seen: null, deep, memory, units, sessions, queue, repos: REPOS, branches: BRANCHES, today,
      runs: turns.map((turn) => turnAt(turn, clock)).filter((run) => run !== null),
    })),
  };
}

/** One box with one run in it: the closest view. */
export const boxOf = (run: Run, more: Partial<Box> = {}): Box => ({
  name: "abox-01", place: "here", state: "on", seen: null, memory: true, units: [run.project === SHOP.name ? SHOP : { name: unitOf(run), repos: [run.repo] }], sessions: [], queue: [], repos: REPOS, branches: BRANCHES, today: run.cost, runs: [run], ...(run.real ? { real: true } : {}), ...more,
});
