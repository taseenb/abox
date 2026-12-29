import { test } from "node:test";
import assert from "node:assert/strict";

import { modelProblemStatus, modelRefusal, type ModelProblem } from "../src/modelcheck.js";
import { publicText } from "../src/publictext.js";

const NO_MODEL: ModelProblem = { kind: "no-model" };
const UNUSABLE: ModelProblem = { kind: "unusable", model: "acme/big-one", detail: "model mismatch: configured acme/big-one, resolved none" };
const SCOPE = { repoUrl: "https://github.com/o/r", otherRepos: [] as string[] };

test("no model: the reply says nothing was started and names both commands that fix it", () => {
  const text = modelRefusal(NO_MODEL, "/abox");
  assert.match(text, /No model is configured/);
  assert.match(text, /nothing was started/i);
  assert.match(text, /`sudo abox model set default PROVIDER\/MODEL`/);
  assert.match(text, /`sudo abox provider login PROVIDER`/);
  assert.match(text, /comment `\/abox` again/);
  assert.doesNotMatch(text, /mention abox/i);
});

test("the reply follows the configured prefix", () => {
  assert.match(modelRefusal(NO_MODEL, "/bot-fix"), /comment `\/bot-fix` again/);
  assert.doesNotMatch(modelRefusal(NO_MODEL, "/bot-fix"), /`\/abox`/);
});

test("the unusable-model reply follows the configured prefix too", () => {
  assert.match(modelRefusal(UNUSABLE, "/bot-fix"), /comment `\/bot-fix` again/);
  assert.doesNotMatch(modelRefusal(UNUSABLE, "/bot-fix"), /`\/abox`/);
});

test("unusable model: names the model and the provider to fix, and does not echo the server's message", () => {
  const text = modelRefusal(UNUSABLE, "/abox");
  assert.match(text, /`acme\/big-one`/);
  assert.match(text, /nothing was started/i);
  assert.match(text, /`sudo abox provider login acme`/);
  assert.match(text, /`sudo abox model set default PROVIDER\/MODEL`/);
  assert.doesNotMatch(text, /mismatch|resolved none/, "the detail is for the log and the CLI, not for a public thread");
});

