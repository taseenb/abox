/**
 * The web path end to end against a real `abox admin serve` (the test build: ABOX_TEST_PEER_UNIT stands in for the
 * systemd peer check), one helper process per connection as abox-admin.socket does, on a box under ABOX_ROOT.
 */
import assert from "node:assert/strict";
import { execFile, execFileSync, spawn } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { join, relative, resolve } from "node:path";
import { test } from "node:test";
import { promisify } from "node:util";

import { startWeb, type Harness, type Res } from "./web-server.js";

const REPO = resolve(import.meta.dirname, "..", "..");

function testBuild(): string {
  const given = process.env.ABOX_TEST_HOOKS;
  if (given && existsSync(given)) return given;
  return execFileSync("bash", ["-c", '. tests/hooks.sh && abox_test_hooks "$PWD" && printf %s "$ABOX_TEST_HOOKS"'], { cwd: REPO, encoding: "utf8" });
}

/** abox-admin.socket in a short temporary directory: one `abox admin serve` per connection, under UMask=0077. */
async function adminSocket(t: { after: (fn: () => Promise<void> | void) => void }, root: string, env?: Record<string, string>, stderr?: string[]): Promise<string> {
  const bin = testBuild();
  const dir = mkdtempSync("/tmp/abox-wo-");
  const path = join(dir, "s");
  // the control socket isolate-host.ts names (missing): never the box's own agentd
  const helperEnv = { ...(env ?? { PATH: process.env.PATH ?? "/usr/bin:/bin", HOME: root, ABOX_ROOT: root }), ABOX_TEST_PEER_UNIT: "abox-web.service",
    ABOX_TEST_CONTROL_SOCKET: process.env.ABOX_TEST_CONTROL_SOCKET };
  // paused on connection: the helper reads the request, not this process
  const server = createServer({ pauseOnConnect: true }, (socket) => {
    const child = spawn("/bin/sh", ["-c", 'umask 077 && exec "$0" admin serve', bin], { env: helperEnv, stdio: [socket, socket, "pipe"] });
    if (stderr === undefined) child.stderr?.resume();
    else child.stderr?.on("data", (chunk: Buffer) => stderr.push(chunk.toString("utf8")));
    child.on("exit", () => socket.destroy());
    child.on("error", () => socket.destroy());
  });
  await new Promise<void>((done) => server.listen(path, done));
  t.after(async () => {
    await new Promise<void>((done) => server.close(() => done()));
    rmSync(dir, { recursive: true, force: true });
  });
  return path;
}

async function rig(t: { after: (fn: () => Promise<void> | void) => void }): Promise<{ h: Harness; root: string }> {
  const root = mkdtempSync("/tmp/abox-wr-");
  mkdirSync(join(root, "etc", "abox"), { recursive: true });
  mkdirSync(join(root, "var", "log", "abox"), { recursive: true });
  const socketPath = await adminSocket(t, root);
  const h = await startWeb({ socketPath });
  t.after(async () => {
    await h.stop();
    rmSync(root, { recursive: true, force: true });
  });
  h.clock.now = Date.now();
  return { h, root };
}

async function session(h: Harness): Promise<{ cookie: string }> {
  const cookie = await h.login();
  return { cookie };
}

// The helper appends a line at a time, ending it with a newline, and a trim rewrites the file: a poll may find it empty
// or its last line half written. So only the lines that end with a newline are read, and each must parse.
function audit(root: string): Array<Record<string, any>> {
  const file = join(root, "var", "log", "abox", "admin.jsonl");
  if (!existsSync(file)) return [];
  return readFileSync(file, "utf8").split("\n").slice(0, -1).map((line) => JSON.parse(line) as Record<string, any>);
}

