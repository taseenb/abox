// agent-harness@1's long-run fields: handoff.ts' `checkHandoff` (each bound, each required field, the
// problem names the field); the fake's `reminder`, `handoff.point`, `handoff` op and scripted `context` and `handoff`;
// check.ts accepts the fake and fails a health with a bad `reminder`, a session with a bad `context` or a handoff past
// a bound (a proxy rewrites the fake's answer).
import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, request } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { fakeAgentHarness } from "../../contracts/agent-harness@1/fake.ts";
import { HANDOFF_BYTES, HANDOFF_ITEM_CHARS, HANDOFF_ITEMS, HANDOFF_OPTIONAL, checkHandoff } from "../../contracts/agent-harness@1/handoff.ts";
import { HarnessError } from "../../contracts/agent-harness@1/types.ts";

const DIR = join(import.meta.dirname, "..", "..", "contracts", "agent-harness@1");
const ENV = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };
const GOOD = { goal: "Fix the README.", done: ["Found the line."], next: ["Run the tests."] };

const problem = (value: unknown): string => {
  const r = checkHandoff(value);
  return "problem" in r ? r.problem : "";
};

test("checkHandoff accepts goal, done, next and the optional lists, and drops unknown fields", () => {
  const all = { ...GOOD, ...Object.fromEntries(HANDOFF_OPTIONAL.map((f) => [f, [`a ${f}`]])), extra: "dropped" };
  const r = checkHandoff(all);
  assert.ok("handoff" in r);
  assert.deepEqual(Object.keys(r.handoff), ["goal", "done", "next", ...HANDOFF_OPTIONAL]);
  assert.deepEqual(checkHandoff({ ...GOOD, done: [], next: [] }), { handoff: { ...GOOD, done: [], next: [] } });
});

test("checkHandoff refuses each missing required field, naming it", () => {
  assert.match(problem(null), /must be an object/);
  for (const field of ["goal", "done", "next"]) {
    const { [field]: _gone, ...rest } = GOOD as Record<string, unknown>;
    assert.match(problem(rest), new RegExp(`^${field} is missing`), field);
  }
  assert.match(problem({ ...GOOD, goal: " " }), /^goal is missing/);
  assert.match(problem({ ...GOOD, done: "text" }), /^done must be a list of text/);
  assert.match(problem({ ...GOOD, pitfalls: [1] }), /^pitfalls\[0\] must be text/);
});

test("checkHandoff refuses each bound: items a list, characters an item and in goal, bytes in all", () => {
  const items = Array.from({ length: HANDOFF_ITEMS }, () => "x");
  assert.ok("handoff" in checkHandoff({ ...GOOD, next: items }));
  assert.match(problem({ ...GOOD, next: [...items, "x"] }), new RegExp(`^next has ${HANDOFF_ITEMS + 1} items. The limit is ${HANDOFF_ITEMS}.`));
  const long = "y".repeat(HANDOFF_ITEM_CHARS);
  assert.ok("handoff" in checkHandoff({ ...GOOD, findings: [long] }));
  assert.match(problem({ ...GOOD, findings: ["ok", `${long}y`] }), /^findings\[1\] has 2001 characters. The limit is 2000./);
  assert.match(problem({ ...GOOD, goal: `${long}y` }), /^goal has 2001 characters/);
  const lists = Object.fromEntries(HANDOFF_OPTIONAL.map((f) => [f, Array.from({ length: 3 }, () => long)]));
  assert.match(problem({ ...GOOD, ...lists }), new RegExp(`^The handoff has \\d+ bytes. The limit is ${HANDOFF_BYTES}.`));
});

