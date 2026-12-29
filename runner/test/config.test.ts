import { test } from "node:test";
import assert from "node:assert/strict";

import {
  configuredModel,
  describeModels,
  modelStrings,
  parseConfig,
  parseModelRef,
  resolveRoleModels,
  roleModel,
  baseModelStrings,
  modelString,
} from "../src/config.js";
import { modelsConfig } from "./models-config.ts";

const base = { schema_version: 4, repos: [] };

test("only schema 4 is accepted", () => {
  assert.throws(() => parseConfig({ repos: [] }), /schema_version must be 4, got undefined$/);
  assert.throws(() => parseConfig({ schema_version: 3, repos: [] }), /schema_version must be 4, got 3$/);
  assert.throws(() => parseConfig({ schema_version: 5, repos: [] }), /schema_version must be 4, got 5$/);
  assert.throws(() => parseConfig({ schema_version: "4", repos: [] }), /schema_version must be 4, got "4"$/);
  assert.equal(parseConfig(base).repos.length, 0);
});

test("the extensions and a repository's settings are the CLI's: the daemon ignores them", () => {
  const config = parseConfig({
    ...base,
    repos: [{ slug: "o/r", base: "main", settings: { hindsight: { bank: "x" } } }],
    extensions: { docker: {}, hindsight: { ports: { ui: 9999 } } },
  });
  assert.equal(config.repos.length, 1);
  assert.equal("extensions" in config, false);
  assert.equal("settings" in (config.repos[0] as object), false);
});

test("defaults: /abox prefix, no roles, no provider env, limits of 2 per run and 15 per day", () => {
  const config = parseConfig(base);
  assert.deepEqual(config.mentions, { prefix: "/abox" });
  assert.deepEqual(config.roles, {});
  assert.deepEqual(config.providerEnv, []);
  assert.deepEqual(config.limits, {
    max_fix_loops: 2,
    max_cost_per_run_usd: 2,
    max_cost_per_day_usd: 15,
    trail_retention_days: 30,
    trail_max_mb: 1024,
    max_parallel_runs: "auto",
    max_builders_per_run: 1,
    stall_min: 10,
    stall_nudge: true,
    max_run_min: 0,
    max_sessions: 50,
    max_question_rounds: 5,
  });
});

test("the mention prefix is validated like the shell validator does", () => {
  assert.equal(parseConfig({ ...base, mentions: { prefix: "/bot-fix" } }).mentions.prefix, "/bot-fix");
  assert.equal(parseConfig({ ...base, mentions: {} }).mentions.prefix, "/abox");
  for (const prefix of ["abox", "/Abox", "/a b", "//abox", "/abox!", "", 5]) {
    assert.throws(() => parseConfig({ ...base, mentions: { prefix } }), /mentions\.prefix/, String(prefix));
  }
  assert.throws(() => parseConfig({ ...base, mentions: [] }), /mentions must be an object/);
});

test("cost limits are numbers >= 0, and 0 disables a limit", () => {
  const limits = parseConfig({
    ...base,
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 0, max_cost_per_day_usd: 40.5 },
  }).limits;
  assert.deepEqual(limits, {
    max_fix_loops: 3,
    max_cost_per_run_usd: 0,
    max_cost_per_day_usd: 40.5,
    trail_retention_days: 30,
    trail_max_mb: 1024,
    max_parallel_runs: "auto",
    max_builders_per_run: 1,
    stall_min: 10,
    stall_nudge: true,
    max_run_min: 0,
    max_sessions: 50,
    max_question_rounds: 5,
  });
  assert.throws(() => parseConfig({ ...base, limits: { max_cost_per_run_usd: -1 } }), /max_cost_per_run_usd/);
  assert.throws(() => parseConfig({ ...base, limits: { max_cost_per_day_usd: "5" } }), /max_cost_per_day_usd/);
  assert.throws(() => parseConfig({ ...base, limits: { max_fix_loops: -1 } }), /max_fix_loops/);
  assert.throws(() => parseConfig({ ...base, limits: { max_fix_loops: 1.5 } }), /max_fix_loops must be a whole number/);
  assert.equal(parseConfig({ ...base, limits: { max_fix_loops: 0 } }).limits.max_fix_loops, 0);
});