test("standby on, off and stop go through the real helper, each with its audit line naming the web session", async (t) => {
  const { h, root } = await rig(t);
  const { cookie } = await session(h);
  // past two seconds an operation answers 202 and is polled, as the UI does (a loaded machine)
  const write = async (op: string, args: unknown) => answerOf(await opDone(h, cookie, op, args));
  const paused = join(root, "etc", "abox", "STANDBY");

  const [pauseStatus, pause] = await write("standby.on", {});
  assert.equal(pauseStatus, 200, JSON.stringify(pause));
  assert.equal(pause.ok, true);
  assert.equal(pause.result.standby, true);
  assert.ok(existsSync(paused));
  const [resumeStatus, resume] = await write("standby.off", {});
  assert.equal(resumeStatus, 200, JSON.stringify(resume));
  assert.ok(!existsSync(paused));

  // no agentd: the control socket is not there
  const [stopStatus, stop] = await write("task.stop", { run: "20261117120000000-0123abcd" });
  assert.equal(stopStatus, 502, JSON.stringify(stop));
  assert.match(stop.error, /^agentd is not running\. Run `sudo abox doctor`\.$/);
  const [badStatus, bad] = await write("task.stop", { run: "nope", extra: 1 });
  assert.equal(badStatus, 400, JSON.stringify(bad));

  const lines = audit(root);
  assert.deepEqual(lines.map((line) => [line.op, line.via, line.outcome]), [
    ["standby.on", "web", "ok"],
    ["standby.off", "web", "ok"],
    ["task.stop", "web", "failed"],
    ["task.stop", "web", "refused"],
  ]);
  const digest = lines[0]?.actor?.session;
  assert.match(String(digest), /^[0-9a-f]{8}$/);
  assert.ok(lines.every((line) => line.actor?.session === digest && line.actor?.user === undefined), "the web session, never a user");
  assert.equal(lines[0]?.id, pause.id, "one id for the web's answer and the audit line");
  assert.ok(!readFileSync(join(root, "var", "log", "abox", "admin.jsonl"), "utf8").includes(cookie.split("=")[1] as string));
});

test("a sensitive operation: fresh is accepted; stale is refused by the web, and by the helper when the web would let it by", async (t) => {
  const { h } = await rig(t);
  // past two seconds an operation answers 202 and is polled, as the UI does (a loaded machine)
  const fresh = await session(h);
  const [okStatus, ok] = answerOf(await opDone(h, fresh.cookie, "test.sensitive", {}));
  assert.equal(okStatus, 200, JSON.stringify(ok));
  assert.deepEqual(ok.result, { fresh: true });

  // a login 11 minutes old by the real clock, which the web's own (buggy) clock calls fresh: the helper refuses it
  const real = Date.now();
  h.clock.now = real - 11 * 60_000;
  const old = await session(h);
  const [staleStatus, stale] = answerOf(await opDone(h, old.cookie, "test.sensitive", {}));
  assert.equal(staleStatus, 403, JSON.stringify(stale));
  assert.equal(stale.error, "fresh_login");
  assert.match(String(stale.detail), /needs a login of the last 10 minutes/);

  h.clock.now = real;
  const early = await h.post("/api/ops/test.sensitive", {}, { cookie: old.cookie });
  assert.equal(early.status, 403);
  assert.equal(early.json().error, "fresh_login");
  assert.equal(early.json().id, undefined, "never sent: no request id");
});

// ---- Settings ----

const STUBS = join(REPO, "tests", "stubs");
const run = promisify(execFile);

function ensureDist(): void {
  execFileSync("bash", ["-c", '. lib/bootstrap.sh && { ABOX_TEST=1 abox_bootstrap_find "$PWD" 2>/dev/null || bash scripts/build.sh --testhooks --out "$PWD/dist" >/dev/null 2>&1; }'], {
    cwd: REPO,
    stdio: ["ignore", "ignore", "inherit"],
  });
}

function boxEnv(root: string): Record<string, string> {
  return {
    PATH: `${STUBS}:${process.env.PATH ?? "/usr/bin:/bin"}`,
    HOME: join(root, "home", "tester"),
    ABOX_ROOT: root,
    ABOX_TEST: "1",
    ABOX_TEST_PATH: STUBS,
    TEST_LOG: join(root, "test.log"),
    ABOX_ADMIN_USER: "tester",
    OPENCODE_BIN_PATH: join(STUBS, "opencode"),
  };
}

function sweep(): string[] {
  const list = JSON.parse(readFileSync(join(REPO, "cli", "testdata", "secret-sweep.json"), "utf8")) as { values: string[][] };
  assert.ok(list.values.length > 0, "the sweep list is empty");
  return list.values.map((parts) => parts.join(""));
}

