// The opencode extension's service seen from the core (the cases of ext-opencode-server that need agentd's own
// code, the rest are extensions/opencode/test/server.test.ts): agentd's HTTP client over the service (the model check, the
// catalog's prices, a model_unusable error), the extension's copy of the core's references and texts held equal to the
// core's, and the password masked in every answer.
import assert from "node:assert/strict";
import { type ChildProcess, spawn } from "node:child_process";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { HARNESS_CALL_MS, HEADLESS_REJECTION, WAKE_TEXT, boundText as coreBoundText } from "../src/harness/neutral.js";
import { modelString as coreModelString, parseModelRef as coreParseModelRef } from "../src/config.js";
import { httpHarness } from "../src/contracts-http.js";
import { isHarnessError } from "../src/contracts.js";
import * as refs from "../../extensions/opencode/src/refs.ts";
import { PASSWORD, startFakeServer, type FakeServer } from "./e2e-harness.js";

const ROOT = join(import.meta.dirname, "..", "..");
const SERVER = join(ROOT, "extensions", "opencode", "src", "server.ts");
const STUB = join(ROOT, "tests", "stubs", "opencode");
const MODEL = { providerID: "deepseek", id: "deepseek-flash" };
const REF = `${MODEL.providerID}/${MODEL.id}`;

interface Service {
  socket: string;
  directory: string;
  child: ChildProcess;
  out: () => string;
  exited: Promise<number | null>;
}

