import "./isolate-host.js";
import assert from "node:assert/strict";
import test from "node:test";
import { harnessOf, parseConfig } from "../src/config.js";

// the runner holds no harness's name: the box's harness is its unit's ABOX_HARNESS, which the apply
// renders from the active manifest; its option models is the model choice, whatever its id.
const base = { schema_version: 4, admin_user: "admin", repos: [], limits: {} };

test("the harness is the unit's ABOX_HARNESS, an extension id or none", () => {
  assert.equal(harnessOf({ ABOX_HARNESS: "stubharness" }), "stubharness");
  assert.equal(harnessOf({ ABOX_HARNESS: "../etc" }), "");
  assert.equal(harnessOf({}), "");
});

test("a third harness's models are read by its id", () => {
  const c = parseConfig({ ...base, extensions: { stubharness: { models: { default: "stub/echo" } }, opencode: { models: { default: "x/y" } } } }, "stubharness");
  assert.equal(c.model, "stub/echo");
  assert.equal(parseConfig({ ...base, extensions: { stubharness: { models: { default: "stub/echo" } } } }, "").model, "");
});