test("trail retention: whole days and a size cap in MB, optional, 0 turns each off", () => {
  const limits = parseConfig({ ...base, limits: { trail_retention_days: 7, trail_max_mb: 256.5 } }).limits;
  assert.equal(limits.trail_retention_days, 7);
  assert.equal(limits.trail_max_mb, 256.5);
  const off = parseConfig({ ...base, limits: { trail_retention_days: 0, trail_max_mb: 0 } }).limits;
  assert.equal(off.trail_retention_days, 0, "0 keeps trails forever");
  assert.equal(off.trail_max_mb, 0, "0 is no size cap");
  assert.throws(() => parseConfig({ ...base, limits: { trail_retention_days: -1 } }), /trail_retention_days/);
  assert.throws(() => parseConfig({ ...base, limits: { trail_retention_days: 1.5 } }), /trail_retention_days must be a whole number/);
  assert.throws(() => parseConfig({ ...base, limits: { trail_retention_days: "30" } }), /trail_retention_days/);
  assert.throws(() => parseConfig({ ...base, limits: { trail_max_mb: -5 } }), /trail_max_mb/);
  assert.throws(() => parseConfig({ ...base, limits: { trail_max_mb: "1024" } }), /trail_max_mb/);
});

test("max_parallel_runs: \"auto\" by default, or a whole number from 1 to 16", () => {
  assert.equal(parseConfig({ ...base, limits: { max_parallel_runs: "auto" } }).limits.max_parallel_runs, "auto");
  assert.equal(parseConfig({ ...base, limits: { max_parallel_runs: 7 } }).limits.max_parallel_runs, 7);
  for (const bad of [0, 17, 1.5, "2", "AUTO", null]) {
    assert.throws(() => parseConfig({ ...base, limits: { max_parallel_runs: bad } }), /max_parallel_runs must be "auto" or a whole number from 1 to 16/, String(bad));
  }
});

test("max_builders_per_run: 1 by default, or a whole number from 1 to 6", () => {
  assert.equal(parseConfig({ ...base, limits: {} }).limits.max_builders_per_run, 1);
  assert.equal(parseConfig({ ...base, limits: { max_builders_per_run: 2 } }).limits.max_builders_per_run, 2);
  assert.equal(parseConfig({ ...base, limits: { max_builders_per_run: 6 } }).limits.max_builders_per_run, 6);
  for (const bad of [0, 7, 1.5, "2", null, -1]) {
    assert.throws(() => parseConfig({ ...base, limits: { max_builders_per_run: bad } }), /max_builders_per_run must be a whole number from 1 to 6/, String(bad));
  }
});

test("the stalled-run keys: a window of 10 minutes with the nudge, no run limit; 0 turns each off", () => {
  const limits = parseConfig({ ...base, limits: { stall_min: 0.02, stall_nudge: false, max_run_min: 90 } }).limits;
  assert.deepEqual([limits.stall_min, limits.stall_nudge, limits.max_run_min], [0.02, false, 90]);
  const off = parseConfig({ ...base, limits: { stall_min: 0, max_run_min: 0 } }).limits;
  assert.deepEqual([off.stall_min, off.stall_nudge, off.max_run_min], [0, true, 0]);
  for (const bad of [-1, "10", null, true]) {
    assert.throws(() => parseConfig({ ...base, limits: { stall_min: bad } }), /limits\.stall_min must be a number >= 0/, String(bad));
    assert.throws(() => parseConfig({ ...base, limits: { max_run_min: bad } }), /limits\.max_run_min must be a number >= 0/, String(bad));
  }
  for (const bad of ["yes", 1, null, "true"]) {
    assert.throws(() => parseConfig({ ...base, limits: { stall_nudge: bad } }), /limits\.stall_nudge must be true or false/, String(bad));
  }
});

