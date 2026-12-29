// trigger@1's and repo-host@1's types (contracts/NAME/types.ts, which runner/src/contracts.ts re-exports) against the
// registry's contract.json: the method-to-operation tables are complete both ways (the HTTP client and server
// are made from them), the types load under plain node, the fakes serve the same routes with the same methods, and the
// fakes in-process are the interfaces.
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";

import { fakeEvents, ROUTES as EVENT_ROUTES } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost, ROUTES as HOST_ROUTES } from "../../contracts/repo-host@1/fake.ts";
import {
  CONTRACT_TABLES,
  HostError,
  isHostError,
  type TriggerSource,
  type OperationRow,
  type RepoHost,
  type Signal,
} from "../src/contracts.js";

const REGISTRY = join(import.meta.dirname, "..", "..", "contracts");

function operations(name: string): Record<string, Array<[string, string]>> {
  return (JSON.parse(readFileSync(join(REGISTRY, name, "contract.json"), "utf8")) as {
    operations: Record<string, Array<[string, string]>>;
  }).operations;
}

const key = (route: readonly [string, string]): string => `${route[0]} ${route[1]}`;

for (const [name, table] of Object.entries(CONTRACT_TABLES) as Array<[string, Record<string, OperationRow>]>) {
  test(`${name}: each method is a route of its operation, and each route of the contract is one method's`, () => {
    const ops = operations(name);
    const wrong: string[] = [];
    const byRoute = new Map<string, string[]>();
    for (const [method, row] of Object.entries(table)) {
      const routes = ops[row.operation];
      if (!routes) wrong.push(`${method}: ${row.operation} is not an operation of ${name}`);
      else if (!routes.some((r) => key(r) === key(row.route))) wrong.push(`${method}: ${key(row.route)} is not a route of ${row.operation}`);
      byRoute.set(key(row.route), [...(byRoute.get(key(row.route)) ?? []), method]);
    }
    for (const [op, routes] of Object.entries(ops)) {
      for (const r of routes) {
        const methods = byRoute.get(key(r)) ?? [];
        if (methods.length !== 1) wrong.push(`${op}: ${key(r)} is ${methods.length} methods' (${methods.join(", ")}), want one`);
      }
    }
    assert.deepEqual(wrong, []);
  });
}

// the box's Node runs them as they are (the extensions import them): no tsx, its own type stripping, which
// refuses an enum, a namespace and a parameter property, and fails on a type imported without `import type`
test("each contract's types.ts loads under plain node, and agentd's names are the contracts' own", async () => {
  for (const name of ["trigger@1", "repo-host@1"]) {
    const file = join(REGISTRY, name, "types.ts");
    const out = await new Promise<{ code: number; err: string }>((resolve) => {
      execFile(process.execPath, ["--input-type=module", "-e", `const m = await import(${JSON.stringify(pathToFileURL(file).href)}); `
        + `process.stdout.write(Object.keys(m).sort().join(" "))`], { env: { PATH: process.env.PATH ?? "" }, timeout: 20_000 },
      (e, _out, err) => resolve({ code: e ? 1 : 0, err }));
    });
    assert.equal(out.code, 0, `${name}: ${out.err}`);
  }
  const events = await import("../../contracts/trigger@1/types.ts");
  const host = await import("../../contracts/repo-host@1/types.ts");
  assert.equal(HostError, events.HostError);
  assert.equal(host.HostError, events.HostError, "repo-host@1's HostError is trigger@1's");
  assert.equal(CONTRACT_TABLES["trigger@1"], events.TRIGGER_SOURCE_OPERATIONS);
  assert.equal(CONTRACT_TABLES["repo-host@1"], host.REPO_HOST_OPERATIONS);
});

test("the fakes serve each route with the method the table names", () => {
  const routes = (table: Record<string, OperationRow>) =>
    Object.fromEntries(Object.entries(table).map(([method, row]) => [key(row.route), method]));
  assert.deepEqual(EVENT_ROUTES, routes(CONTRACT_TABLES["trigger@1"]));
  assert.deepEqual(HOST_ROUTES, routes(CONTRACT_TABLES["repo-host@1"]));
});

const ITEM: Signal = {
  id: "issue-7",
  source: "fake",
  thread: "acme/web#3",
  thread_short: "issue-3",
  kind: "command",
  text: "fix it",
  person: { id: "1", name: "alice" },
  reply_to: "issue:3",
  repo: "acme/web",
  at: "2026-11-22T09:00:00.000Z",
};

test("fakeEvents is an TriggerSource: a cursor passed back acknowledges what came before it", async () => {
  const fake = fakeEvents({ items: [ITEM] });
  const source: TriggerSource = fake;
  const first = await source.items({});
  assert.deepEqual(first, { items: [ITEM], cursor: "1" });
  assert.deepEqual(await source.items({}), first, "nothing acknowledged yet: delivered again");
  fake.push({ ...ITEM, id: "issue-8" });
  const second = await source.items({ after: first.cursor });
  assert.deepEqual(second.items.map((i) => i.id), ["issue-8"]);
  assert.deepEqual(await source.items({}), second, "the items after the acknowledged cursor");
  assert.deepEqual(await source.items({ after: second.cursor }), { items: [], cursor: "2" });
  const context = await source.context({ thread: "acme/web#9" });
  assert.equal(context.open, true, "a thread it does not hold is made on first use");
  await source.reply({ thread: ITEM.thread, text: "on it", reply_to: ITEM.reply_to, run_id: "r1" });
  await source.status({ thread: ITEM.thread, state: "working", run_id: "r1" });
  assert.deepEqual(fake.replies, [{ id: "reply-1", thread: ITEM.thread, text: "on it", reply_to: ITEM.reply_to, run_id: "r1" }]);
  assert.deepEqual(fake.statuses, [{ thread: ITEM.thread, state: "working", run_id: "r1" }]);
});