/** The service on a socket of its own, its child the stub's `serve` (a wrapper, as a box's is); `fail`: the child fails. */
async function service(t: TestContext, server: FakeServer, options: { fail?: boolean } = {}): Promise<Service> {
  const dir = mkdtempSync("/tmp/abox-oc-");
  const directory = mkdtempSync("/tmp/abox-oc-w-");
  const wrapper = join(dir, "wrapper");
  writeFileSync(wrapper, `#!/bin/sh\nexec "${STUB}" serve\n`);
  chmodSync(wrapper, 0o755);
  const socket = join(dir, "opencode.sock");
  const child = spawn(process.execPath, [SERVER, socket], {
    env: {
      PATH: process.env.PATH ?? "",
      // OpenCode's client: the runner's copy (test/isolate-host.ts), the box's pin otherwise
      OPENCODE_CLIENT_MODULE: process.env.OPENCODE_CLIENT_MODULE ?? "",
      ABOX_HARNESS_URL: server.url,
      OPENCODE_SERVER_PASSWORD: PASSWORD,
      OPENCODE_SERVER_COMMAND: wrapper,
      // the service's data folder (an ask's private folders go beside the database)
      OPENCODE_DB: join(dir, "opencode.db"),
      ...(options.fail ? { OPENCODE_STUB_FAIL: "1" } : {}),
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  child.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  child.stderr?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  const exited = new Promise<number | null>((resolve) => child.once("exit", (code) => resolve(code)));
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    await exited;
    rmSync(dir, { recursive: true, force: true });
    rmSync(directory, { recursive: true, force: true });
  });
  if (!options.fail) {
    const deadline = Date.now() + 10_000;
    while (!out.includes('"msg":"listening"')) {
      if (Date.now() > deadline || child.exitCode !== null) throw new Error(`the service did not listen: ${out}`);
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  }
  return { socket, directory, child, out: () => out, exited };
}

async function fakeOpenCode(t: TestContext): Promise<FakeServer> {
  const server = await startFakeServer(MODEL);
  t.after(() => server.close());
  return server;
}


test("the service through agentd's client: the model check of a configuration, the catalog's prices, a model_unusable error", async (t) => {
  const s = await service(t, await fakeOpenCode(t));
  const harness = httpHarness({ socket: s.socket });
  const health = await harness.health();
  assert.deepEqual([health.harness, health.ready, health.problems], ["opencode", true, []]);
  assert.deepEqual(await harness.models({ roles: { default: REF, lead: REF, builder: REF, reviewer: REF, triage: REF } }), { problems: [] });
  const unusable = await harness.models({ roles: { default: REF, builder: "deepseek/nope", lead: REF, reviewer: REF, triage: REF } });
  assert.equal(unusable.problems.length, 1);
  assert.equal(unusable.problems[0]?.role, "default");
  assert.match(unusable.problems[0]?.detail ?? "", /^model for role `builder` not usable: deepseek\/nope is not enabled on the server/);
  const catalog = await harness.catalog();
  const model = catalog.models.find((m) => m.provider === MODEL.providerID && m.id === MODEL.id);
  assert.ok(model, JSON.stringify(catalog));
  assert.ok(model.price === undefined || typeof model.price.input === "number", "absent: unpriced");
  await assert.rejects(harness.create({ role: "lead", directory: s.directory, title: "t", model: "no-slash" }), (error: unknown) =>
    isHarnessError(error) && error.kind === "model_unusable" && /must be provider\/model/.test(error.message));
});

test("the extension's copy of the core's references and texts is the core's", () => {
  for (const value of ["deepseek/deepseek-flash", "openai/gpt-oss-120b#high", " groq/x ", "bad", "a/b#", "a/#v"]) {
    let core: unknown;
    let ext: unknown;
    try {
      core = coreParseModelRef(value);
    } catch (error) {
      core = String(error);
    }
    try {
      ext = refs.parseModelRef(value);
    } catch (error) {
      ext = String(error);
    }
    assert.deepEqual(ext, core, value);
  }
  assert.equal(refs.modelString({ providerID: "a", id: "b", variant: "c" }), coreModelString({ providerID: "a", id: "b", variant: "c" }));
  assert.deepEqual([refs.HARNESS_CALL_MS, refs.WAKE_TEXT, refs.HEADLESS_REJECTION, refs.boundText(50)], [HARNESS_CALL_MS, WAKE_TEXT, HEADLESS_REJECTION, coreBoundText(50)]);
});

test("no answer carries the server password: agentd does not hold it to mask it", async (t) => {
  const { serve } = await import("../../contracts/agent-harness@1/serve.ts");
  const { MASKED } = await import("../../contracts/lib/serve.ts");
  const dir = mkdtempSync("/tmp/abox-oc-m-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const said = `a tool printed ${PASSWORD} twice: ${PASSWORD}`;
  const harness = { health: async () => ({ ok: true, harness: "opencode", version: said, instance: "1", ready: true, problems: [] }) } as unknown as Parameters<typeof serve>[0]["harness"];
  const serving = await serve({ socket: join(dir, "h.sock"), harness, secrets: [PASSWORD], errorText: String });
  t.after(() => serving.close());
  const client = httpHarness({ socket: serving.at }) as unknown as { health: () => Promise<{ version: string }> };
  const health = await client.health();
  assert.equal(health.version, `a tool printed ${MASKED} twice: ${MASKED}`);
});

test("a failure reaches the core with its kind, its text and its hint; any other error is unavailable", async (t) => {
  const { serve } = await import("../../contracts/agent-harness@1/serve.ts");
  const { HarnessError } = await import("../../contracts/agent-harness@1/types.ts");
  const dir = mkdtempSync("/tmp/abox-oc-f-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  let thrown: Error = new HarnessError("rejected", "no key", { hint: "sudo abox secret set KEY" });
  const harness = { health: async () => { throw thrown; } } as unknown as Parameters<typeof serve>[0]["harness"];
  const serving = await serve({ socket: join(dir, "h.sock"), harness, secrets: [], errorText: () => "said by the harness" });
  t.after(() => serving.close());
  const client = httpHarness({ socket: serving.at });
  await assert.rejects(client.health(), (error: unknown) => isHarnessError(error) && error.kind === "rejected"
    && error.message.includes("no key") && error.hint === "sudo abox secret set KEY");
  thrown = new TypeError("broken");
  await assert.rejects(client.health(), (error: unknown) => isHarnessError(error) && error.kind === "unavailable" && error.message.includes("said by the harness"));
});

// ask: a session of the `ask` agent, which the render writes beside the role agents and which denies every action.