test("repos[].max_parallel_runs: 1 by default, or a whole number from 1 to 4", () => {
  const repo = { slug: "o/r", base: "main" };
  assert.equal(parseConfig({ ...base, repos: [repo] }).repos[0]?.max_parallel_runs, 1);
  assert.equal(parseConfig({ ...base, repos: [{ ...repo, max_parallel_runs: 4 }] }).repos[0]?.max_parallel_runs, 4);
  for (const bad of [0, 5, 1.5, "2", "auto", null]) {
    assert.throws(() => parseConfig({ ...base, repos: [{ ...repo, max_parallel_runs: bad }] }), /repos\[0\]\.max_parallel_runs must be a whole number from 1 to 4/, String(bad));
  }
});

test("roles are optional provider/model references for known roles", () => {
  const config = parseConfig({
    ...base,
    ...modelsConfig({
      model: "deepseek/deepseek-flash",
      roles: { lead: "deepseek/deepseek-pro", reviewer: "deepseek/deepseek-flash" },
    }),
  });
  assert.deepEqual(config.roles, { lead: "deepseek/deepseek-pro", reviewer: "deepseek/deepseek-flash" });
  assert.throws(
    () => parseConfig({ ...base, ...modelsConfig({ roles: { judge: "deepseek/x" } }) }),
    /extensions\.opencode\.models\.roles\.judge/,
  );
  assert.throws(
    () => parseConfig({ ...base, ...modelsConfig({ roles: { builder: "no-provider" } }) }),
    /extensions\.opencode\.models\.roles\.builder.*provider\/model/,
  );
  assert.throws(() => parseConfig({ ...base, ...modelsConfig({ roles: "x" }) }), /extensions\.opencode\.models\.roles must be an object/);
});

test("provider env names are collected for credential scrubbing", () => {
  const config = parseConfig({
    ...base,
    ...modelsConfig({
      providers: {
        deepseek: { env: ["DEEPSEEK_API_KEY"] },
        other: { env: ["OTHER_KEY", "DEEPSEEK_API_KEY"] },
        plain: {},
      },
    }),
  });
  assert.deepEqual(config.providerEnv, ["DEEPSEEK_API_KEY", "OTHER_KEY"]);
  assert.throws(
    () => parseConfig({ ...base, ...modelsConfig({ providers: { p: { env: ["bad name"] } } }) }),
    /providers\.p\.env/,
  );
  assert.throws(
    () => parseConfig({ ...base, ...modelsConfig({ providers: { p: { env: "KEY" } } }) }),
    /providers\.p\.env/,
  );
});

test("a role runs on its own model, else on the default model", () => {
  const config = parseConfig({
    ...base,
    ...modelsConfig({ model: "deepseek/deepseek-flash", roles: { triage: "deepseek/deepseek-pro" } }),
  });
  assert.equal(roleModel(config, "triage"), "deepseek/deepseek-pro");
  for (const role of ["lead", "builder", "reviewer"] as const) {
    assert.equal(roleModel(config, role), "deepseek/deepseek-flash", role);
  }
});

test("resolveRoleModels parses every role and falls back to the default", () => {
  const none = resolveRoleModels(parseConfig({ ...base, ...modelsConfig({ model: "deepseek/deepseek-flash" }) }));
  const flash = { providerID: "deepseek", id: "deepseek-flash" };
  assert.deepEqual(none, { triage: flash, lead: flash, builder: flash, reviewer: flash, explorer: flash });

  const split = resolveRoleModels(
    parseConfig({
      ...base,
      ...modelsConfig({ model: "deepseek/deepseek-flash", roles: { builder: "other/some-model" } }),
    }),
  );
  assert.deepEqual(split.builder, { providerID: "other", id: "some-model" });
  assert.deepEqual(split.lead, flash);
});

test("resolveRoleModels needs a default model, and names the role that fails", () => {
  assert.throws(() => resolveRoleModels(parseConfig(base)), /extensions\.opencode\.models\.default/);
  assert.throws(
    () => resolveRoleModels(parseConfig({ ...base, ...modelsConfig({ roles: { triage: "deepseek/deepseek-pro" } }) })),
    /extensions\.opencode\.models\.default/,
  );
});