test("the fake: reminder tool or the seed's turn; create keeps the point; handoff keeps ask and last; session reports the script", async () => {
  assert.equal((await fakeAgentHarness().health()).reminder, "tool");
  assert.equal((await fakeAgentHarness({ health: { reminder: "turn" } }).health()).reminder, "turn");
  const fake = fakeAgentHarness({
    context: (_s, held) => ({ tokens: held.ask === undefined ? 1000 : 400_000, window: 1_000_000 }),
    handoff: (_s, held) => (held.ask === "budget" ? GOOD : null),
  });
  const s = await fake.create({ role: "lead", directory: "/w", title: "t", model: "fake/model", handoff: { point: 300_000 } });
  assert.deepEqual([s.context, s.handoff], [null, null]);
  assert.deepEqual(fake.handoffs.get(s.id), { point: 300_000 });
  assert.deepEqual((await fake.session({ id: s.id })).context, { tokens: 1000, window: 1_000_000 });
  assert.deepEqual(await fake.handoff({ id: s.id, ask: "budget", last: true }), {});
  assert.deepEqual(fake.handoffs.get(s.id), { point: 300_000, ask: "budget", last: true });
  const after = await fake.session({ id: s.id });
  assert.deepEqual([after.context, after.handoff], [{ tokens: 400_000, window: 1_000_000 }, GOOD]);
  await assert.rejects(fake.handoff({ id: "ses_none" }), (e: unknown) => e instanceof HarnessError && e.kind === "not_found");
  await assert.rejects(fake.handoff({ id: s.id, ask: "now" as "pause" }), (e: unknown) => e instanceof HarnessError && e.kind === "rejected");
  await assert.rejects(fake.create({ role: "lead", directory: "/w", title: "t", model: "fake/model", handoff: { point: 0 } }),
    (e: unknown) => e instanceof HarnessError && e.kind === "rejected");
  // a seeded session without the fields answers them null
  const seeded = fakeAgentHarness({ sessions: [{ ...s, id: "ses_seeded", context: undefined, handoff: undefined }] });
  const read = await seeded.session({ id: "ses_seeded" });
  assert.deepEqual([read.context, read.handoff], [null, null]);
});

function socketIn(t: TestContext, name: string): string {
  const dir = mkdtempSync("/tmp/abox-ho-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return join(dir, name);
}

async function startFake(t: TestContext): Promise<string> {
  const socket = socketIn(t, "agent-harness-1.sock");
  const fake = spawn(process.execPath, [join(DIR, "fake.ts"), socket], { env: ENV, stdio: ["ignore", "pipe", "pipe"] });
  t.after(() => void fake.kill("SIGKILL"));
  await new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("the fake did not listen within 5 s")), 5000);
    fake.stdout.on("data", (c: Buffer) => {
      if (/listening /.test(c.toString())) {
        clearTimeout(timer);
        resolve();
      }
    });
  });
  return socket;
}

/** check.ts against the fake behind a proxy: `rewrite` changes the JSON answer of the routes whose path it matches. */
async function checkThrough(t: TestContext, path: RegExp, rewrite: (answer: Record<string, unknown>) => Record<string, unknown>): Promise<{ code: number; err: string }> {
  const fake = await startFake(t);
  const socket = socketIn(t, "proxy.sock");
  const server = createServer((req, res) => {
    const up = request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (answer) => {
      if (!path.test(req.url ?? "")) {
        res.writeHead(answer.statusCode ?? 502, answer.headers);
        answer.pipe(res);
        return;
      }
      const chunks: Buffer[] = [];
      answer.on("data", (c: Buffer) => chunks.push(c));
      answer.on("end", () => {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify(rewrite(JSON.parse(Buffer.concat(chunks).toString("utf8")) as Record<string, unknown>)));
      });
    });
    req.pipe(up);
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  return new Promise((resolve) => {
    execFile(process.execPath, [join(DIR, "check.ts"), socket], { env: ENV, timeout: 20_000 }, (e, _out, err) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, err }));
  });
}

test("check.ts accepts the fake's context and handoff, and fails a bad reminder, context or handoff", async (t) => {
  const ok = await checkThrough(t, /^\/session\?/, (a) => ({ ...a, context: { tokens: 5, window: null }, handoff: GOOD }));
  assert.equal(ok.code, 0, ok.err);
  const reminder = await checkThrough(t, /^\/health$/, (a) => ({ ...a, reminder: "now" }));
  assert.equal(reminder.code, 1);
  assert.match(reminder.err, /^agent-harness@1 check: health: .*reminder is "now", want one of tool, turn/);
  const context = await checkThrough(t, /^\/session\?/, (a) => ({ ...a, context: { tokens: "5", window: null } }));
  assert.equal(context.code, 1);
  assert.match(context.err, /^agent-harness@1 check: session: .*context is .*want null or/);
  const missing = await checkThrough(t, /^\/session\?/, ({ context: _c, ...a }) => a);
  assert.match(missing.err, /context is missing/);
  const past = await checkThrough(t, /^\/session\?/, (a) => ({ ...a, handoff: { ...GOOD, next: Array.from({ length: HANDOFF_ITEMS + 1 }, () => "x") } }));
  assert.equal(past.code, 1);
  assert.match(past.err, /^agent-harness@1 check: session: .*handoff is not one: next has 31 items/);
});
