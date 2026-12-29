// abox's runner of an extension's entry (src/extmain.ts), run as the engine runs it: node extmain.ts KIND NAME ENTRY.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

const runner = join(import.meta.dirname, "../src/extmain.ts");

const entryText = `import { writeFileSync } from "node:fs";
import { twice } from "./lib.ts";
type Req = { args: { name?: string }; options: { greeting?: string } };
export const ops = {
  hello({ args, options }: Req, ctx: { log(s: string): void }) {
    ctx.log("saying it");
    return { message: (options.greeting ?? "hello") + ", " + (args.name ?? "world") };
  },
  sealit(_req: Req, ctx: { answer(a: object): unknown }) { return ctx.answer({ result: "ok", seal: { x_key: "v" } }); },
  async broken() { throw new Error("no luck"); },
  doubled() { return twice(2); },
  chatty() { console.log("hi"); console.info("there"); console.debug("again"); return 1; },
  lingering() { setInterval(() => {}, 1000); return "done"; },
};
console.log("imported");
export const services = {
  async loop(ctx: { signal: AbortSignal; log(s: string): void }) {
    ctx.log("up");
    await new Promise((done) => ctx.signal.addEventListener("abort", done));
    ctx.log("stopped");
  },
};
export const checks = { good: () => true, bad: async () => "the disk is full", odd: () => ({ warn: "the settings set a key" }) };
export function backup(ctx: { args: string[]; env: Record<string, string | undefined> }) {
  writeFileSync(ctx.args[0] + "/dump", ctx.env.ABOX_HOOK ?? "");
}
`;

function entry(): string {
  const dir = mkdtempSync(join(tmpdir(), "extmain-"));
  writeFileSync(join(dir, "main.ts"), entryText);
  writeFileSync(join(dir, "lib.ts"), "export const twice = (n: number): number => n * 2;\n");
  return join(dir, "main.ts");
}

type Run = { code: number | null; out: string; err: string };

function run(args: string[], stdin = "", env: Record<string, string> = {}, during?: (pid: number) => void): Promise<Run> {
  return new Promise((done) => {
    const child = spawn(process.execPath, ["--no-warnings", runner, ...args], { env: { ...process.env, ...env } });
    let out = "";
    let err = "";
    child.stdout.on("data", (d) => (out += d));
    child.stderr.on("data", (d) => {
      err += d;
      if (during && err.includes("up\n")) {
        during(child.pid!);
        during = undefined;
      }
    });
    child.on("close", (code) => done({ code, out, err }));
    child.stdin.end(stdin);
  });
}

test("an entry's op answers {result}; its log goes to stderr; a sibling .ts module imports", async () => {
  const file = entry();
  const req = JSON.stringify({ op: "hello", args: { name: "ada" }, options: { greeting: "hi" }, box: {} });
  const r = await run(["op", "hello", file], req);
  assert.equal(r.code, 0, r.err);
  assert.deepEqual(JSON.parse(r.out), { result: { message: "hi, ada" } });
  assert.match(r.err, /saying it/);
  const d = await run(["op", "doubled", file], "{}");
  assert.deepEqual(JSON.parse(d.out), { result: 4 });
  const s = await run(["op", "sealit", file], "{}");
  assert.deepEqual(JSON.parse(s.out), { result: "ok", seal: { x_key: "v" } });
});

test("a throw answers {error} and fails; a missing export names it", async () => {
  const file = entry();
  const r = await run(["op", "broken", file], "{}");
  assert.equal(r.code, 1);
  assert.deepEqual(JSON.parse(r.out), { error: "no luck" });
  assert.match(r.err, /no luck/);
  const m = await run(["op", "nope", file], "{}");
  assert.equal(m.code, 1);
  assert.match(m.err, /main\.ts exports no op "nope"/);
  const h = await run(["restore", "restore", file]);
  assert.equal(h.code, 1);
  assert.match(h.err, /main\.ts exports no restore function/);
});

test("a check passes on true, fails with its string and warns with {warn} (exit 3, the doctor's warning)", async () => {
  const file = entry();
  assert.equal((await run(["check", "good", file])).code, 0);
  const bad = await run(["check", "bad", file]);
  assert.equal(bad.code, 1);
  assert.match(bad.err, /the disk is full/);
  const odd = await run(["check", "odd", file]);
  assert.equal(odd.code, 3);
  assert.match(odd.err, /the settings set a key/);
});

test("a service's signal aborts on SIGTERM and it exits 0", async () => {
  const file = entry();
  const r = await run(["service", "loop", file], "", {}, (pid) => process.kill(pid, "SIGTERM"));
  assert.equal(r.code, 0, r.err);
  assert.match(r.err, /up\nstopped\n/);
});