function filesOf(root: string): Array<[string, string]> {
  const found: Array<[string, string]> = [];
  const walk = (dir: string) => {
    for (const name of readdirSync(dir)) {
      const full = join(dir, name);
      const stat = lstatSync(full);
      if (stat.isDirectory()) walk(full);
      else if (stat.isFile() && stat.size <= 1 << 20) found.push([relative(root, full), readFileSync(full, "utf8")]);
    }
  };
  walk(root);
  return found;
}

async function opDone(h: Harness, cookie: string, name: string, args: unknown): Promise<Res> {
  const first = await h.post(`/api/ops/${name}`, args, { cookie });
  if (first.status !== 202) return first;
  const id = String(first.json().id);
  for (let polls = 0; polls < 240; polls += 1) {
    await new Promise((done) => setTimeout(done, 500));
    const poll = await h.get(`/api/ops/${id}`, { cookie });
    if (poll.json().state === "done") return poll;
  }
  throw new Error(`${name} did not end in two minutes`);
}

function answerOf(res: Res): [number, Record<string, any>] {
  const body = res.json() as Record<string, any>;
  return body.state === "done" ? [Number(body.status), body.answer as Record<string, any>] : [res.status, body];
}

/**
 * Every path under root with its type and mode. A backup's name carries the second of its apply: the stamp is left
 * out.
 */
function modes(root: string, skip: (path: string) => boolean): Map<string, string> {
  const found = new Map<string, Set<string>>();
  const walk = (dir: string) => {
    for (const name of readdirSync(dir).sort()) {
      const full = join(dir, name);
      const path = relative(root, full);
      if (skip(path)) continue;
      const stat = lstatSync(full);
      const key = path
        .replace(/\.bak\.\d{8}T\d{6}Z$/, ".bak.T")
        .replace(/(^|\/)doctor-\d{8}T\d{6}Z\.log$/, "$1doctor-T.log")
        .replace(/(^|\/)(\.abox\/backups\/config\.json)\.\d{8}T\d{6}\.\d{3}Z$/, "$1$2.T");
      found.set(key, (found.get(key) ?? new Set()).add(`${stat.isSymbolicLink() ? "l" : stat.isDirectory() ? "d" : "f"} ${(stat.mode & 0o7777).toString(8)}`));
      if (stat.isDirectory() && !stat.isSymbolicLink()) walk(full);
    }
  };
  walk(root);
  return new Map([...found].map(([key, set]) => [key, [...set].sort().join(",")]));
}