test("fakeEvents: health's login and marks, prepare, the threads a repository shows in a state, a thread open or closed", async () => {
  const marks = { working: "w", waiting: "n", paused: "p", review: "r", blocked: "b" };
  const fake = fakeEvents({
    login: "bot",
    marks,
    threads: {
      "acme/web#1": { title: "", body: "", url: "", author: "", labels: [], comments: [], open: true, shown: "working" },
      "acme/web#2": { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false, shown: "working" },
      "acme/api#3": { title: "", body: "", url: "", author: "", labels: [], comments: [], open: true, shown: "working" },
    },
  });
  const source: TriggerSource = fake;
  assert.deepEqual(await source.health(), { status: "ok", login: "bot", marks });
  assert.deepEqual(await fakeEvents().health(), { status: "ok", login: "fake" }, "a source that shows no marks");
  assert.deepEqual(await source.prepare({ repo: "acme/web" }), { ok: true });
  assert.deepEqual(await source.shown({ repo: "acme/web", state: "working" }), { threads: ["acme/web#1"] }, "open ones of the repository");
  assert.deepEqual(await source.shown({ repo: "acme/web", state: "blocked" }), { threads: [] });
  assert.deepEqual(await source.open({ threads: ["acme/web#1", "acme/web#2", "acme/web#9"] }), { closed: ["acme/web#2"] }, "one it does not hold is not closed");
  assert.equal(fake.threads.has("acme/web#9"), false, "and not made");
  await source.items({ repos: ["acme/web"], prefix: "/abox" });
  assert.deepEqual(fake.calls.map((c) => c.op), ["health", "prepare", "shown", "shown", "open", "items"]);
  assert.deepEqual(fake.calls.at(-1)?.arg, { repos: ["acme/web"], prefix: "/abox" }, "journaled, not applied");
});

test("fakeEvents gives a retried item again after the others, acknowledges only with limit 0, posts a once reply once", async () => {
  const fake = fakeEvents({ items: [ITEM, { ...ITEM, id: "issue-8" }] });
  const source: TriggerSource = fake;
  const first = await source.items({});
  assert.deepEqual(await source.items({ after: first.cursor, retry: [ITEM.id], limit: 0 }), { items: [], cursor: "2" });
  assert.deepEqual((await source.items({})).items.map((i) => i.id), [ITEM.id], "the retried item, and nothing acknowledged");
  const once = { thread: ITEM.thread, text: "done **Run:** `r1`", reply_to: ITEM.reply_to, once: "**Run:** `r1`" };
  const posted = await source.reply(once);
  assert.deepEqual(await source.reply(once), posted, "the earlier reply answers");
  assert.equal(fake.replies.length, 1);
});

test("fakeRepoHost is a RepoHost: a draft of an open head answers that change; credentials are never kept", async () => {
  const fake = fakeRepoHost({ repos: [{ slug: "acme/web", default_branch: "main", can_push: true }], now: () => 0 });
  const host: RepoHost = fake;
  const draft = await host.draft({ slug: "acme/web", head: "agent/issue-3-fix", base: "main", title: "t", body: "b" });
  assert.equal(draft.id, "acme/web#1");
  assert.deepEqual(await host.draft({ slug: "acme/web", head: "agent/issue-3-fix", base: "main", title: "t", body: "b" }), draft);
  assert.deepEqual((await host.changes({ slug: "acme/web", head: "agent/issue-3" })).changes, [], "head is exact");
  assert.deepEqual((await host.changes({ slug: "acme/web", branch: "agent/issue-3" })).changes, [draft], "branch is a prefix");
  const credential = await host.credential({ slug: "acme/web", use: "push" });
  assert.equal(credential.expires_at, "1970-01-01T01:00:00.000Z");
  const renewed = await host.credential({ slug: "acme/web", use: "push", renew: true });
  assert.notEqual(renewed.password, credential.password, "a renewal answers a fresh credential");
  assert.deepEqual(fake.credentials, [{ slug: "acme/web", use: "push" }, { slug: "acme/web", use: "push", renew: true }]);
  assert.ok(!JSON.stringify([fake.calls, fake.credentials]).includes(credential.password));
  assert.deepEqual(await host.repo({ slug: "acme/other" }), { slug: "acme/other", exists: false, default_branch: null, can_push: false });
  assert.deepEqual(await host.health(), { status: "ok", auth: "token", login: "fake", author: { name: "fake", email: "fake@example.invalid" }, unavailable: {} });
  const app = fakeRepoHost({ health: { auth: "app", unavailable: { "acme/api": "not-installed" } } });
  assert.deepEqual([(await app.health()).auth, (await app.health()).unavailable], ["app", { "acme/api": "not-installed" }]);
});

test("HostError carries its kind, retry_after and hint", () => {
  const e = new HostError("rate", "GitHub rate limit", { retry_after: 60 });
  assert.ok(isHostError(e) && e instanceof Error);
  assert.deepEqual([e.kind, e.retry_after, e.hint, e.name, e.message], ["rate", 60, undefined, "HostError", "GitHub rate limit"]);
  const auth = new HostError("auth", "rejected", { hint: "GitHub rejected the token: sudo abox auth set github_token" });
  assert.deepEqual([auth.retry_after, auth.hint], [undefined, "GitHub rejected the token: sudo abox auth set github_token"]);
  assert.equal(isHostError(new Error("x")), false);
});
