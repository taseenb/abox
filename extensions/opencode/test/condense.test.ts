// The opencode extension's condensing (extensions/opencode/src/catalog.ts): OpenCode's integration,
// provider and model lists to agent-harness@1's neutral catalog; the API each provider speaks; the roles' check.
import assert from "node:assert/strict";
import { test } from "node:test";

import { apiOf, checkRoles, condense } from "../src/catalog.ts";

const integrations = { data: [
  { id: "deepseek", name: "DeepSeek", methods: [{ type: "env", names: ["DEEPSEEK_API_KEY"] }] },
  { id: "bedrock", name: "Bedrock", methods: [{ type: "env", names: ["AWS_ACCESS_KEY_ID"] }, { type: "key", form: [{ title: "Region" }] }] },
] };
const providers = { data: [{ id: "deepseek", package: "@opencode/ai/providers/deepseek", settings: { baseURL: "https://api.deepseek.com" } }] };
const models = { data: [
  { providerID: "deepseek", id: "chat", name: "Chat", cost: [{ input: 0.27, output: 1.1 }], limit: { context: 64000, output: 8000 },
    capabilities: { tools: true }, variants: [{ id: "high" }] },
  { providerID: "orphan", id: "m", name: "", cost: [] },
] };

test("condense: providers with key, API and endpoint; models priced or not; an orphan provider joins", () => {
  const got = condense(integrations, providers, models);
  assert.deepEqual(got.providers, [
    { id: "deepseek", name: "DeepSeek", key: { env: ["DEEPSEEK_API_KEY"], sealed: false }, custom: false, api: "openai", base_url: "https://api.deepseek.com" },
    { id: "bedrock", name: "Bedrock", key: { env: ["AWS_ACCESS_KEY_ID"], sealed: false, extra: "Region" }, custom: false },
    { id: "orphan", name: "orphan", key: { env: [], sealed: false }, custom: false },
  ]);
  assert.deepEqual(got.models, [
    { provider: "deepseek", id: "chat", name: "Chat", variants: ["high"], price: { input: 0.27, output: 1.1 }, context: 64000, output: 8000, tools: true },
    { provider: "orphan", id: "m", name: "m" },
  ]);
});

test("apiOf: OpenAI-style packages, the native APIs, else none", () => {
  assert.equal(apiOf("@opencode/ai/providers/zai/coding"), "openai");
  assert.equal(apiOf("@opencode/ai/providers/anthropic"), "anthropic");
  assert.equal(apiOf("@opencode/ai/providers/google"), "gemini");
  assert.equal(apiOf("@opencode/ai/providers/bedrock"), "");
});

test("checkRoles: unknown provider, unknown model, a missing variant", () => {
  const lists = condense(integrations, providers, models);
  const problems = checkRoles({ lead: "deepseek/chat#high", builder: "nope/x", triage: "deepseek/none", reviewer: "deepseek/chat#max" }, lists.providers, lists.models);
  assert.deepEqual(problems.map((p) => [p.role, p.cause ?? ""]), [["builder", ""], ["triage", ""], ["reviewer", "variant"]]);
});

// The Go tests' neutral fixtures (cli/internal/box's fixtureCatalog) are this condensing of the stub's fixtures, as the
// stub answers with every key variable set: a provider without one lists no models.
test("tests/fixtures/opencode/catalog*.json are the stub's fixtures condensed", async () => {
  const { readFileSync } = await import("node:fs");
  const { join } = await import("node:path");
  const { envNames } = await import("../src/catalog.ts");
  const dir = join(import.meta.dirname, "..", "..", "..", "tests", "fixtures", "opencode");
  const read = (f: string) => JSON.parse(readFileSync(join(dir, f), "utf8")) as { data: Array<Record<string, string>> };
  const integ = read("integration-list.json");
  const active = new Set(integ.data.filter((e) => envNames(e).length > 0).map((e) => e.id));
  const only = (d: { data: Array<Record<string, string>> }, k: string) => ({ data: d.data.filter((e) => active.has(e[k]!)) });
  const models = read("model-list.json");
  const online = { data: [...models.data, ...read("model-list-online.json").data] };
  assert.deepEqual(read("catalog.json"), condense(integ, only(read("provider-list.json"), "id"), only(models, "providerID")));
  assert.deepEqual(read("catalog-online.json"), condense(integ, only(read("provider-list.json"), "id"), only(online, "providerID")));
});