test("one shared model reads as `Model`, differing roles as a per-role `Models` list", () => {
  const uniform = resolveRoleModels(parseConfig({ ...base, ...modelsConfig({ model: "deepseek/deepseek-flash" }) }));
  assert.deepEqual(describeModels(uniform), { label: "Model", value: "deepseek/deepseek-flash" });
  assert.deepEqual(describeModels(uniform, (ref) => `\`${ref}\``), { label: "Model", value: "`deepseek/deepseek-flash`" });

  const split = resolveRoleModels(
    parseConfig({
      ...base,
      ...modelsConfig({ model: "deepseek/deepseek-flash", roles: { triage: "deepseek/deepseek-pro" } }),
    }),
  );
  assert.deepEqual(describeModels(split), {
    label: "Models",
    value:
      "triage deepseek/deepseek-pro, lead deepseek/deepseek-flash, builder deepseek/deepseek-flash, reviewer deepseek/deepseek-flash",
  });
  const pinned = resolveRoleModels(
    parseConfig({
      ...base,
      ...modelsConfig({ model: "deepseek/deepseek-flash", roles: { lead: "deepseek/deepseek-flash" } }),
    }),
  );
  assert.equal(describeModels(pinned).label, "Model");
});

test("modelStrings gives every role as provider/model for status.json", () => {
  const split = resolveRoleModels(
    parseConfig({ ...base, ...modelsConfig({ model: "a/one", roles: { reviewer: "a/two" } }) }),
  );
  assert.deepEqual(modelStrings(split), { triage: "a/one", lead: "a/one", builder: "a/one", reviewer: "a/two", explorer: "a/one" });
});

test("status.json shows each role's variant; the ledger's events keep the model alone", () => {
  const models = resolveRoleModels(
    parseConfig({ ...base, ...modelsConfig({ model: "a/one#max", roles: { reviewer: "a/two#high", lead: "a/one" } }) }),
  );
  assert.deepEqual(modelStrings(models), { triage: "a/one#max", lead: "a/one", builder: "a/one#max", reviewer: "a/two#high", explorer: "a/one#max" });
  assert.deepEqual(baseModelStrings(models), { triage: "a/one", lead: "a/one", builder: "a/one", reviewer: "a/two", explorer: "a/one" });
  assert.equal(modelString(models.triage), "a/one#max");
  assert.equal(describeModels(models).label, "Models");
});

test("a provider may not claim a reserved variable as its credential name", () => {
  for (const name of ["PATH", "HOME", "LD_PRELOAD", "OPENCODE_SERVER_PASSWORD", "OPENCODE_CONFIG_DIR", "ABOX_TREE", "CREDENTIALS_DIRECTORY", "NODE_OPTIONS", "GH_TOKEN"]) {
    assert.throws(
      () => parseConfig({ ...base, ...modelsConfig({ providers: { p: { env: [name] } } }) }),
      /providers\.p\.env.*reserved/,
      name,
    );
  }
  assert.deepEqual(parseConfig({ ...base, ...modelsConfig({ providers: { p: { env: ["MY_PROVIDER_KEY"] } } }) }).providerEnv, [
    "MY_PROVIDER_KEY",
  ]);
  // The opencode provider's own key variable is the one OPENCODE_ name it may claim; another provider may not.
  assert.deepEqual(parseConfig({ ...base, ...modelsConfig({ providers: { opencode: { env: ["OPENCODE_API_KEY"] } } }) }).providerEnv, [
    "OPENCODE_API_KEY",
  ]);
  assert.throws(() => parseConfig({ ...base, ...modelsConfig({ providers: { p: { env: ["OPENCODE_API_KEY"] } } }) }), /providers\.p\.env.*reserved/);
});