test(
  "provider.login and model.set through the real helper (umask 077) leave the box as the CLI does under sudo (umask 022)",
  { skip: process.platform === "linux" ? false : "the installer under ABOX_ROOT runs on Linux (the gate)" },
  async (t) => {
    ensureDist();
    // twin boxes, installed alike: the web's helper changes one, the CLI the other
    const web = mkdtempSync("/tmp/abox-wsa-");
    const cli = mkdtempSync("/tmp/abox-wsb-");
    t.after(() => {
      rmSync(web, { recursive: true, force: true });
      rmSync(cli, { recursive: true, force: true });
    });
    await Promise.all([web, cli].map((root) => run("bash", [join(REPO, "tests", "web-ops-box.sh"), root], { cwd: REPO, timeout: 240_000 })));
    const helperErr: string[] = [];
    const socketPath = await adminSocket(t, web, boxEnv(web), helperErr);
    const h = await startWeb({ socketPath });
    t.after(() => h.stop());
    h.clock.now = Date.now();
    const { cookie } = await session(h);
    const values = sweep();
    const key = values.find((value) => value.startsWith("sk-"));
    assert.ok(key !== undefined, "the sweep list has no provider key");
    const ref = "groq/openai/gpt-oss-20b";

    const target = { target: "role", role: "builder", ref };
    const [planStatus, planned] = answerOf(await opDone(h, cookie, "model.set", { ...target, step: "plan" }));
    assert.equal(planStatus, 200, JSON.stringify(planned));
    assert.match(String(planned.result.digest), /^[0-9a-f]{64}$/);
    const [setStatus, set] = answerOf(await opDone(h, cookie, "model.set", { ...target, step: "apply", digest: planned.result.digest }));
    assert.equal(setStatus, 200, JSON.stringify(set));
    assert.deepEqual(
      { target: set.result.target, role: set.result.role, ref: set.result.ref, key_sealed: set.result.key_sealed, applied: set.result.applied },
      { target: "role", role: "builder", ref, key_sealed: false, applied: true },
    );
    const [loginStatus, login] = answerOf(await opDone(h, cookie, "provider.login", { id: "groq", key, test: true }));
    assert.equal(loginStatus, 200, JSON.stringify(login));
    assert.equal(login.result.sealed, true);
    assert.equal(login.result.applied, true);
    assert.equal(login.result.probe?.ok, true, JSON.stringify(login.result.probe));
    const config = JSON.parse(readFileSync(join(web, "etc", "abox", "config.json"), "utf8")) as Record<string, any>;
    assert.equal(config.extensions?.opencode?.models?.roles?.builder, ref);
    assert.ok(existsSync(join(web, "etc", "credstore.encrypted", "abox-provider-groq.cred")));
    const lines = audit(web).filter((line) => line.via === "web");
    assert.deepEqual(lines.map((line) => [line.op, line.args?.step ?? null, line.outcome]), [
      ["model.set", "plan", "ok"],
      ["model.set", "apply", "ok"],
      ["provider.login", null, "ok"],
    ]);
    assert.ok(existsSync(join(web, "var", "lib", "abox", "probes.json")), "the probe left its record");
    // the sweep: answers, logs, errors and every file of the box (the stub seals a marker)
    const texts: Array<[string, string]> = [
      ["the answers", JSON.stringify([planned, set, login])],
      ["the web server's log", JSON.stringify(h.logs)],
      ["the helper's errors", helperErr.join("")],
      ...filesOf(web),
    ];
    for (const value of values) {
      const holding = texts.filter(([, text]) => text.includes(value)).map(([name]) => name);
      assert.deepEqual(holding, [], `a fixture's secret value is in ${holding.join(", ")}`);
    }

    const secrets = join(cli, "groq.env");
    writeFileSync(secrets, `provider_groq=${key}\n`, { mode: 0o600 });
    const abox = join(cli, "opt", "abox", "bin", "abox");
    const sudo = (args: string[]) => run("/bin/sh", ["-c", 'umask 022 && exec "$0" "$@"', abox, ...args], { env: boxEnv(cli), timeout: 120_000 });
    await sudo(["model", "set", "--role", "builder", ref, "--no-test"]);
    await sudo(["provider", "login", "groq", "--secret-file", secrets]);
    rmSync(secrets);

    // what differs is only the web's or the CLI's own: the audit and the logs
    const own = (path: string) => path === join("var", "log", "abox", "admin.jsonl") || path === "test.log" || path === "install.log";
    // an install log is named after its second: the two runs may straddle one
    const stamp = (m: Map<string, string>) => new Map([...m].map(([path, mode]) => [path.replace(/install-\d{8}T\d{6}Z\.log$/, "install-STAMP.log"), mode]));
    const a = stamp(modes(web, own));
    const b = stamp(modes(cli, own));
    const differ = [...new Set([...a.keys(), ...b.keys()])].filter((path) => a.get(path) !== b.get(path)).map((path) => `${path}: web ${a.get(path) ?? "none"}, cli ${b.get(path) ?? "none"}`);
    assert.deepEqual(differ, [], "the helper's tree differs from the CLI's");
  },
);

// ---- configuration ----

