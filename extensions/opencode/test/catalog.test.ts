// The opencode extension's catalog (extensions/opencode/main.ts) asks its private `opencode serve` over HTTP from Node,
// its socket bound to the call's loopback address (ABOX_CALL_LOOPBACK): a networked call's sandbox allows that one
// address on the loopback, and a client whose source address was the kernel's choice (127.0.0.1) is dropped.
// Run over the OpenCode stub (tests/stubs/opencode `serve --hostname H --port P`).
import "./isolate-host.ts";
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const MAIN = join(ROOT, "extensions", "opencode", "main.ts");
const STUB = join(ROOT, "tests", "stubs", "opencode");

function models(loopback: string, online: boolean): Promise<{ answer: unknown; peers: string[] }> {
  const dir = mkdtempSync("/tmp/abox-oc-cat-");
  const peers = join(dir, "peers");
  const script = `const m = await import(${JSON.stringify(MAIN)});
process.stdout.write(JSON.stringify(await m.catalog({ bin: ${JSON.stringify(STUB)}, tmp: ${JSON.stringify(dir)}, online: ${online}, provider: "deepseek" })));`;
  return new Promise((resolve, reject) => {
    execFile(process.execPath, ["--input-type=module", "-e", script], {
      env: { PATH: process.env.PATH ?? "", ABOX_CALL_LOOPBACK: loopback, OPENCODE_STUB_PEERS: peers }, timeout: 60_000,
    }, (error, stdout, stderr) => {
      try {
        if (error) return reject(new Error(`${error.message}: ${stderr}`));
        let lines: string[] = [];
        try {
          lines = readFileSync(peers, "utf8").split("\n").filter(Boolean);
        } catch {
          // no request reached the server
        }
        resolve({ answer: JSON.parse(stdout), peers: lines });
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    });
  });
}

for (const online of [false, true]) {
  test(`models (online ${online}) asks the server over HTTP from the call's loopback address`, async () => {
    const { answer, peers } = await models("127.0.0.1", online);
    const data = (answer as { models?: { provider: string }[] }).models ?? [];
    assert.ok(data.length > 0 && data.every((m) => m.provider === "deepseek"), JSON.stringify(answer));
    assert.ok(peers.length >= 2, `requests seen: ${peers.join(",")}`);
    assert.deepEqual([...new Set(peers.map((p) => p.replace(/^::ffff:/, "")))], ["127.0.0.1"]);
  });
}

test("on Linux, a call loopback of 127.0.0.2 is the source of every request", { skip: process.platform !== "linux" }, async () => {
  const { answer, peers } = await models("127.0.0.2", true);
  assert.ok(Array.isArray((answer as { models?: unknown }).models), JSON.stringify(answer));
  assert.ok(peers.length >= 2);
  assert.deepEqual([...new Set(peers.map((p) => p.replace(/^::ffff:/, "")))], ["127.0.0.2"]);
});

test("the answer is the neutral shape: no OpenCode JSON crosses the export", async () => {
  const { answer } = await models("127.0.0.1", false);
  const a = answer as Record<string, unknown>;
  assert.deepEqual(Object.keys(a).sort(), ["models", "next", "providers"]);
  const allowedP = new Set(["id", "name", "key", "custom", "api", "base_url"]);
  const allowedM = new Set(["provider", "id", "name", "price", "context", "output", "tools", "variants", "default_variant"]);
  for (const p of a.providers as Record<string, unknown>[]) for (const k of Object.keys(p)) assert.ok(allowedP.has(k), `provider key ${k}`);
  for (const m of a.models as Record<string, unknown>[]) for (const k of Object.keys(m)) assert.ok(allowedM.has(k), `model key ${k}`);
});

/** One catalog or models question over the stub with its log (and fixtures, when given): the answer and the log's lines. */
function asked(call: string, fixtures?: string): Promise<{ answer: unknown; log: string[] }> {
  const dir = mkdtempSync("/tmp/abox-oc-one-");
  const log = join(dir, "log");
  const script = `const m = await import(${JSON.stringify(MAIN)});
process.stdout.write(JSON.stringify(await m.${call}({ bin: ${JSON.stringify(STUB)}, tmp: ${JSON.stringify(dir)}, roles: { default: "deepseek/deepseek-flash" } })));`;
  return new Promise((resolve, reject) => {
    execFile(process.execPath, ["--input-type=module", "-e", script], {
      env: { PATH: process.env.PATH ?? "", OPENCODE_STUB_LOG: log, ...(fixtures ? { OPENCODE_STUB_FIXTURES: fixtures } : {}) }, timeout: 60_000,
    }, (error, stdout, stderr) => {
      try {
        if (error) return reject(new Error(`${error.message}: ${stderr}`));
        resolve({ answer: JSON.parse(stdout), log: readFileSync(log, "utf8").split("\n").filter(Boolean) });
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    });
  });
}

const extraOf = (answer: unknown, id: string): string | undefined =>
  ((answer as { providers?: Array<{ id: string; key: { extra?: string } }> }).providers ?? []).find((p) => p.id === id)?.key.extra;

test("a question starts one private server, every key variable of the pinned binary set, its key forms said as with none set", async () => {
  for (const call of ["catalog", "models"]) {
    const { answer, log } = await asked(call);
    assert.equal(log.filter((line) => line === "opencode serve").length, 1, `${call}: ${log.join("\n")}`);
    assert.match(log.find((line) => line.startsWith("opencode api model.list ")) ?? "", /set=.*ANTHROPIC_API_KEY.*DEEPSEEK_API_KEY.* foreign=$/);
    if (call === "catalog") assert.equal(extraOf(answer, "azure"), "Enter Azure Resource Name", "the form the server dropped, from the table");
    else assert.deepEqual(answer, { problems: [] });
  }
});

test("a binary naming a key variable the table lacks is asked: a server with none set, then one with its own", async () => {
  const fixtures = mkdtempSync("/tmp/abox-oc-fx-");
  try {
    const src = join(ROOT, "tests", "fixtures", "opencode");
    for (const name of ["provider-list.json", "model-list.json"]) writeFileSync(join(fixtures, name), readFileSync(join(src, name)));
    const list = JSON.parse(readFileSync(join(src, "integration-list.json"), "utf8")) as { data: unknown[] };
    list.data.push({ id: "acme", name: "Acme", methods: [{ type: "env", names: ["ACME_NEW_API_KEY"] }], connections: [] });
    writeFileSync(join(fixtures, "integration-list.json"), JSON.stringify(list));
    const { answer, log } = await asked("catalog", fixtures);
    assert.equal(log.filter((line) => line === "opencode serve").length, 3, log.join("\n"));
    assert.match(log.filter((line) => line.startsWith("opencode api model.list ")).at(-1) ?? "", /set=.*ACME_NEW_API_KEY/);
    assert.equal(extraOf(answer, "azure"), "Enter Azure Resource Name");
    assert.ok(((answer as { providers: Array<{ id: string }> }).providers).some((p) => p.id === "acme"));
  } finally {
    rmSync(fixtures, { recursive: true, force: true });
  }
});
