import { test } from "node:test";
import assert from "node:assert/strict";

import { harnessByWord, installedHarnessesOf, optionsOf } from "../src/config-harnesses.js";
import { parseConfig } from "../src/config.js";

// agentd reads every installed harness's models (ABOX_HARNESSES), and the harness a repository or a
// project names for its runs.

const doc = (extra: Record<string, unknown> = {}): Record<string, unknown> => ({
  schema_version: 4,
  admin_user: "admin",
  repos: [{ slug: "o/r", base: "main", harness: "claude-code" }, { slug: "o/s", base: "main" }],
  projects: [{ name: "shop", repos: ["o/s"], harness: "opencode" }],
  extensions: {
    opencode: { models: { default: "p/m", small: "p/s" } },
    "claude-code": { models: { default: "anthropic/claude-sonnet-5-5", roles: { triage: "anthropic/claude-haiku-5-5" } } },
    docker: {},
  },
  ...extra,
});

test("ABOX_HARNESSES gives each installed harness's id and alias; a malformed pair is left out", () => {
  assert.deepEqual(installedHarnessesOf({ ABOX_HARNESSES: "opencode:opencode,claude-code:claude" }), [
    { id: "opencode", alias: "opencode" },
    { id: "claude-code", alias: "claude" },
  ]);
  assert.deepEqual(installedHarnessesOf({ ABOX_HARNESSES: "a:b:c,Bad:x,opencode:opencode,opencode:oc," }), [{ id: "opencode", alias: "opencode" }]);
  assert.deepEqual(installedHarnessesOf({}), []);
});

test("a word names an installed harness by its id or its alias, else none", () => {
  const installed = installedHarnessesOf({ ABOX_HARNESSES: "opencode:opencode,claude-code:claude" });
  assert.equal(harnessByWord(installed, "claude"), "claude-code");
  assert.equal(harnessByWord(installed, "claude-code"), "claude-code");
  assert.equal(harnessByWord(installed, "opencode"), "opencode");
  assert.equal(harnessByWord(installed, "codex"), null);
});

test("every installed harness's models are read; the default's stay the configuration's own fields", () => {
  const config = parseConfig(doc(), "opencode", ["opencode", "claude-code"]);
  assert.equal(config.model, "p/m");
  assert.deepEqual(config.harnesses, {
    "claude-code": {
      model: "anthropic/claude-sonnet-5-5",
      small_model: "",
      roles: { triage: "anthropic/claude-haiku-5-5" },
    },
  });
  assert.deepEqual(optionsOf(config, "opencode", "opencode"), { model: "p/m", small_model: "p/s", roles: {} });
  assert.equal(optionsOf(config, "opencode", "claude-code")?.model, "anthropic/claude-sonnet-5-5");
  assert.equal(optionsOf(config, "opencode", "codex"), null);
});

test("a harness not installed, or installed and not configured, is not read", () => {
  assert.equal(parseConfig(doc(), "opencode", ["opencode"]).harnesses, undefined);
  const bare = doc();
  delete (bare.extensions as Record<string, unknown>)["claude-code"];
  assert.equal(parseConfig(bare, "opencode", ["opencode", "claude-code"]).harnesses, undefined);
});

test("another harness's malformed models are refused with its own key", () => {
  const bad = doc();
  (bad.extensions as Record<string, Record<string, unknown>>)["claude-code"] = { models: { default: "nope" } };
  assert.throws(() => parseConfig(bad, "opencode", ["opencode", "claude-code"]), /extensions\.claude-code\.models\.default must be provider\/model/);
  // and the default's own key is the one named after it is read (MODELS_KEY)
  const badDefault = doc();
  (badDefault.extensions as Record<string, Record<string, unknown>>).opencode = { models: { default: "nope" } };
  assert.throws(() => parseConfig(badDefault, "opencode", ["opencode", "claude-code"]), /extensions\.opencode\.models\.default/);
});

test("a repository's and a project's harness are read; a malformed one is refused", () => {
  const config = parseConfig(doc(), "opencode", []);
  assert.equal(config.repos[0]?.harness, "claude-code");
  assert.equal(config.repos[1]?.harness, undefined);
  assert.equal(config.projects[0]?.harness, "opencode");
  const bad = doc({ repos: [{ slug: "o/r", base: "main", harness: "Claude Code" }] });
  delete bad.projects;
  assert.throws(() => parseConfig(bad, "opencode", []), /repos\[0\]\.harness must be a harness's id/);
});