test(
  "repos.set is planned then applied and refused on a changed file with the plan as it is now, config.replace refuses a text read before a change, secret.put puts a plain and a secret value",
  { skip: process.platform === "linux" ? false : "the installer under ABOX_ROOT runs on Linux (the gate)" },
  async (t) => {
    ensureDist();
    const root = mkdtempSync("/tmp/abox-wsc-");
    t.after(() => rmSync(root, { recursive: true, force: true }));
    await run("bash", [join(REPO, "tests", "web-ops-box.sh"), root], { cwd: REPO, timeout: 240_000 });
    const adminFile = join(root, "home", "tester", ".abox", "config.json");
    const admin = JSON.parse(readFileSync(adminFile, "utf8")) as Record<string, any>;
    admin.repos = [{ slug: "acme/api", base: "main", setup: [], test: [], enabled: false }];
    writeFileSync(adminFile, `${JSON.stringify(admin, null, 2)}\n`);
    const helperErr: string[] = [];
    const socketPath = await adminSocket(t, root, boxEnv(root), helperErr);
    const h = await startWeb({ socketPath });
    t.after(() => h.stop());
    h.clock.now = Date.now();
    const { cookie } = await session(h);
    const op = async (name: string, args: unknown) => answerOf(await opDone(h, cookie, name, args));

    const before = readFileSync(adminFile, "utf8");
    const fields = { test: ["npm test"], timeout_min: 30 };
    const [planStatus, planned] = await op("repos.set", { slug: "acme/api", fields, step: "plan" });
    assert.equal(planStatus, 200, JSON.stringify(planned));
    assert.equal(planned.result.plan.valid, true, JSON.stringify(planned.result.plan.problems));
    assert.match(String(planned.result.digest), /^[0-9a-f]{64}$/);
    assert.equal(readFileSync(adminFile, "utf8"), before, "the plan wrote the admin's file");
    const [applyStatus, applied] = await op("repos.set", { slug: "acme/api", fields, step: "apply", digest: planned.result.digest });
    assert.equal(applyStatus, 200, JSON.stringify(applied));
    assert.equal(applied.result.applied, true);
    const entry = (file: string) => (JSON.parse(readFileSync(file, "utf8")) as Record<string, any>).repos[0];
    assert.deepEqual([entry(adminFile).test, entry(adminFile).timeout_min, entry(adminFile).base], [["npm test"], 30, "main"]);
    assert.deepEqual(entry(join(root, "etc", "abox", "config.json")).test, ["npm test"], "the box runs with it");
    assert.equal(readdirSync(join(root, "home", "tester", ".abox", "backups")).length, 1, "one backup of the admin's file");

    // a terminal's edit after the plan refuses the apply: the text would undo it
    const [, read] = await op("config.read", {});
    const text = String(read.result.text).replace('"timeout_min": 30', '"timeout_min": 45');
    const [, replacePlan] = await op("config.replace", { text, base: read.result.digest, step: "plan" });
    assert.equal(replacePlan.result.plan.valid, true, JSON.stringify(replacePlan.result.plan.problems));
    writeFileSync(adminFile, readFileSync(adminFile, "utf8").replace('"timeout_min": 30', '"timeout_min": 31'));
    const [conflictStatus, conflict] = await op("config.replace", { text, base: read.result.digest, step: "apply", digest: replacePlan.result.digest });
    assert.equal(conflictStatus, 409, JSON.stringify(conflict));
    assert.equal(conflict.kind, "conflict");
    assert.match(String(conflict.error), /changed since it was read/);
    assert.equal(conflict.plan, undefined, "a text read before the change has no plan as it is now");
    assert.match(readFileSync(adminFile, "utf8"), /"timeout_min": 31/, "the refusal left the terminal's edit");

    const [, setPlan] = await op("repos.set", { slug: "acme/api", fields: { timeout_min: 40 }, step: "plan" });
    assert.equal(setPlan.result.plan.valid, true, JSON.stringify(setPlan.result.plan.problems));
    writeFileSync(adminFile, readFileSync(adminFile, "utf8").replace('"timeout_min": 31', '"timeout_min": 32'));
    const [staleStatus, stale] = await op("repos.set", { slug: "acme/api", fields: { timeout_min: 40 }, step: "apply", digest: setPlan.result.digest });
    assert.equal(staleStatus, 409, JSON.stringify(stale));
    assert.equal(stale.kind, "conflict");
    assert.equal(typeof stale.plan, "object", "the web forwards the plan as it is now");
    assert.match(String(stale.digest), /^[0-9a-f]{64}$/);
    assert.notEqual(stale.digest, setPlan.result.digest);
    assert.match(readFileSync(adminFile, "utf8"), /"timeout_min": 32/, "the refusal left the terminal's edit");

    const secret = sweep().find((value) => value.startsWith("S1fixt")) ?? sweep()[0]!;
    const [putStatus, put] = await op("secret.put", {
      repo: "acme/api",
      values: [
        { name: "APP_MODE", class: "plain", value: "production" },
        { name: "STRIPE_KEY", class: "secret", value: secret, hosts: ["api.stripe.com"] },
      ],
    });
    assert.equal(putStatus, 200, JSON.stringify(put));
    assert.deepEqual(put.result.put.map((value: Record<string, unknown>) => [value.name, value.class]), [
      ["APP_MODE", "plain"],
      ["STRIPE_KEY", "secret"],
    ]);
    const [, listed] = await op("secret.list", { repo: "acme/api" });
    assert.deepEqual(listed.result.values.map((value: Record<string, unknown>) => [value.name, value.class, value.hosts ?? null]), [
      ["APP_MODE", "plain", null],
      ["STRIPE_KEY", "secret", ["api.stripe.com"]],
    ]);
    assert.deepEqual(audit(root).filter((line) => line.via === "web" && line.op !== "config.read" && line.op !== "secret.list").map((line) => [line.op, line.outcome]), [
      ["repos.set", "ok"],
      ["repos.set", "ok"],
      ["config.replace", "ok"],
      ["config.replace", "refused"],
      ["repos.set", "ok"],
      ["repos.set", "refused"],
      ["secret.put", "ok"],
    ]);
    const texts: Array<[string, string]> = [["the answers", JSON.stringify([put, listed])], ["the web server's log", JSON.stringify(h.logs)], ["the helper's errors", helperErr.join("")], ...filesOf(root)];
    const holding = texts.filter(([, body]) => body.includes(secret)).map(([name]) => name);
    assert.deepEqual(holding, [], `the secret is in ${holding.join(", ")}`);
  },
);

