#!/usr/bin/env tsx
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { parseArgs } from "node:util";

import { parseConfig } from "../src/config.js";
import type { LedgerStage } from "../src/contracts.js";
import { Ledger } from "../src/ledger.js";
import { agentsOf as agentsStatus, writeStatus, type StatusDoc } from "../src/state.js";
import { TrailWriter } from "../src/run/trail.js";
import type { DeliveryStep } from "../src/run/verify.js";
import { classifyBlock, NO_CHANGES_REASON, REVIEW_LIMIT_REASON, STOPPED_BY_USER } from "../src/run/blockclass.js";
import { fakeOpenCode, leadInProgress, trailFixture as fixture, type FakeOpenCode, type Msg } from "../../extensions/opencode/test/trail-fake.ts";
import { trailSessions } from "../test/transcripts.js";

// The captured run is OpenCode's (its messages, read through its adapter as the box reads them): the seeder scales and
// shifts OpenCode's own shapes, so it reads them from the extension's tests (fixtures/README.md there).

/**
 * Development only (not shipped). Writes a realistic state directory for the web server: 60 days of runs over three
 * repositories with every outcome and blocked class, and trails written by the real `TrailWriter` over the captured
 * fixtures, so a seeded trail cannot drift from a real one. Deterministic: the same `--now` and `--seed` give the same
 * bytes; `--follow` keeps appending to the running run's trail.
 */

const MINUTE = 60_000;
const HOUR = 3_600_000;
const DAY = 86_400_000;
const REPOS = ["acme/web", "acme/api", "acme/docs"] as const;
const AUTHORS = ["alice", "bob", "carol", "dave"] as const;
const TITLES = [
  "Add dark mode toggle to the settings page",
  "Fix pagination off-by-one on the orders list",
  "Rate-limit the login endpoint",
  "Document the retry policy in the README",
  "Upgrade the date library and fix the deprecations",
  "The export button does nothing on Safari",
  "Add a health check endpoint",
  "Cache the product catalogue for five minutes",
  "Typo in the onboarding email template",
  "Make the CSV importer accept semicolons",
  "Remove the unused feature flags",
  "Add an index on orders.customer_id",
  "Return 404 instead of 500 for unknown slugs",
  "Translate the checkout errors into German",
  "Flaky test: payments retry waits for the clock",
  "Expose build info in the footer",
  "Write the migration for the new address fields",
  "Stop logging full request bodies",
  "Add keyboard shortcuts to the search box",
  "Speed up the nightly report query",
];
const PLAN_STEPS = ["Read the failing code path", "Write a failing test", "Make the smallest change that fixes it", "Run the whole suite", "Summarise what changed"];

const BLOCKS: Array<{ class: string; reason: string; phase: "triage" | "build"; sessions: Agent[] }> = [
  { class: "tests", reason: "tests failed: npm test exited with code 1 (3 failing)", phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "review-limit", reason: `${REVIEW_LIMIT_REASON}: 3 rounds, the reviewer still asks for changes`, phase: "build", sessions: ["triage", "lead", "builder", "reviewer"] },
  { class: "stopped", reason: STOPPED_BY_USER, phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "budget-run", reason: "run budget reached: this run spent $2.03, over the limit of $2.00 (`limits.max_cost_per_run_usd`).", phase: "build", sessions: ["triage", "lead", "builder", "reviewer"] },
  { class: "budget-day", reason: "daily budget reached: $15.10 of $15.00 spent today (UTC), so this run was stopped (`limits.max_cost_per_day_usd`). The budget resets at 00:00 UTC.", phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "provider-auth", reason: "session failed: ProviderAuthError (HTTP 401): invalid api key", phase: "triage", sessions: ["triage"] },
  { class: "provider-quota", reason: "session failed: APIError (HTTP 402): insufficient balance", phase: "build", sessions: ["triage", "lead"] },
  { class: "provider-rate-limit", reason: "session failed: APIError (HTTP 429): too many requests", phase: "build", sessions: ["triage", "lead"] },
  { class: "provider-unavailable", reason: "session failed: APIError (HTTP 529): overloaded", phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "timeout", reason: "timed out after 45 minutes in build", phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "permission", reason: "permission request rejected: shell `sudo apt-get install`", phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "no-changes", reason: NO_CHANGES_REASON, phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "secret", reason: "the diff or summary contains a credential-looking value (a line in config/app.ini)", phase: "build", sessions: ["triage", "lead", "builder"] },
  { class: "push", reason: "push failed: remote rejected the update (protected branch)", phase: "build", sessions: ["triage", "lead", "builder", "reviewer"] },
  { class: "setup", reason: "setup failed: npm ci exited with code 1", phase: "build", sessions: ["triage", "lead"] },
  { class: "workspace", reason: "could not start triage: the clone has local changes", phase: "triage", sessions: [] },
  { class: "other", reason: "triage output was not a valid verdict: unexpected end of JSON input", phase: "triage", sessions: ["triage"] },
];

type Agent = "triage" | "lead" | "builder" | "reviewer";
type Shape =
  | { kind: "delivered" }
  | { kind: "correction" }
  | { kind: "blocked"; block: (typeof BLOCKS)[number] }
  | { kind: "verdict"; verdict: "needs-info" | "needs-info-exhausted" | "answered" }
  | { kind: "closed" }
  | { kind: "terminal"; verdict: "change-merged" | "change-closed" }
  | { kind: "released" }
  | { kind: "running" };

type TrailMode = "full" | "none" | "capped" | "errors";

interface Plan {
  id: string;
  repo: string;
  issue: number;
  start: number;
  shape: Shape;
  trigger: string;
  title: string;
  trail: TrailMode;
  cost: number;
  unpriced: boolean;
  alt: boolean;
  tag: string | null;
  pr: number | null;
}

