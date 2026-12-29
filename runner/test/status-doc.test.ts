import assert from "node:assert/strict";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import type { StatusDoc } from "../src/status-types.js";

// status.json's golden: a StatusDoc with every key, optional ones
// too (Full makes tsc refuse a fixture that leaves one out), written to cli/testdata/status-doc.json, which the Go
// reader decodes strictly (cli/internal/box/statusdoc_test.go). ABOX_GOLDEN_UPDATE=1 rewrites it.

type Full<T> = T extends readonly (infer U)[] ? Full<U>[] : T extends object ? { [K in keyof T]-?: Full<NonNullable<T[K]>> } : T;

const file = fileURLToPath(new URL("../../cli/testdata/status-doc.json", import.meta.url));

const at = "2026-11-27T10:00:00.000Z";

const fixture: Full<StatusDoc> = {
  pid: 4242,
  updated_at: at,
  state: "running",
  heartbeat: at,
  last_poll_at: at,
  server: { url: "http://127.0.0.1:4096", version: "1.2.3", pid: 77 },
  runs: [
    {
      run_id: "r-1",
      source: "events-a",
      thread: "o/r#1",
      repo: "o/r",
      project: "shop",
      repos: ["o/r", "o/s"],
      title: "Fix the thing",
      type: "bug",
      phase: "waiting",
      plan: true,
      slot: 1,
      waiting: { reason: "another run in o/r", since: at, blocker: 2 },
      session_id: "ses_1",
      session: 2,
      harness: "opencode",
      change: "o/r#2",
      started_at: at,
      last_progress_at: at,
      last_activity_at: at,
      cost_usd: 0.125,
      cost_unpriced: true,
      review_rounds: 1,
      last_review_verdict: "approve",
      step: "verifying",
      agents: [{ session: "ses_1", number: 2, agent: "build", parent: "ses_0", model: "p/m", state: "active", started_at: at, cost_usd: 0.1 }],
      agents_more: 3,
    },
  ],
  queue: [{ source: "events-a", thread: "o/r#3", repo: "o/r", queued_at: at, project: "shop" }],
  queue_len: 1,
  capacity: {
    slots: 2,
    computed: 3,
    limited_by: "memory",
    override: 2,
    problem: "no memory figure",
    headroom_refusal: { reason: "disk", at },
  },
  last_outcome: { run_id: "r-0", source: "events-a", thread: "o/r#0", repo: "o/r", outcome: "change", at, reason: "done", project: "shop" },
  models: { triage: "p/a", lead: "p/b", builder: "p/c", reviewer: "p/d", explorer: "p/e" },
  model_problem: "no-model",
  models_unchecked: true,
  budget_run_usd: 2,
  spend_today_usd: 1.5,
  spend_day: "2026-11-27",
  budget_day_usd: 15,
  reserved_usd: 0.5,
  unpriced_models: ["p/c"],
  error: "the credential was refused",
  host_away: true,
  rate_limited_until: at,
  sources: {
    "events-a": {
      state: "error",
      error: "sudo abox ext status events-a",
      auth: "app",
      login: "bot",
      repos: { "o/x": "not-installed" },
      words: { thread: "ticket", threads: "tickets" },
    },
  },
  repo_host: { name: "host-a", auth: "app", state: "rate-limited", words: { change: "patch", changes: "patches", short: "patch" } },
  rate_limit_attempts: 2,
  rate_limit_scope: "core",
  trail_errors: 1,
  restart_owed: ["abox-opencode.service"],
  reload: { at, digest: "abc", error: "reload refused: bad" },
  waiting: "repo-host@1",
  warnings: ["no event source is bound"],
  refusals: [{ at, person: "github:Bob", name: "bob", thread: "o/r#4", repo: "o/r" }],
};

test("status.json's golden holds a StatusDoc with every key (the Go reader decodes it)", () => {
  const text = `${JSON.stringify(fixture satisfies StatusDoc, null, 2)}\n`;
  if (process.env.ABOX_GOLDEN_UPDATE === "1") writeFileSync(file, text);
  assert.ok(existsSync(file), `${file} is missing: ABOX_GOLDEN_UPDATE=1 writes it`);
  assert.equal(readFileSync(file, "utf8"), text, "the StatusDoc type moved: ABOX_GOLDEN_UPDATE=1 rewrites the golden, and the Go structs follow");
});