// ---- prompts ----

test(
  "prompts.write is planned then applied through the real helper, the box runs with the admin's text, and prompts.reset puts abox's default back",
  { skip: process.platform === "linux" ? false : "the installer under ABOX_ROOT runs on Linux (the gate)" },
  async (t) => {
    ensureDist();
    const root = mkdtempSync("/tmp/abox-wsp-");
    t.after(() => rmSync(root, { recursive: true, force: true }));
    await run("bash", [join(REPO, "tests", "web-ops-box.sh"), root], { cwd: REPO, timeout: 240_000 });
    const helperErr: string[] = [];
    const socketPath = await adminSocket(t, root, boxEnv(root), helperErr);
    const h = await startWeb({ socketPath });
    t.after(() => h.stop());
    h.clock.now = Date.now();
    const { cookie } = await session(h);
    const op = async (name: string, args: unknown) => answerOf(await opDone(h, cookie, name, args));
    const name = "run/correct";
    const source = join(root, "home", "tester", ".abox", "prompts");
    const deployed = join(root, "etc", "abox", "prompts", "run", "correct.md");

    const [readStatus, read] = await op("prompts.read", { name });
    assert.equal(readStatus, 200, JSON.stringify(read));
    assert.equal(read.result.state, "default");
    assert.equal(read.result.digest, "");
    const text = `${String(read.result.default).trimEnd()}\n\nAlways name the failing test first.\n`;

    const [planStatus, planned] = await op("prompts.write", { name, text, base: "", step: "plan" });
    assert.equal(planStatus, 200, JSON.stringify(planned));
    assert.equal(planned.result.plan.valid, true, JSON.stringify(planned.result.plan.problems));
    assert.match(String(planned.result.digest), /^[0-9a-f]{64}$/);
    assert.equal(existsSync(join(source, "run", "correct.md")), false, "the plan wrote the admin's prompt");
    const [applyStatus, applied] = await op("prompts.write", { name, text, base: "", step: "apply", digest: planned.result.digest });
    assert.equal(applyStatus, 200, JSON.stringify(applied));
    assert.equal(applied.result.applied, true, JSON.stringify(applied));
    assert.equal(readFileSync(join(source, "run", "correct.md"), "utf8"), text);
    assert.equal(readFileSync(join(source, "base", "run", "correct.md"), "utf8"), read.result.default, "the base is abox's default");
    assert.equal(readFileSync(deployed, "utf8"), text, "the box runs with the admin's text");
    const [, yours] = await op("prompts.read", { name });
    assert.equal(yours.result.state, "yours");
    assert.equal(yours.result.yours, text);

    const [staleStatus, stale] = await op("prompts.write", { name, text: `${text}more\n`, base: "", step: "plan" });
    assert.equal(staleStatus, 409, JSON.stringify(stale));
    assert.match(String(stale.error), /changed since it was read/);

    const [resetPlanStatus, resetPlan] = await op("prompts.reset", { name, step: "plan" });
    assert.equal(resetPlanStatus, 200, JSON.stringify(resetPlan));
    assert.equal(readFileSync(join(source, "run", "correct.md"), "utf8"), text, "the plan wrote nothing");
    const [resetStatus, reset] = await op("prompts.reset", { name, step: "apply", digest: resetPlan.result.digest });
    assert.equal(resetStatus, 200, JSON.stringify(reset));
    assert.equal(existsSync(join(source, "run", "correct.md")), false, "the reset left the admin's prompt");
    assert.equal(existsSync(deployed), false, "the box runs with abox's default");
    const [, after] = await op("prompts.read", { name });
    assert.equal(after.result.state, "default");
    const [, backups] = await op("prompts.backups", { name });
    assert.ok(backups.result.backups.length >= 1, `the reset kept a backup: ${JSON.stringify(backups)}`);

    const writes = audit(root).filter((line) => line.via === "web" && line.op.startsWith("prompts.") && line.args?.step !== undefined);
    assert.deepEqual(
      writes.map((line) => [line.op, line.args.step, line.outcome]),
      [
        ["prompts.write", "plan", "ok"],
        ["prompts.write", "apply", "ok"],
        ["prompts.write", "plan", "refused"],
        ["prompts.reset", "plan", "ok"],
        ["prompts.reset", "apply", "ok"],
      ],
    );
    assert.equal(writes[1]!.args.added, 2);
    assert.ok(!JSON.stringify(audit(root)).includes("Always name the failing test first"), "the audit trail holds the text");
  },
);