test("a model id with slashes still yields the right provider in the command", () => {
  const text = modelRefusal({ kind: "unusable", model: "groq/openai/gpt-oss-120b", detail: "x" }, "/abox");
  assert.match(text, /`sudo abox provider login groq`/);
  assert.doesNotMatch(text, /provider login groq\//);
});

test("the replies are static text: no ping, no line that parses as a mention, nothing publicText would change", () => {
  for (const problem of [NO_MODEL, UNUSABLE]) {
    const text = modelRefusal(problem, "/abox");
    assert.equal(text.includes("@"), false, "no @ at all, so nobody is pinged");
    assert.equal(text.split("\n").some((line) => line.trimStart().startsWith("/abox")), false);
    assert.equal(publicText(text, SCOPE), text, "publicText leaves it as it is");
  }
});

const VARIANT: ModelProblem = {
  kind: "unusable",
  model: "acme/big-one#max",
  detail: "model acme/big-one has no variant max on the server (its variants: low, high)",
  cause: "variant",
};

test("an unknown variant: the reply points at the variants, not at the key, and keeps the server's words out", () => {
  const text = modelRefusal(VARIANT, "/abox");
  assert.match(text, /nothing was started/i);
  assert.match(text, /a variant its model does not offer/);
  assert.match(text, /`abox model show`/);
  assert.match(text, /`sudo abox model set default\|small PROVIDER\/MODEL#VARIANT` \(a role's in `extensions.HARNESS.models.roles`\)/);
  assert.doesNotMatch(text, /API key|provider login/);
  assert.doesNotMatch(text, /low, high|has no variant/, "the detail is for the log and the CLI");
  assert.match(text, /comment `\/abox` again/);
  assert.equal(text.includes("@"), false);
  assert.equal(publicText(text, SCOPE), text);
  assert.equal(
    modelProblemStatus(VARIANT),
    "model acme/big-one#max cannot be used (model acme/big-one has no variant max on the server (its variants: low, high)): " +
      "abox model show lists each model's variants; sudo abox model set default|small PROVIDER/MODEL#VARIANT (a role's in extensions.HARNESS.models.roles)",
  );
});

test("the status line the CLI and status.json show", () => {
  assert.equal(modelProblemStatus(NO_MODEL), "no model is configured: sudo abox model set default PROVIDER/MODEL");
  assert.equal(
    modelProblemStatus(UNUSABLE),
    "model acme/big-one cannot be used (model mismatch: configured acme/big-one, resolved none): sudo abox provider login acme",
  );
});

test("checkModels: the lead's model is unpriced when the harness's `models` says so", async () => {
  const { checkModels } = await import("../src/modelcheck.js");
  const config = { model: "p/m", small_model: "", roles: {} } as never;
  const harness = (unpriced?: string[]) => ({
    health: async () => ({ status: "ok", harness: "h", version: "1", instance: "1", ready: true, problems: [] }) as never,
    models: async () => ({ problems: [], ...(unpriced ? { unpriced } : {}) }),
  });
  assert.equal((await checkModels(harness(), config)).unpriced, false);
  assert.equal((await checkModels(harness(["p/m"]), config)).unpriced, true);
  assert.equal((await checkModels(harness(["x/y"]), config)).unpriced, false);
});

test("checkModels: the models request carries the abox slot beside the default and the small model", async () => {
  const { checkModels } = await import("../src/modelcheck.js");
  const asked: Array<Record<string, string>> = [];
  const harness = {
    health: async () => ({ status: "ok", harness: "h", version: "1", instance: "1", ready: true, problems: [] }) as never,
    models: async (body: { roles: Record<string, string> }) => {
      asked.push(body.roles);
      return { problems: [] };
    },
  };
  await checkModels(harness, { model: "p/m", small_model: "p/s", abox_model: "q/a#high", roles: { lead: "p/l" } } as never);
  await checkModels(harness, { model: "p/m", small_model: "", roles: {} } as never);
  assert.deepEqual(asked[0], { default: "p/m", small: "p/s", abox: "q/a#high", triage: "p/m", lead: "p/l", builder: "p/m", reviewer: "p/m", explorer: "p/m" });
  assert.equal("abox" in asked[1]!, false, "unset: no abox key, the default model answers");
  await assert.rejects(checkModels(harness, { model: "p/m", small_model: "", abox_model: "bad", roles: {} } as never), /provider\/model/);
});

test("checkModels: an unusable abox model never stops the runs; a problem names its own model and provider", async () => {
  const { checkModels, modelProblemStatus } = await import("../src/modelcheck.js");
  const config = { model: "p/m", small_model: "s/x", abox_model: "q/a", roles: {} } as never;
  const harness = (problems: Array<{ role: string; ref: string; detail: string }>) => ({
    health: async () => ({ status: "ok", harness: "h", version: "1", instance: "1", ready: true, problems: [] }) as never,
    models: async () => ({ problems }),
  });
  const aboxOnly = await checkModels(harness([{ role: "abox", ref: "q/a", detail: "q/a is not enabled on the server" }]), config);
  assert.equal(aboxOnly.problem, null, "the abox model answers abox ask only");
  assert.ok(aboxOnly.models, "the runs keep their models");
  const small = await checkModels(
    harness([
      { role: "abox", ref: "q/a", detail: "q/a is not enabled on the server" },
      { role: "small", ref: "s/x", detail: "no key" },
    ]),
    config,
  );
  assert.deepEqual(small.problem, { kind: "unusable", model: "s/x", detail: "no key" });
  assert.equal(modelProblemStatus(small.problem!), "model s/x cannot be used (no key): sudo abox provider login s");
});