interface Event {
  ts: string;
  run_id: string;
  source: string;
  thread: string;
  repo: string;
  stage: LedgerStage;
  [key: string]: unknown;
}

function generator(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

class Random {
  private next: () => number;
  constructor(seed: number) {
    this.next = generator(seed);
  }
  float(): number {
    return this.next();
  }
  int(min: number, max: number): number {
    return min + Math.floor(this.next() * (max - min + 1));
  }
  chance(p: number): boolean {
    return this.next() < p;
  }
  pick<T>(items: readonly T[]): T {
    return items[this.int(0, items.length - 1)] as T;
  }
  hex(length: number): string {
    let out = "";
    while (out.length < length) out += this.int(0, 15).toString(16);
    return out;
  }
  weighted<T>(items: ReadonlyArray<readonly [T, number]>): T {
    const total = items.reduce((sum, [, weight]) => sum + weight, 0);
    let at = this.next() * total;
    for (const [item, weight] of items) {
      at -= weight;
      if (at < 0) return item;
    }
    return (items[items.length - 1] as readonly [T, number])[0];
  }
}

const iso = (ms: number): string => new Date(ms).toISOString();
const round6 = (n: number): number => Math.round(n * 1e6) / 1e6;

const runIdOf = (ms: number, r: Random): string => `${iso(ms).replace(/[-:.TZ]/g, "")}-${r.hex(8)}`;

interface SessionPlan {
  id: string;
  agent: Agent;
  parent: string | null;
  model: string;
  messages: Msg[];
  first: number;
  last: number;
}

function mapTimes(value: unknown, map: (t: number) => number): void {
  if (Array.isArray(value)) value.forEach((item) => mapTimes(item, map));
  else if (value && typeof value === "object") {
    const record = value as Record<string, unknown>;
    for (const key of Object.keys(record)) {
      const inner = record[key];
      if (key === "time" && inner && typeof inner === "object") {
        const times = inner as Record<string, number>;
        for (const name of Object.keys(times)) if (typeof times[name] === "number") times[name] = Math.round(map(times[name] as number));
      } else mapTimes(inner, map);
    }
  }
}

const timesOf = (messages: Msg[]): number[] => {
  const out: number[] = [];
  mapTimes(structuredClone(messages), (t) => (out.push(t), t));
  return out;
};

function scaleUsage(messages: Msg[], factor: number, free: boolean): void {
  for (const message of messages) {
    if (message.type !== "assistant") continue;
    message.cost = free ? 0 : round6(Number(message.cost ?? 0) * factor);
    const tokens = message.tokens as { input?: number; output?: number; reasoning?: number; cache?: { read?: number; write?: number } } | undefined;
    if (tokens) {
      tokens.input = Math.round((tokens.input ?? 0) * factor);
      tokens.output = Math.round((tokens.output ?? 0) * factor);
      tokens.reasoning = Math.round((tokens.reasoning ?? 0) * factor);
      if (tokens.cache) {
        tokens.cache.read = Math.round((tokens.cache.read ?? 0) * factor);
        tokens.cache.write = Math.round((tokens.cache.write ?? 0) * factor);
      }
    }
  }
}

const costOf = (messages: Msg[]): number => messages.reduce((sum, m) => sum + (m.type === "assistant" ? Number(m.cost ?? 0) : 0), 0);
const tokensOf = (messages: Msg[]): { input: number; output: number } =>
  messages.reduce<{ input: number; output: number }>(
    (sum, m) => (m.type === "assistant" ? { input: sum.input + Number((m.tokens as { input?: number } | undefined)?.input ?? 0), output: sum.output + Number((m.tokens as { output?: number } | undefined)?.output ?? 0) } : sum),
    { input: 0, output: 0 },
  );

const tokenKinds = (messages: Msg[]): { input: number; output: number; reasoning: number; cache_read: number; cache_write: number } => {
  const sum = { input: 0, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 };
  for (const m of messages) {
    if (m.type !== "assistant") continue;
    const t = m.tokens as { input?: number; output?: number; reasoning?: number; cache?: { read?: number; write?: number } } | undefined;
    sum.input += Number(t?.input ?? 0);
    sum.output += Number(t?.output ?? 0);
    sum.reasoning += Number(t?.reasoning ?? 0);
    sum.cache_read += Number(t?.cache?.read ?? 0);
    sum.cache_write += Number(t?.cache?.write ?? 0);
  }
  return sum;
};

function injectErrors(messages: Msg[]): void {
  let tools = 0;
  for (const message of messages) {
    if (message.type === "assistant") {
      for (const part of message.content as Array<Record<string, any>>) {
        if (part.type === "tool" && tools++ === 1) {
          part.state = { status: "error", input: part.state.input, error: { type: "ToolError", message: "command failed: exit status 2: /bin/sh: ./scripts/build: No such file or directory" } };
        }
      }
    }
  }
  const assistants = messages.filter((m) => m.type === "assistant");
  const last = assistants[assistants.length - 1];
  if (last) {
    last.error = { type: "APIError", message: "overloaded, please retry later", status: 529 };
    last.finish = "error";
  }
  const idle = messages.filter((m) => m.type === "idle").pop();
  if (idle) {
    idle.outcome = "failed";
    idle.error = { type: "APIError", message: "overloaded, please retry later", status: 529 };
  }
}

function buildSessions(plan: Plan, agents: readonly Agent[], r: Random, stretch: number, anchorEnd: number | null): SessionPlan[] {
  const listed = trailSessions();
  const idOf = (agent: Agent): (typeof listed)[number] => {
    const found = listed.find((s) => s.agent === agent);
    if (!found) throw new Error(`no fixture session for ${agent}`);
    return found;
  };
  const suffix = new Map<string, string>();
  const remap = (text: string): string =>
    text.replace(/\b(ses|msg)_([A-Za-z0-9]+)/g, (whole, kind: string, rest: string) => {
      const hit = suffix.get(whole);
      if (hit) return hit;
      const next = `${kind}_${rest.slice(0, Math.max(4, rest.length - 8))}${r.hex(8)}`;
      suffix.set(whole, next);
      return next;
    });

  const raw = agents.map((agent) => ({ agent, info: idOf(agent), messages: plan.shape.kind === "running" && agent === "lead" ? leadInProgress() : fixture(agent) }));
  const all = raw.flatMap((entry) => timesOf(entry.messages));
  const origin = Math.min(...all);
  const lastOriginal = Math.max(...all);
  const factor = Math.max(0.2, plan.cost / Math.max(1e-9, raw.reduce((sum, entry) => sum + costOf(entry.messages), 0)));
  const map = (t: number): number => (anchorEnd === null ? plan.start + 6_000 + (t - origin) * stretch : anchorEnd - (lastOriginal - t));
  return raw.map(({ agent, info, messages }) => {
    mapTimes(messages, map);
    scaleUsage(messages, factor, plan.unpriced);
    if (plan.trail === "errors" && agent === "builder") injectErrors(messages);
    const text = remap(JSON.stringify(messages));
    const remapped = JSON.parse(text) as Msg[];
    const times = timesOf(remapped);
    return {
      id: remap(info.id),
      agent,
      parent: info.parent === null ? null : remap(info.parent),
      model: plan.alt ? (agent === "builder" ? "zai/glm-4.6-flash" : "zai/glm-4.6") : plan.unpriced ? "zai/glm-5" : info.model,
      messages: remapped,
      first: Math.min(...times),
      last: Math.max(...times),
    };
  });
}

/** Where the fixtures' run worked: its files are the seeded repository's. */
const treeOf = ({ repo }: Plan) => ({ dir: "/home/abox/workspace/acme__web", members: [{ repo, folder: "" }] });

const sessionRows = (sessions: SessionPlan[], plan: Plan): Array<Record<string, unknown>> =>
  sessions.map((s) => ({
    id: s.id,
    agent: s.agent,
    parent: s.parent,
    model: s.model,
    ...(plan.alt && s.agent === "lead" ? { variant: "high" } : {}),
    started_at: iso(s.first),
    ended_at: iso(s.last),
    cost_usd: round6(costOf(s.messages)),
    tokens: tokenKinds(s.messages),
    ...(plan.unpriced && tokensOf(s.messages).input > 0 ? { unpriced: true } : {}),
  }));

interface SeedDiff {
  paths: string[];
  text: string;
  files: number;
  added: number;
  removed: number;
}

const FILES: Record<string, string[]> = {
  "acme/web": ["src/pages/Settings.tsx", "src/pages/Settings.test.tsx", "src/lib/api.ts", "src/styles/theme.css", "README.md"],
  "acme/api": ["app/routes/orders.py", "app/routes/test_orders.py", "app/models.py", "migrations/0042_address.py", "docs/api.md"],
  "acme/docs": ["docs/retry-policy.md", "docs/index.md", "mkdocs.yml", "docs/onboarding.md"],
};

function lineOf(path: string, text: string): string {
  if (/\.(py|ya?ml)$/.test(path)) return `# ${text}`;
  if (/\.md$/.test(path)) return text;
  if (/\.css$/.test(path)) return `/* ${text} */`;
  return `// ${text}`;
}

function diffOf(plan: Plan, r: Random): SeedDiff {
  const pool = FILES[plan.repo] ?? FILES["acme/web"] ?? [];
  const from = r.int(0, pool.length - 1);
  const count = r.int(1, Math.min(4, pool.length));
  const paths = Array.from({ length: count }, (_, i) => pool[(from + i) % pool.length] as string);
  const subject = plan.title.toLowerCase();
  let added = 0;
  let removed = 0;
  const sections = paths.map((path, i) => {
    const fresh = i === count - 1 && count > 1 && r.chance(0.3);
    const plus = r.int(2, 14);
    const minus = fresh ? 0 : r.int(0, 6);
    added += plus;
    removed += minus;
    const at = r.int(3, 120);
    const gone = Array.from({ length: minus }, (_, k) => `-${lineOf(path, `the old behaviour, line ${k + 1}`)}`);
    const made = Array.from({ length: plus }, (_, k) => `+${lineOf(path, `${subject}: ${k + 1}`)}`);
    return fresh
      ? [`diff --git a/${path} b/${path}`, "new file mode 100644", `index 0000000..${r.hex(7)}`, "--- /dev/null", `+++ b/${path}`, `@@ -0,0 +1,${plus} @@`, ...made]
      : [
          `diff --git a/${path} b/${path}`,
          `index ${r.hex(7)}..${r.hex(7)} 100644`,
          `--- a/${path}`,
          `+++ b/${path}`,
          `@@ -${at},${minus + 3} +${at},${plus + 3} @@`,
          ` ${lineOf(path, "unchanged above")}`,
          ...gone,
          ...made,
          ` ${lineOf(path, "unchanged below")}`,
          ` ${lineOf(path, "unchanged, the end of the hunk")}`,
        ];
  });
  return { paths, text: `${sections.flat().join("\n")}\n`, files: count, added, removed };
}

const STEP_MS: Record<DeliveryStep, readonly [number, number]> = {
  export: [700, 3_000],
  tests: [12_000, 150_000],
  scan: [150, 900],
  push: [1_500, 6_000],
  change: [800, 2_500],
};

function ledgerEvents(plan: Plan, sessions: SessionPlan[], r: Random, diff: SeedDiff | null): Event[] {
  const base = { run_id: plan.id, source: "github", thread: `${plan.repo}#${plan.issue}`, repo: plan.repo };
  const out: Event[] = [];
  const at = (ms: number, stage: LedgerStage, fields: Record<string, unknown>): void => {
    out.push({ ts: iso(ms), ...base, stage, ...fields });
  };
  let testsMs = r.int(...STEP_MS.tests);
  const steps = (from: number, ran: Array<readonly [DeliveryStep, "ok" | "failed"]>): number => {
    let t = from;
    for (const [step, outcome] of ran) {
      const ms = step === "tests" ? testsMs : r.int(...STEP_MS[step]);
      at(t, "step", { step, phase: "start" });
      t += ms;
      at(t, "step", { step, phase: "end", ms, outcome });
      t += 40;
    }
    return t;
  };
  const delivered = (): Record<string, unknown> =>
    !diff ? {} : { paths: diff.paths, diff: { files: diff.files, added: diff.added, removed: diff.removed, stored: true } };
  const timed = (code: number): Array<Record<string, unknown>> => [{ command: "npm test", code, ms: testsMs - r.int(80, 400) }];
  const triage = sessions.find((s) => s.agent === "triage");
  const lead = sessions.find((s) => s.agent === "lead");
  const builder = sessions.find((s) => s.agent === "builder");
  const reviewer = sessions.find((s) => s.agent === "reviewer");
  const total = round6(sessions.reduce((sum, s) => sum + costOf(s.messages), 0));
  const ledgerCost = (rounds: number, verdict: string | null): Record<string, unknown> => ({
    cost_total_usd: total,
    sessions: sessionRows(sessions, plan),
    ...(plan.unpriced ? { cost_unpriced: true } : {}),
    ...(reviewer ? { review_rounds: rounds, last_review_verdict: verdict } : {}),
  });
  const usage = (s: SessionPlan | undefined): Record<string, unknown> => ({ cost_usd: round6(s ? costOf(s.messages) : 0), tokens: s ? tokensOf(s.messages) : { input: 0, output: 0 } });
  const branch = `agent/issue-${plan.issue}-${plan.title.toLowerCase().replace(/[^a-z0-9]+/g, "-").slice(0, 30)}`;
  const trigger = { ref: String(1_000_000 + r.int(0, 999_999)), author: plan.trigger };
  const model = (s: SessionPlan | undefined): string => s?.model ?? "deepseek/deepseek-flash";
  const end = Math.max(plan.start + MINUTE, ...sessions.map((s) => s.last));
  const shape = plan.shape;
  const pr = `${plan.repo}#${plan.pr ?? 0}`;
  const url = `https://github.com/${plan.repo}/pull/${plan.pr ?? 0}`;
  const gate = timed(0);
  const buildAt = lead ? lead.first : plan.start + 40_000;

  if (shape.kind === "correction") {
    at(plan.start, "run_started", { title: plan.title, thread_url: `https://github.com/${plan.repo}/issues/${plan.issue}`, branch, base: "main", change: pr, correction: true, trigger });
    at(plan.start + 8_000, "correction_started", { session: lead?.id ?? "", change: pr, branch, model: model(lead), comments: [{ id: Number(trigger.ref), source: "review", author: plan.trigger }] });
    const done = steps(end + 1_000, [["export", "ok"], ["tests", "ok"], ["scan", "ok"], ["push", "ok"]]);
    at(done + 1_000, "tests", { status: "passed", validation: gate });
    at(done + 4_000, "correction_delivery", { status: "delivered", change: pr, change_url: url, validation: gate, ...delivered(), ...usage(lead) });
    at(done + 5_000, "run_finished", { verdict: "delivered", change: pr, ...usage(lead), ...ledgerCost(r.int(1, 2), "approve") });
    return out;
  }

  at(plan.start, "run_started", { title: plan.title, thread_url: `https://github.com/${plan.repo}/issues/${plan.issue}`, branch, base: "main", triage_rounds: 1, re_triage: false, trigger });
  if (shape.kind === "released") {
    at(plan.start + 40_000, "claim_released", { phase: "triage", reason: "the issue was closed before triage finished" });
    return out;
  }
  if (shape.kind === "blocked" && shape.block.class === "workspace") {
    at(plan.start + 3_000, "blocked", { phase: "triage", reason: shape.block.reason, class: classifyBlock(shape.block.reason), cost_total_usd: 0, sessions: [] });
    return out;
  }
  at(triage ? triage.first - 2_000 : plan.start + 5_000, "triage_started", { session: triage?.id ?? "", model: model(triage), triage_rounds: 1, re_triage: false });

  if (shape.kind === "verdict") {
    const exhausted = shape.verdict === "needs-info-exhausted";
    at(triage ? triage.last + 1_000 : plan.start + 30_000, "triage_verdict", { actionable: false, confidence: 0.4, risk: "low", plan: [], triage_rounds: exhausted ? 3 : 1, ...usage(triage) });
    at(triage ? triage.last + 2_000 : plan.start + 31_000, "run_finished", { verdict: shape.verdict, triage_rounds: exhausted ? 3 : 1, ...usage(triage) });
    return out;
  }
  if (shape.kind === "closed") {
    at(triage ? triage.last + 3_000 : plan.start + 30_000, "thread_closed", { phase: "triage" });
    at(triage ? triage.last + 4_000 : plan.start + 31_000, "run_finished", { verdict: "thread-closed", ...usage(triage) });
    return out;
  }
  if (shape.kind === "blocked" && shape.block.phase === "triage") {
    at(triage ? triage.last + 2_000 : plan.start + 30_000, "blocked", {
      phase: "triage",
      reason: shape.block.reason,
      class: classifyBlock(shape.block.reason),
      cost_total_usd: round6(costOf(triage?.messages ?? [])),
      sessions: sessionRows(sessions, plan),
      ...(plan.unpriced ? { cost_unpriced: true } : {}),
    });
    return out;
  }

  at(triage ? triage.last + 1_000 : plan.start + 30_000, "triage_verdict", {
    actionable: true,
    confidence: round6(0.6 + r.float() * 0.35),
    risk: r.pick(["low", "low", "medium", "high"]),
    plan: PLAN_STEPS.slice(0, r.int(2, 5)),
    triage_rounds: 1,
    ...usage(triage),
  });
  at(buildAt, "build_started", { session: lead?.id ?? "", model: model(lead), branch });

  if (shape.kind === "running") return out;
  const finish = builder ? Math.max(builder.last, reviewer?.last ?? 0, lead?.last ?? 0) : end;

  if (shape.kind === "blocked") {
    const block = shape.block;
    const ran: Record<string, Array<readonly [DeliveryStep, "ok" | "failed"]>> = {
      tests: [["export", "ok"], ["tests", "failed"]],
      "no-changes": [["export", "ok"]],
      secret: [["export", "ok"], ["tests", "ok"], ["scan", "failed"]],
      push: [["export", "ok"], ["tests", "ok"], ["scan", "ok"], ["push", "failed"]],
    };
    let stopped = finish;
    if (ran[block.class]) {
      stopped = steps(finish + 1_000, ran[block.class] ?? []);
      at(stopped + 200, "delivery", { status: "blocked", reason: block.reason, validation: block.class === "tests" ? timed(1) : [] });
    }
    const reviewLimit = block.class === "review-limit" ? "stopped" : null;
    at(stopped + 1_200, "blocked", {
      phase: block.phase,
      reason: block.reason,
      class: classifyBlock(block.reason),
      cost_total_usd: total,
      sessions: sessionRows(sessions, plan),
      ...(plan.unpriced ? { cost_unpriced: true } : {}),
      ...(reviewer ? { review_rounds: 3, last_review_verdict: "changes_requested" } : {}),
      ...(reviewLimit ? { review_limit: reviewLimit } : {}),
    });
    return out;
  }

  const rounds = reviewer ? r.int(1, 3) : 0;
  const verdict = rounds > 0 ? "approve" : null;
  if (shape.kind === "terminal") {
    at(finish + 3_000, "run_finished", { verdict: shape.verdict, change: pr, ...usage(lead), ...ledgerCost(rounds, verdict) });
    return out;
  }
  const done = steps(finish + 1_000, [["export", "ok"], ["tests", "ok"], ["scan", "ok"], ["push", "ok"], ["change", "ok"]]);
  at(done + 200, "tests", { status: "passed", validation: gate });
  at(done + 1_200, "delivery", { status: "delivered", change: pr, change_url: url, validation: gate, high_risk: false, ...delivered(), ...usage(lead), ...ledgerCost(rounds, verdict) });
  at(done + 2_200, "run_finished", { verdict: "delivered", change: pr, ...usage(lead), ...ledgerCost(rounds, verdict) });
  return out;
}

function agentsOf(shape: Shape): Agent[] {
  switch (shape.kind) {
    case "blocked":
      return shape.block.sessions;
    case "verdict":
    case "closed":
      return ["triage"];
    case "released":
      return [];
    case "correction":
      return ["lead", "builder"];
    case "running":
      return ["triage", "lead"];
    default:
      return ["triage", "lead", "builder", "reviewer"];
  }
}

function planRuns(now: number, days: number, r: Random): Plan[] {
  const plans: Plan[] = [];
  const nextIssue = new Map<string, number>(REPOS.map((repo, i) => [repo, 100 + i * 40]));
  const issueOf = (repo: string): number => {
    const n = (nextIssue.get(repo) ?? 100) + r.int(1, 4);
    nextIssue.set(repo, n);
    return n;
  };
  let blockedSoFar = 0;
  let prNumber = 200;
  const today = Math.floor(now / DAY) * DAY;
  const shapeFor = (): Shape => {
    const kind = r.weighted<string>([
      ["delivered", 52],
      ["blocked", 20],
      ["correction", 5],
      ["needs-info", 6],
      ["exhausted", 2],
      ["answered", 4],
      ["closed", 3],
      ["merged", 2],
      ["change-closed", 1],
      ["released", 4],
    ]);
    switch (kind) {
      case "blocked": {
        const block = blockedSoFar < BLOCKS.length ? (BLOCKS[blockedSoFar] as (typeof BLOCKS)[number]) : r.weighted(BLOCKS.map((b) => [b, ["tests", "review-limit"].includes(b.class) ? 6 : b.class.startsWith("provider") ? 2 : 1] as const));
        blockedSoFar += 1;
        return { kind: "blocked", block };
      }
      case "correction":
        return { kind: "correction" };
      case "needs-info":
        return { kind: "verdict", verdict: "needs-info" };
      case "exhausted":
        return { kind: "verdict", verdict: "needs-info-exhausted" };
      case "answered":
        return { kind: "verdict", verdict: "answered" };
      case "closed":
        return { kind: "closed" };
      case "merged":
        return { kind: "terminal", verdict: "change-merged" };
      case "change-closed":
        return { kind: "terminal", verdict: "change-closed" };
      case "released":
        return { kind: "released" };
      default:
        return { kind: "delivered" };
    }
  };
  const make = (start: number, shape: Shape, repo: string, issue: number, title: string, pr: number | null): Plan => ({
    id: runIdOf(start, r),
    repo,
    issue,
    start,
    shape,
    trigger: r.pick(AUTHORS),
    title,
    trail: "full",
    cost: round6(shape.kind === "blocked" && shape.block.class.startsWith("budget") ? 2 + r.float() * 0.2 : 0.04 + Math.pow(r.float(), 2.2) * 1.1),
    unpriced: false,
    alt: r.chance(0.18),
    tag: null,
    pr,
  });

  for (let d = days - 1; d >= 0; d -= 1) {
    const dayStart = today - d * DAY;
    const weekday = new Date(dayStart).getUTCDay();
    const count = weekday === 0 || weekday === 6 ? r.int(0, 2) : r.int(2, 7);
    for (let i = 0; i < count; i += 1) {
      const start = dayStart + 7 * HOUR + r.int(0, 11 * 60) * MINUTE + r.int(0, 59) * 1000;
      if (start > now - 40 * MINUTE) continue;
      const repo = r.pick(REPOS);
      const shape = shapeFor();
      const plan = make(start, shape, repo, issueOf(repo), r.pick(TITLES), shape.kind === "delivered" || shape.kind === "terminal" || shape.kind === "correction" ? ++prNumber : null);
      plans.push(plan);
      if (shape.kind === "blocked" && r.chance(0.4)) {
        const retry = start + r.int(2, 30) * HOUR;
        if (retry < now - 40 * MINUTE) plans.push({ ...make(retry, { kind: "delivered" }, repo, plan.issue, plan.title, ++prNumber), trigger: plan.trigger });
      }
      if (shape.kind === "delivered" && r.chance(0.12)) {
        const fix = start + r.int(3, 40) * HOUR;
        if (fix < now - 40 * MINUTE) plans.push(make(fix, { kind: "correction" }, repo, plan.issue, plan.title, plan.pr));
      }
    }
  }
  plans.sort((a, b) => a.start - b.start);

  // the retention window (30 days) prunes older trails
  const horizon = now - 30 * DAY;
  for (const plan of plans) if (plan.start < horizon || plan.shape.kind === "released" || (plan.shape.kind === "blocked" && plan.shape.block.class === "workspace")) plan.trail = "none";

  const recent = plans.filter((p) => p.start >= horizon && p.shape.kind === "delivered");
  const tag = (plan: Plan | undefined, label: string, change: (plan: Plan) => void): void => {
    if (!plan || plan.tag) return;
    plan.tag = label;
    change(plan);
  };
  tag(recent[recent.length - 3], "no trail", (p) => (p.trail = "none"));
  tag(recent[recent.length - 5], "run-capped trail", (p) => (p.trail = "capped"));
  tag(recent[recent.length - 7], "unpriced model", (p) => (p.unpriced = true));
  const error = plans.filter((p) => p.start >= horizon && p.shape.kind === "blocked" && p.shape.block.sessions.includes("builder")).pop();
  tag(error, "trail with errors", (p) => (p.trail = "errors"));

  const running = make(now - 4 * MINUTE, { kind: "running" }, "acme/web", issueOf("acme/web"), "Add a retry button to failed imports", null);
  running.tag = "running";
  running.cost = 0.12;
  plans.push(running);
  return plans;
}

interface SeedOptions {
  dir: string;
  now: number;
  days?: number;
  seed?: number;
}

interface RunningRun {
  plan: Plan;
  fake: FakeOpenCode;
  writer: TrailWriter;
  sessions: SessionPlan[];
  spend: number;
}

export interface SeedSummary {
  stateDir: string;
  runs: number;
  trails: number;
  outcomes: Record<string, number>;
  blockedClasses: string[];
  tags: Record<string, string>;
  running: RunningRun | null;
}

/** What the box sees of a run's files: its repository's own, and the first `n` of the ones it changes. */
function noteFiles(writer: TrailWriter, { id, repo, issue }: Plan, n: number, paths = FILES[repo] ?? []): void {
  const tree = { paths: [...(FILES[repo] ?? []), ...Array.from({ length: 24 }, (_none, k) => `src/${["lib", "pages", "styles"][k % 3]}/part-${k + 1}.ts`)].sort(), more: 312 };
  const files = paths.slice(0, n).map((path, k) => ({ path, how: "edited" as const, added: 3 + ((n * 5 + k * 7) % 40), removed: k }));
  writer.noteFiles({ run_id: id, thread: `${repo}#${issue}`, repo }, repo, { files, more: 0, tree });
}

/** A clock that makes its marker records deterministic, and a small cap for the run-capped case. */
const writerFor = (dir: string, plan: Plan, at = plan.start + 1_000): TrailWriter =>
  new TrailWriter({ dir, secrets: () => [], log: () => undefined, now: () => iso(at), ...(plan.trail === "capped" ? { maxBytes: 20 * 1024 } : {}) });

export async function seed(options: SeedOptions): Promise<SeedSummary> {
  const r = new Random(options.seed ?? 1);
  const days = options.days ?? 60;
  const dir = resolve(options.dir);
  const stateDir = join(dir, "state");
  const trailsDir = join(stateDir, "trails");
  const marker = join(stateDir, ".abox-dev-seed");
  if (existsSync(stateDir) && !existsSync(marker) && readdirSync(stateDir).length > 0) {
    throw new Error(`${stateDir} is not a seeded state directory (no ${".abox-dev-seed"} in it): refusing to wipe it; pick another --dir or remove it yourself`);
  }
  rmSync(stateDir, { recursive: true, force: true });
  mkdirSync(trailsDir, { recursive: true, mode: 0o700 });
  writeFileSync(marker, "written by runner/dev/seed-state.ts: a seeded state directory, safe to wipe\n");
  mkdirSync(join(dir, "grants"), { recursive: true });

  for (const block of BLOCKS) {
    if (classifyBlock(block.reason) !== block.class) throw new Error(`the seeded reason for ${block.class} is classified as ${classifyBlock(block.reason)}`);
  }

  const plans = planRuns(options.now, days, r);
  const ledger: Event[] = [];
  const outcomes: Record<string, number> = {};
  const tags: Record<string, string> = {};
  let trails = 0;
  let running: RunningRun | null = null;
  let spendToday = 0;
  const todayStart = Math.floor(options.now / DAY) * DAY;

  for (const plan of plans) {
    const shape = plan.shape;
    const agents = agentsOf(shape);
    const stretch = 2.2 + r.float() * 3.5;
    const sessions = agents.length > 0 ? buildSessions(plan, agents, r, stretch, shape.kind === "running" ? options.now - 20_000 : null) : [];
    const diff = shape.kind === "delivered" || shape.kind === "correction" ? diffOf(plan, r) : null;
    const events = ledgerEvents(plan, sessions, r, diff);
    ledger.push(...events);
    const last = events[events.length - 1] as Event;
    const outcome = events.some((e) => e.stage === "blocked") ? "blocked" : shape.kind === "released" ? "released" : (events.filter((e) => e.stage === "run_finished").pop()?.verdict as string | undefined) ?? "running";
    outcomes[outcome] = (outcomes[outcome] ?? 0) + 1;
    if (plan.tag) tags[plan.tag] = plan.id;
    if (Date.parse(last.ts) >= todayStart) spendToday += Number(events.find((e) => typeof e.cost_total_usd === "number")?.cost_total_usd ?? 0);

    if (plan.trail !== "none" && sessions.length > 0) {
      const fake = fakeOpenCode(Object.fromEntries(sessions.map((s) => [s.id, s.messages])));
      const writer = writerFor(trailsDir, plan);
      await writer.pump({ run_id: plan.id, thread: `${plan.repo}#${plan.issue}`, repo: plan.repo, tree: treeOf(plan) }, sessions.map((s) => ({ id: s.id, agent: s.agent, parent: s.parent, model: s.model })), fake.runtime, shape.kind !== "running");
      trails += 1;
      const wrote = sessions.filter(({ agent }) => agent === "builder");
      if (shape.kind === "running") noteFiles(writer, plan, 1);
      else if (diff && plan.trail !== "capped") wrote.forEach(({ first, last }, k) => noteFiles(writerFor(trailsDir, plan, (first + last) / 2), plan, Math.ceil((diff.paths.length * (k + 1)) / wrote.length), diff.paths));
      if (diff) writer.writeDiff({ run_id: plan.id, thread: `${plan.repo}#${plan.issue}`, repo: plan.repo }, diff.text);
      if (plan.trail === "errors") {
        // A line a crash cut short, and one that was never JSON: the readers skip both.
        const file = join(trailsDir, `${plan.id}.jsonl`);
        const lines = readFileSync(file, "utf8").split("\n");
        lines.splice(Math.floor(lines.length / 2), 0, "{ this line was cut short by a crash");
        writeFileSync(file, `${lines.join("\n")}{"v":1,"ts":"${iso(plan.start)}","kind":"assis`, { mode: 0o600 });
      }
      if (shape.kind === "running") running = { plan, fake, writer, sessions, spend: spendToday };
    }
  }

  const writer = new Ledger(join(stateDir, "runs.jsonl"));
  for (const event of ledger.sort((a, b) => (a.ts < b.ts ? -1 : a.ts > b.ts ? 1 : 0))) writer.appendEvent(event);

  writeBoxStatus(stateDir, options.now, running, spendToday);
  const config = {
    schema_version: 4,
    admin_user: "admin",
    repos: [],
    mentions: { prefix: "/abox" },
    limits: { max_fix_loops: 2, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 1024 },
    extensions: {},
  };
  parseConfig(config); // a config the daemon would refuse would make the fixture lie
  writeFileSync(join(dir, "config.json"), `${JSON.stringify(config, null, 2)}\n`);
  writeFileSync(
    join(dir, "instance.json"),
    `${JSON.stringify({ schema: "abox/instance@1", schema_version: 1, units: ["abox-opencode.service", "abox-agentd.service", "abox-web.service"], hindsight: { enabled: false } }, null, 2)}\n`,
  );

  writeRequests(stateDir, options.now, 2);
  mkdirSync(join(dir, "sessions"), { recursive: true });
  writeFileSync(join(dir, "sessions", "abox-dev-session-example.service.json"), `${JSON.stringify({ harness: "OpenCode", repo: "acme/docs", started_at: iso(options.now - 47 * 60_000) })}\n`);

  const blockedClasses = [...new Set(plans.flatMap((p) => (p.shape.kind === "blocked" ? [p.shape.block.class] : [])))].sort();
  return { stateDir, runs: plans.length, trails, outcomes, blockedClasses, tags, running };
}

/** What the secrets proxy says of its requests, next to the state. */
function writeRequests(stateDir: string, now: number, count: number): void {
  const row = { secret: "SERVICE_KEY", host: "service.example", minute: iso(Math.floor(now / 60_000) * 60_000), count };
  writeFileSync(join(stateDir, "..", "requests.json"), `${JSON.stringify({ requests: [row] })}\n`);
}

function writeBoxStatus(stateDir: string, now: number, running: RunningRun | null, spendToday: number): void {
  const cost = running ? round6(running.sessions.reduce((sum, s) => sum + costOf(s.messages), 0)) : null;
  const view: StatusDoc = {
    pid: 4242,
    updated_at: iso(now),
    state: running ? "running" : "idle",
    heartbeat: iso(now - 5_000),
    last_poll_at: iso(now - 5_000),
    server: { url: "http://127.0.0.1:49380", version: "2.2.5", pid: 4300 },
    runs: running
      ? [
          {
            run_id: running.plan.id,
            source: "github",
            thread: `${running.plan.repo}#${running.plan.issue}`,
            repo: running.plan.repo,
            title: running.plan.title,
            type: "feature",
            phase: "building",
            slot: 0,
            session_id: running.sessions.find((s) => s.agent === "lead")?.id ?? null,
            change: null,
            started_at: iso(running.plan.start),
            last_progress_at: iso(now - 20_000),
            last_activity_at: iso(now - 12_000),
            cost_usd: cost ?? 0,
            cost_unpriced: false,
            review_rounds: 0,
            last_review_verdict: null,
            step: null,
            ...agentsStatus(
              running.sessions.map((s) => ({
                id: s.id,
                agent: s.agent,
                parent: s.parent,
                model: s.model,
                startedAt: iso(s.first),
                costUSD: round6(costOf(s.messages)),
                tokens: tokensOf(s.messages),
                unpriced: false,
                state: s.agent === "triage" ? ("done" as const) : ("active" as const),
              })),
            ),
          },
        ]
      : [],
    queue: [{ source: "github", thread: "acme/web#99", repo: "acme/web", queued_at: iso(now - 60_000) }],
    queue_len: 1,
    capacity: { slots: 7, computed: 7, limited_by: "cpu", override: null, headroom_refusal: null },
    last_outcome: null,
    models: { triage: "deepseek/deepseek-flash", lead: "deepseek/deepseek-flash", builder: "deepseek/flash", reviewer: "deepseek/deepseek-flash", explorer: "deepseek/deepseek-flash" },
    model_problem: null,
    budget_run_usd: 2,
    spend_today_usd: round6(spendToday + (cost ?? 0)),
    spend_day: iso(now).slice(0, 10),
    budget_day_usd: 15,
    reserved_usd: running ? round6(Math.max(0, 2 - (cost ?? 0))) : 0,
    unpriced_models: ["zai/glm-5"],
    error: null,
    trail_errors: 2,
  };
  writeStatus(stateDir, view);
}

/**
 * Keeps the running run alive: a builder step lands in its trail and `status.json` gets a fresh heartbeat; returns a
 * function that stops it and resolves once the beats under way have written.
 */
export function follow(stateDir: string, run: RunningRun, everyMs = 4000, clock: () => number = Date.now): () => Promise<void> {
  const lead = run.sessions.find((s) => s.agent === "lead");
  if (!lead) throw new Error("the running run has no lead session");
  const childId = `ses_follow${run.plan.id.slice(-8)}`;
  const steps = fixture("builder").filter((m) => m.type === "assistant");
  const child = { id: childId, agent: "builder" as const, parent: lead.id, model: run.sessions[0]?.model ?? "deepseek/flash" };
  run.fake.messages.set(childId, []);
  run.sessions.push({ ...child, messages: run.fake.messages.get(childId) as Msg[], first: clock(), last: clock() });
  let n = 0;
  const writing = new Set<Promise<void>>();
  const timer = setInterval(() => {
    const at = clock();
    const source = structuredClone(steps[n % steps.length] as Msg);
    n += 1;
    const shift = at - (source.time.created as number);
    mapTimes(source, (t) => t + shift);
    source.id = `msg_follow${String(n).padStart(6, "0")}${run.plan.id.slice(-6)}`;
    run.fake.messages.get(childId)?.push(source);
    const beat = run.writer
      .pump({ run_id: run.plan.id, thread: `${run.plan.repo}#${run.plan.issue}`, repo: run.plan.repo, tree: treeOf(run.plan) }, run.sessions.map((s) => ({ id: s.id, agent: s.agent, parent: s.parent, model: s.model })), run.fake.runtime)
      .then(() => {
        noteFiles(run.writer, run.plan, 1 + (n % 5));
        if (n % 3 === 0) writeRequests(stateDir, at, n);
        writeBoxStatus(stateDir, at, run, run.spend);
      })
      .finally(() => writing.delete(beat));
    writing.add(beat);
  }, everyMs);
  return async () => {
    clearInterval(timer);
    await Promise.all(writing);
  };
}

if (process.argv[1]?.endsWith("seed-state.ts")) {
  const { values } = parseArgs({
    options: { dir: { type: "string" }, now: { type: "string" }, seed: { type: "string" }, days: { type: "string" }, follow: { type: "boolean" } },
  });
  const dir = resolve(values.dir ?? join(import.meta.dirname, "..", "..", "web", ".dev"));
  const now = values.now ? Date.parse(values.now) : Math.floor(Date.now() / 60_000) * 60_000;
  if (Number.isNaN(now)) throw new Error("--now is not a date");
  const summary = await seed({ dir, now, ...(values.seed ? { seed: Number(values.seed) } : {}), ...(values.days ? { days: Number(values.days) } : {}) });
  process.stdout.write(
    `seeded ${summary.runs} runs (${summary.trails} trails) in ${summary.stateDir}\n  outcomes: ${Object.entries(summary.outcomes).map(([k, v]) => `${k} ${v}`).join(", ")}\n  blocked classes: ${summary.blockedClasses.join(", ")}\n${Object.entries(summary.tags).map(([k, v]) => `  ${k}: ${v}\n`).join("")}`,
  );
  if (values.follow && summary.running) {
    follow(summary.stateDir, summary.running);
    process.stdout.write("following: a builder step is appended to the running run every 4 seconds (Ctrl-C stops)\n");
    process.on("SIGINT", () => process.exit(0));
    process.on("SIGTERM", () => process.exit(0));
  } else if (values.follow) {
    process.stderr.write("nothing to follow: no running run was seeded\n");
  }
}