// ---- outside extension ----

/**
 * A local git repository of the fixture outside-hello 2.0.0, tagged v2.0.0, cloned by the test build through file://.
 * Its data folder is left out.
 */
function helloRepository(dir: string): string {
  const repo = join(dir, "outside-hello");
  execFileSync("cp", ["-R", join(REPO, "cli", "testdata", "outside", "outside-hello-v2"), repo]);
  const manifest = JSON.parse(readFileSync(join(repo, "extension.json"), "utf8")) as Record<string, unknown>;
  delete manifest.data;
  writeFileSync(join(repo, "extension.json"), `${JSON.stringify(manifest, null, 2)}\n`);
  const git = (...args: string[]) =>
    execFileSync("git", ["-c", "user.name=abox tests", "-c", "user.email=tests@abox.invalid", "-c", "init.defaultBranch=main", ...args], {
      cwd: repo,
      stdio: ["ignore", "ignore", "inherit"],
    });
  git("init", "-q");
  git("add", "-A");
  git("commit", "-q", "-m", "outside-hello 2.0.0");
  git("tag", "v2.0.0");
  return `file://${repo}`;
}

test(
  "ext.stage adds an outside extension from a git URL through the real helper (plan, consent, install with the plan's digest), and ext.remove deletes its tree",
  { skip: process.platform === "linux" ? false : "the installer under ABOX_ROOT runs on Linux (the gate)" },
  async (t) => {
    ensureDist();
    const root = mkdtempSync("/tmp/abox-wse-");
    const repos = mkdtempSync("/tmp/abox-wsr-");
    t.after(() => {
      rmSync(root, { recursive: true, force: true });
      rmSync(repos, { recursive: true, force: true });
    });
    await run("bash", [join(REPO, "tests", "web-ops-box.sh"), root], { cwd: REPO, timeout: 240_000 });
    const url = helloRepository(repos);
    const helperErr: string[] = [];
    const socketPath = await adminSocket(t, root, boxEnv(root), helperErr);
    const h = await startWeb({ socketPath });
    t.after(() => h.stop());
    h.clock.now = Date.now();
    const { cookie } = await session(h);
    const op = async (name: string, args: unknown) => answerOf(await opDone(h, cookie, name, args));
    const id = "outside-hello";
    const adminFile = join(root, "home", "tester", ".abox", "config.json");
    const catalog = join(root, "var", "lib", "abox", "extensions");
    const greeting = join(root, "etc", "abox", "ext", id, "greeting.conf");

    const before = readFileSync(adminFile, "utf8");
    const [planStatus, planned] = await op("ext.stage", { url: `${url}@v2.0.0`, step: "plan" });
    assert.equal(planStatus, 200, `${JSON.stringify(planned)} ${helperErr.join("")}`);
    const consent = planned.result.consent as Record<string, any>;
    assert.equal(consent.ok, true, JSON.stringify(consent));
    assert.deepEqual([consent.id, consent.version, consent.source?.kind, consent.source?.ref], [id, "2.0.0", "git", "v2.0.0"]);
    assert.equal(consent.plan?.valid, true, JSON.stringify(consent.plan?.problems));
    assert.match(String(planned.result.digest), /^sha256:[0-9a-f]{64}:[0-9a-f]{64}$/);
    assert.equal(readFileSync(adminFile, "utf8"), before, "the plan wrote the admin's file");
    assert.equal(existsSync(join(catalog, id)), false, "the plan installed the tree");
    const staged = JSON.parse(readFileSync(join(catalog, ".staged", String(consent.staged), "source.json"), "utf8")) as Record<string, any>;
    assert.equal(staged.via, "web");

    const [applyStatus, applied] = await op("ext.stage", { id, step: "apply", digest: planned.result.digest });
    assert.equal(applyStatus, 200, `${JSON.stringify(applied)} ${helperErr.join("")}`);
    assert.equal(applied.result.applied, true, JSON.stringify(applied));
    const source = JSON.parse(readFileSync(join(catalog, id, "source.json"), "utf8")) as Record<string, any>;
    assert.deepEqual([source.kind, source.location, source.ref, source.via, source.digest], ["git", url, "v2.0.0", "web", consent.digest]);
    assert.match(String(source.commit), /^[0-9a-f]{40}$/);
    assert.equal(readFileSync(greeting, "utf8"), readFileSync(join(REPO, "cli", "testdata", "outside", "outside-hello-v2", "files", "greeting.conf"), "utf8"));
    assert.ok(id in ((JSON.parse(readFileSync(adminFile, "utf8")) as Record<string, any>).extensions ?? {}), "the admin's file has no entry");
    const stagedDir = join(catalog, ".staged");
    assert.deepEqual(existsSync(stagedDir) ? readdirSync(stagedDir) : [], [], "the stage was left in .staged");
    const [, listed] = await op("ext.list", {});
    const entry = (listed.result.extensions as Array<Record<string, any>>).find((x) => x.id === id);
    assert.deepEqual([entry?.origin, entry?.status, entry?.source?.via], ["outside", "installed", "web"], JSON.stringify(entry));

    const [againStatus, again] = await op("ext.stage", { id, step: "apply", digest: planned.result.digest });
    assert.equal(againStatus, 409, JSON.stringify(again));

    const [removePlanStatus, removePlan] = await op("ext.remove", { id, step: "plan" });
    assert.equal(removePlanStatus, 200, JSON.stringify(removePlan));
    assert.deepEqual(removePlan.result.deletes, [join(catalog, id)]);
    const [removeStatus, removed] = await op("ext.remove", { id, step: "apply", digest: removePlan.result.digest });
    assert.equal(removeStatus, 200, JSON.stringify(removed));
    assert.equal(removed.result.applied, true);
    assert.deepEqual(removed.result.deleted, [join(catalog, id)]);
    assert.equal(existsSync(join(catalog, id)), false, "the tree stayed");
    assert.equal(existsSync(greeting), false, "the declared file stayed");

    // the audit trail: the plan names the host and the ref, never the URL
    const lines = audit(root).filter((line) => line.via === "web" && (line.op === "ext.stage" || line.op === "ext.remove"));
    assert.deepEqual(
      lines.map((line) => [line.op, line.args?.step, line.outcome]),
      [
        ["ext.stage", "plan", "ok"],
        ["ext.stage", "apply", "ok"],
        ["ext.stage", "apply", "refused"],
        ["ext.remove", "plan", "ok"],
        ["ext.remove", "apply", "ok"],
      ],
    );
    assert.deepEqual([lines[0]!.args.ref, lines[1]!.args.id, lines[1]!.args.tree], ["v2.0.0", id, consent.digest]);
    assert.ok(!JSON.stringify(audit(root)).includes(repos), "the audit trail holds the URL");
  },
);