test("a model id may contain slashes: the provider is what precedes the first one", () => {
  assert.deepEqual(parseModelRef("groq/openai/gpt-oss-120b"), { providerID: "groq", id: "openai/gpt-oss-120b" });
  assert.deepEqual(parseModelRef("openrouter/anthropic/claude-x"), { providerID: "openrouter", id: "anthropic/claude-x" });
  assert.deepEqual(parseModelRef(" deepseek/deepseek-flash "), { providerID: "deepseek", id: "deepseek-flash" });
  for (const bad of ["", "deepseek", "/model", "provider/", "a b/c", "a/b c", "a//b"]) {
    assert.throws(() => parseModelRef(bad), /provider\/model/, JSON.stringify(bad));
  }
  assert.deepEqual(parseModelRef("deepseek/deepseek-flash#max"), { providerID: "deepseek", id: "deepseek-flash", variant: "max" });
  assert.deepEqual(parseModelRef("groq/openai/gpt-oss-120b#high"), { providerID: "groq", id: "openai/gpt-oss-120b", variant: "high" });
  assert.equal("variant" in parseModelRef("deepseek/deepseek-flash"), false);
  for (const bad of ["a/b#", "a/b#x#y", "#x/b", "a#x/b", "a/#x", "a/b##x", "a/b#max x"]) {
    assert.throws(() => parseModelRef(bad), /must be provider\/model or provider\/model#variant/, JSON.stringify(bad));
  }
  const config = parseConfig({
    ...base,
    ...modelsConfig({ model: "groq/openai/gpt-oss-120b", roles: { builder: "openrouter/anthropic/claude-x" } }),
  });
  const models = resolveRoleModels(config);
  assert.deepEqual(models.builder, { providerID: "openrouter", id: "anthropic/claude-x" });
  assert.deepEqual(models.lead, { providerID: "groq", id: "openai/gpt-oss-120b" });
  assert.deepEqual(modelStrings(models).builder, "openrouter/anthropic/claude-x");
});

test("a box with no default model is a valid config: configuredModel says so, and roles alone do not make one", () => {
  assert.equal(configuredModel(parseConfig(base)), null);
  assert.equal(configuredModel(parseConfig({ ...base, ...modelsConfig({ small_model: "a/b" }) })), null);
  assert.equal(configuredModel(parseConfig({ ...base, ...modelsConfig({ roles: { lead: "a/b" } }) })), null);
  assert.deepEqual(configuredModel(parseConfig({ ...base, ...modelsConfig({ model: "a/b/c" }) })), { providerID: "a", id: "b/c" });
  assert.equal(parseConfig({ ...base, ...modelsConfig({ model: "a/b" }) }).small_model, "", "the small model is optional");
});

test("a malformed default or small model is rejected, not treated as unset", () => {
  assert.throws(() => parseConfig({ ...base, ...modelsConfig({ model: "no-provider" }) }), /extensions\.opencode\.models\.default must be provider\/model/);
  assert.throws(() => parseConfig({ ...base, ...modelsConfig({ model: 5 }) }), /extensions\.opencode\.models\.default must be provider\/model/);
  assert.throws(() => parseConfig({ ...base, ...modelsConfig({ small_model: "x" }) }), /extensions\.opencode\.models\.small must be provider\/model/);
  assert.equal(configuredModel(parseConfig({ ...base, ...modelsConfig({ model: "" }) })), null);
});

test("the abox agent's model (models.abox) is optional and checked like the small one", () => {
  const aboxed = (abox: unknown) => ({ ...base, extensions: { opencode: { models: { default: "a/b", abox } } } });
  assert.equal(parseConfig(aboxed("c/d#high")).abox_model, "c/d#high");
  assert.equal(parseConfig({ ...base, ...modelsConfig({ model: "a/b" }) }).abox_model, undefined, "unset: the default model answers");
  assert.equal(parseConfig(aboxed("")).abox_model, undefined);
  assert.throws(() => parseConfig(aboxed("x")), /extensions\.opencode\.models\.abox must be provider\/model/);
});

test("repos[].base is a git branch name: no option, range, revision or control words", () => {
  for (const good of ["main", "release/0.13", "feat-x_1.2"]) {
    assert.equal(parseConfig({ ...base, repos: [{ slug: "o/r", base: good }] }).repos[0]?.base, good);
  }
  for (const bad of ["", "-c", "a..b", "a:b", "a b", "a\x01", "x@{1}", "a.lock", "a/", "/a", "a~1", "a^", "a\\b", "a*", ".a", 3]) {
    assert.throws(() => parseConfig({ ...base, repos: [{ slug: "o/r", base: bad }] }), /repos\[0\]\.base must be a branch name/, String(bad));
  }
});

test("another extension's models are its own", () => {
  assert.equal(parseConfig({ ...base, extensions: { other: { models: { default: "a/b" } } } }).model, "", "another extension's models are its own");
});
