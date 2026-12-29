// A box's answers as its web server gives them today (`GET /api/live`, `LiveView`), four of them some seconds apart, with
// invented names: what the live figure is drawn from.
import type { LiveFacts } from "../adapt.ts";
import { REPOS } from "../stories.ts";

const T = Date.parse("2026-12-25T10:00:00Z");
const ts = (s: number): string => new Date(T + s * 1000).toISOString();
const agent = (name: string, state: "active" | "idle" | "done", since: number) => ({ session: `ses_${name}`, agent: name, parent: name === "lead" || name === "triage" ? null : "ses_lead", model: "a-model", state, started_at: ts(since), cost_usd: 0.01 });
const call = (s: number, who: string, name: string, path: string) => ({ ts: ts(s), run_id: "live-1", session: `ses_${who}`, agent: who, kind: "tool", name, member: "acme/web", path });
// The trail's lines of the run's files: the repository's own once, and then each time what changed.
const tree = { ts: ts(5), run_id: "live-1", session: "", agent: null, kind: "tree", member: "acme/web", paths: REPOS["acme/web"]?.paths, more: 212 };
const files = (s: number, ...some: [path: string, how: string, added: number, removed: number][]) => ({ ...tree, ts: ts(s), kind: "files", paths: undefined, more: 0, files: some.map(([path, how, added, removed]) => ({ path, how, added, removed })) });
const wrote = [files(45, ["src/cart/total.ts", "edited", 6, 2]), files(58, ["src/cart/total.ts", "edited", 18, 4], ["src/cart/total.test.ts", "added", 31, 0]), files(190, ["src/cart/store.ts", "edited", 9, 1])];
const run = { title: "Show the tax in the cart's total", type: "feature" as const, run_id: "live-1", source: "github", thread: "acme/web#12", repo: "acme/web", project: "shop", change: null, started_at: ts(0), waiting: null, slot: 0 };
const other = { ...run, title: "Refunds are sent twice", type: "bug" as const, run_id: "live-2", thread: "acme/api#8", repo: "acme/api", phase: "waiting", step: null, cost_usd: 0.09, review_rounds: 0, waiting: "run #7 is changing `src/orders`", slot: 1, agents: [] };

/** What the box says around its runs: the counts of its secrets proxy, and a person's session. */
const around = (count: number) => ({ requests: count ? [{ secret: "SERVICE_KEY", host: "service.example", minute: ts(0), count }] : [] });
const sessions = [{ harness: "OpenCode", repo: "acme/api", started_at: ts(30) }];

export const ANSWERS: { at: number; live: LiveFacts }[] = [
  { at: T + 8_000, live: { ...around(0), records: [tree, call(6, "triage", "read", "src/cart/total.ts")], runs: [{ ...run, phase: "triaging", step: null, cost_usd: 0.01, review_rounds: 0, agents: [agent("triage", "active", 4)] }, other] } },
  { at: T + 60_000, live: { ...around(1), sessions, records: [tree, ...wrote.slice(0, 2), call(40, "builder", "read", "src/cart/store.ts"), call(58, "builder", "edit", "src/cart/total.ts")], runs: [{ ...run, phase: "building", step: null, cost_usd: 0.12, review_rounds: 0, agents: [agent("lead", "active", 23), agent("builder", "active", 34)] }, other] } },
  { at: T + 210_000, live: { ...around(3), sessions, records: [tree, ...wrote, call(205, "reviewer", "read", "src/cart/total.ts")], runs: [{ ...run, phase: "building", step: null, cost_usd: 0.31, review_rounds: 1, agents: [agent("lead", "active", 23), agent("builder", "done", 34), agent("reviewer", "active", 200)] }, other] } },
  { at: T + 230_000, live: { ...around(3), records: [tree, ...wrote], runs: [{ ...run, phase: "delivering", step: "delivering", cost_usd: 0.33, review_rounds: 1, agents: [] }, other] } },
];