test("a data hook gets its arguments and the hook's environment", async () => {
  const file = entry();
  const dump = mkdtempSync(join(tmpdir(), "extmain-dump-"));
  mkdirSync(dump, { recursive: true });
  const r = await run(["backup", "backup", file, dump], "", { ABOX_HOOK: "backup" });
  assert.equal(r.code, 0, r.err);
  assert.equal(readFileSync(join(dump, "dump"), "utf8"), "backup");
});

test("console.log from the entry or an op goes to stderr: the answer stays one JSON object", async () => {
  const r = await run(["op", "chatty", entry()], "{}");
  assert.equal(r.code, 0, r.err);
  assert.deepEqual(JSON.parse(r.out), { result: 1 });
  assert.match(r.err, /imported\nhi\nthere\nagain\n/);
});

test("every kind exits once it is done, even with a handle left open", async () => {
  const started = Date.now();
  const r = await run(["op", "lingering", entry()], "{}");
  assert.equal(r.code, 0, r.err);
  assert.deepEqual(JSON.parse(r.out), { result: "done" });
  assert.ok(Date.now() - started < 10_000);
});

test("a request that is not a JSON object is refused clearly", async () => {
  for (const given of ["null", "[]", "3"]) {
    const r = await run(["op", "hello", entry()], given);
    assert.equal(r.code, 1);
    assert.deepEqual(JSON.parse(r.out), { error: "the op's request is not a JSON object" });
  }
});

test("exports answers the entry's function export names, sorted, whatever form declares them", async () => {
  const dir = mkdtempSync(join(tmpdir(), "extmain-"));
  writeFileSync(join(dir, "lib.ts"), "export function renderAll() { return 1; }\n");
  writeFileSync(join(dir, "main.ts"), 'export { renderAll as render } from "./lib.ts";\nexport let smoke = () => 2;\nexport const data = 3;\n');
  const r = await run(["exports", "-", join(dir, "main.ts")]);
  assert.equal(r.code, 0, r.err);
  assert.deepEqual(JSON.parse(r.out), { result: ["render", "smoke"] });
});

// every kind's context (abox-ext.d.ts Ctx): each logs or returns what it got
const contextEntry = `const seen = (ctx: { options: unknown; box: unknown; env: Record<string, string | undefined> }) =>
  JSON.stringify({ options: ctx.options, box: ctx.box, env: ctx.env.ABOX_SEEN ?? null });
type Ctx = Parameters<typeof seen>[0] & { log(line: string): void };
export const ops = { seen: (_request: unknown, ctx: Ctx) => JSON.parse(seen(ctx)) };
export const checks = { seen: (ctx: Ctx) => { ctx.log("seen " + seen(ctx)); return true; } };
export const services = { seen: async (ctx: Ctx) => ctx.log("seen " + seen(ctx)) };
export function backup(ctx: Ctx & { args: string[] }) { ctx.log("seen " + seen(ctx)); ctx.log("args " + ctx.args.join(",")); }
export function render(_request: unknown, ctx: Ctx) { return JSON.parse(seen(ctx)); }
`;

test("every kind gets options, env and box: an op's options and box are its request's, the others' options ABOX_EXT_OPTIONS", async () => {
  const dir = mkdtempSync(join(tmpdir(), "extmain-"));
  const file = join(dir, "main.ts");
  writeFileSync(file, contextEntry);
  const env = { ABOX_EXT_OPTIONS: '{"greeting":"hi"}', ABOX_SEEN: "given" };
  const logged = (r: Run): unknown => {
    assert.equal(r.code, 0, r.err);
    return JSON.parse(/^seen (.*)$/m.exec(r.err)?.[1] ?? "null");
  };
  const fromEnv = { options: { greeting: "hi" }, box: {}, env: "given" };

  const request = JSON.stringify({ op: "seen", args: {}, options: { greeting: "yo" }, box: { web_origin: "https://box:8443" } });
  const op = await run(["op", "seen", file], request, env);
  assert.deepEqual(JSON.parse(op.out), { result: { options: { greeting: "yo" }, box: { web_origin: "https://box:8443" }, env: "given" } });
  const bare = await run(["op", "seen", file], "{}", env);
  assert.deepEqual(JSON.parse(bare.out), { result: { options: {}, box: {}, env: "given" } });

  assert.deepEqual(logged(await run(["check", "seen", file], "", env)), fromEnv);
  assert.deepEqual(logged(await run(["service", "seen", file], "", env)), fromEnv);
  const hook = await run(["backup", "backup", file, "/dump"], "", env);
  assert.deepEqual(logged(hook), fromEnv);
  assert.match(hook.err, /^args \/dump$/m);
  const exported = await run(["export", "render", file], "{}", env);
  assert.deepEqual(JSON.parse(exported.out), { result: fromEnv });

  for (const malformed of ["{not json", "[1]", "null", '"text"', ""]) {
    const r = await run(["check", "seen", file], "", { ...env, ABOX_EXT_OPTIONS: malformed });
    assert.deepEqual(logged(r), { ...fromEnv, options: {} }, malformed);
  }
});
