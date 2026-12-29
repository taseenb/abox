// The doctor's harness probe (`runner/src/doctor.ts`, run by `sudo abox doctor`): agent-harness@1 on its provider's
// socket (no server password, no OpenCode client in the core), `health` then `models` with the deployed
// configuration's models. One JSON line out.
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { fakeAgentHarness, serveHarness, UNUSABLE_MODEL, type FakeHarnessSeed } from "../../contracts/agent-harness@1/fake.ts";

const runnerDir = join(import.meta.dirname, "..");
const tsxBin = join(runnerDir, "node_modules", ".bin", "tsx");
const doctorSrc = join(runnerDir, "src", "doctor.ts");

interface World {
  dir: string;
  config: string;
  svc: string;
  close: () => Promise<void>;
}

async function world(t: { after: (fn: () => Promise<void>) => void }, models: Record<string, unknown> | null, seed?: FakeHarnessSeed): Promise<World> {
  const dir = mkdtempSync("/tmp/abox-dp-");
  const config = join(dir, "config.json");
  writeFileSync(config, `${JSON.stringify({ schema_version: 4, repos: [], ...(models ? { extensions: { opencode: { models } } } : {}), limits: {} })}\n`);
  const svc = join(dir, "svc");
  let close = async (): Promise<void> => {};
  if (seed !== undefined) {
    mkdirSync(join(svc, "agent-harness-1"), { recursive: true });
    const serving = await serveHarness(join(svc, "agent-harness-1", "opencode.sock"), fakeAgentHarness(seed));
    close = () => serving.close();
  }
  const w = { dir, config, svc, close };
  t.after(async () => {
    await w.close();
    rmSync(dir, { recursive: true, force: true });
  });
  return w;
}

function runDoctor(w: World, args: string[] = []): Promise<{ code: number; out: Record<string, unknown> }> {
  return new Promise((resolve) => {
    execFile(tsxBin, [doctorSrc, ...args], { env: { ...process.env, ABOX_AGENTD_CONFIG: w.config, ABOX_SVC_DIR: w.svc } },
      (error, stdout) => {
        const lines = stdout.trim().split("\n");
        assert.equal(lines.length, 1, `one JSON line: ${stdout}`);
        resolve({ code: error ? Number(error.code ?? 1) : 0, out: JSON.parse(lines[0] ?? "{}") as Record<string, unknown> });
      });
  });
}

const MODELS = { default: "deepseek/deepseek-flash", small: "deepseek/deepseek-flash" };
const HEALTH = { harness: "opencode", version: "2.4.1", instance: "4242" };

test("the probe reports the harness's version, its instance and the configured models", async (t) => {
  const w = await world(t, { ...MODELS, roles: { builder: "deepseek/deepseek-pro#max" } }, { health: HEALTH });
  const { code, out } = await runDoctor(w);
  assert.equal(code, 0);
  assert.deepEqual(out, {
    ok: true, version: "2.4.1", pid: 4242, instance: "4242", model: "deepseek/deepseek-flash",
    models: { triage: "deepseek/deepseek-flash", lead: "deepseek/deepseek-flash", builder: "deepseek/deepseek-pro#max", reviewer: "deepseek/deepseek-flash",
      explorer: "deepseek/deepseek-flash" },
  });
});

test("the probe reports a model the harness cannot use as a problem the CLI words", async (t) => {
  const w = await world(t, { default: UNUSABLE_MODEL }, { health: HEALTH });
  const { code, out } = await runDoctor(w);
  assert.equal(code, 1);
  assert.equal(out.ok, false);
  assert.equal(out.problem, "unusable");
  assert.equal(out.model, UNUSABLE_MODEL);
  assert.equal(out.provider, "fake");
});

test("a harness that is not ready fails with its problems", async (t) => {
  const w = await world(t, MODELS, { health: { ...HEALTH, ready: false, problems: ["OpenCode server 9.0.0 is not compatible"] } });
  const { code, out } = await runDoctor(w, ["--no-model-check"]);
  assert.equal(code, 1);
  assert.deepEqual(out, { ok: false, error: "OpenCode server 9.0.0 is not compatible" });
});

test("with no model the probe says so and needs no harness; --no-model-check asks health only", async (t) => {
  const none = await world(t, null);
  const { code, out } = await runDoctor(none);
  assert.equal(code, 1);
  assert.equal(out.problem, "no-model");
  const w = await world(t, null, { health: HEALTH });
  assert.deepEqual(await runDoctor(w, ["--no-model-check"]), { code: 0, out: { ok: true, version: "2.4.1", pid: 4242, instance: "4242", model: null } });
});

test("no harness found is a failure naming agent-harness@1", async (t) => {
  const w = await world(t, MODELS);
  const { code, out } = await runDoctor(w, ["--no-model-check"]);
  assert.equal(code, 1);
  assert.match(String(out.error), /no harness is installed \(agent-harness@1\)/);
});
