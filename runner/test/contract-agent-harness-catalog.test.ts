// agent-harness@1's catalog: the neutral answer a harness's `catalog` export and route give, searched
// and paged by the contract's own helper (contracts/agent-harness@1/catalog.ts) over the harness's full lists.
import assert from "node:assert/strict";
import { test } from "node:test";

import { answerCatalog, type CatalogModel, type CatalogProvider } from "../../contracts/agent-harness@1/catalog.ts";

const P = (id: string, env: string[] = []): CatalogProvider => ({ id, name: id.toUpperCase(), key: { env, sealed: false }, custom: false });
const M = (provider: string, id: string, extra: Partial<CatalogModel> = {}): CatalogModel => ({ provider, id, name: id, variants: [], ...extra });

const providers = [P("a", ["A_KEY"]), P("b", ["B_KEY"]), P("c")];
const models = [M("a", "one"), M("a", "two", { name: "Second" }), M("b", "big-one"), M("b", "x"), M("c", "y")];

test("no question: every provider and model, no next page", () => {
  const got = answerCatalog(providers, models, {});
  assert.equal(got.providers.length, 3);
  assert.equal(got.models.length, 5);
  assert.equal(got.next, null);
});

test("provider: that provider and its models only", () => {
  const got = answerCatalog(providers, models, { provider: "b" });
  assert.deepEqual(got.providers.map((p) => p.id), ["b"]);
  assert.deepEqual(got.models.map((m) => m.id), ["big-one", "x"]);
});

test("query: a case-insensitive match on provider/id or the name", () => {
  assert.deepEqual(answerCatalog(providers, models, { query: "ONE" }).models.map((m) => `${m.provider}/${m.id}`), ["a/one", "b/big-one"]);
  assert.deepEqual(answerCatalog(providers, models, { query: "second" }).models.map((m) => m.id), ["two"]);
  assert.deepEqual(answerCatalog(providers, models, { query: "b/" }).models.map((m) => m.id), ["big-one", "x"]);
});

test("query: an alias names its model too", () => {
  const aliased = [...models, M("a", "long-id-3", { aliases: ["short"] })];
  assert.deepEqual(answerCatalog(providers, aliased, { query: "SHORT" }).models.map((m) => m.id), ["long-id-3"]);
});

test("limit and cursor page the models; next is the cursor of the following page", () => {
  const first = answerCatalog(providers, models, { limit: 2 });
  assert.deepEqual(first.models.map((m) => m.id), ["one", "two"]);
  assert.equal(first.next, "2");
  const second = answerCatalog(providers, models, { limit: 2, cursor: first.next ?? "" });
  assert.deepEqual(second.models.map((m) => m.id), ["big-one", "x"]);
  const last = answerCatalog(providers, models, { limit: 2, cursor: second.next ?? "" });
  assert.deepEqual(last.models.map((m) => m.id), ["y"]);
  assert.equal(last.next, null);
});

test("sealed marks the providers whose key the box holds", () => {
  const got = answerCatalog(providers, models, { sealed: ["b"] });
  assert.deepEqual(got.providers.map((p) => [p.id, p.key.sealed]), [["a", false], ["b", true], ["c", false]]);
});

test("a bad cursor or limit is refused", () => {
  assert.throws(() => answerCatalog(providers, models, { cursor: "x" }), /cursor/);
  assert.throws(() => answerCatalog(providers, models, { limit: -1 }), /limit/);
});

test("sealed: those providers' models first, the harness's order kept within each group", () => {
  const got = answerCatalog(providers, models, { sealed: ["b", "c"] });
  assert.deepEqual(got.models.map((m) => `${m.provider}/${m.id}`), ["b/big-one", "b/x", "c/y", "a/one", "a/two"]);
  assert.deepEqual(answerCatalog(providers, models, { sealed: ["b"], limit: 1, cursor: "1" }).models.map((m) => m.id), ["x"]);
});
