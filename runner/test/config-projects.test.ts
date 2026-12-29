/** `projects[]` as agentd reads it: box.Validate's rules, the members as `repos[]` writes them. */
import { test } from "node:test";
import assert from "node:assert/strict";

import { parseConfig } from "../src/config.js";
import { isProjectName } from "../src/workspace-proto.js";

const repos = [
  { slug: "o/r", base: "main" },
  { slug: "o/Site", base: "main", timeout_min: 90 },
  { slug: "a/b", base: "main", timeout_min: 30 },
];
const doc = (projects: unknown): Record<string, unknown> => ({ schema_version: 4, repos, projects });

test("no projects: an empty list", () => {
  assert.deepEqual(parseConfig({ schema_version: 4, repos }).projects, []);
  assert.deepEqual(parseConfig(doc([])).projects, []);
});

test("a project: its members as repos[] writes them, a cap of 1, and the largest of its members' time limits", () => {
  const config = parseConfig(doc([{ name: "shop", repos: ["O/R", "o/site"] }, { name: "two", repos: ["a/b"], max_parallel_runs: 3, timeout_min: 15 }]));
  assert.deepEqual(config.projects, [
    { name: "shop", repos: ["o/r", "o/Site"], max_parallel_runs: 1, timeout_min: 90 },
    { name: "two", repos: ["a/b"], max_parallel_runs: 3, timeout_min: 15 },
  ]);
  assert.equal(parseConfig(doc([{ name: "one", repos: ["o/r"] }])).projects[0]?.timeout_min, 60, "a member without a time limit: the default");
});

test("a project may be named like a member's short name", () => {
  assert.deepEqual(parseConfig(doc([{ name: "site", repos: ["o/site"] }])).projects[0]?.name, "site");
});

test("each rule of a project, in parseConfig's voice", () => {
  const refusals: Array<[unknown, RegExp]> = [
    [null, /projects must be an array$/],
    [{ shop: {} }, /projects must be an array$/],
    [["shop"], /projects\[0\] must be an object$/],
    [[{ name: "Shop", repos: ["o/r"] }], /projects\[0\]\.name must be 2 to 32 of a-z, 0-9 and -, starting with a letter$/],
    [[{ name: "s", repos: ["o/r"] }], /projects\[0\]\.name must be 2 to 32/],
    [[{ repos: ["o/r"] }], /projects\[0\]\.name must be 2 to 32/],
    [[{ name: "shop", repos: ["o/r"] }, { name: "shop", repos: ["a/b"] }], /projects\[1\]\.name repeats projects\[0\]$/],
    [[{ name: "shop", repos: [] }], /projects\[0\]\.repos must be a list of one or more repositories$/],
    [[{ name: "shop" }], /projects\[0\]\.repos must be a list of one or more repositories$/],
    [[{ name: "shop", repos: ["o/missing"] }], /projects\[0\]\.repos\[0\] is not in repos$/],
    [[{ name: "shop", repos: [1] }], /projects\[0\]\.repos\[0\] must be a repository \(owner\/repo\)$/],
    [[{ name: "shop", repos: ["o/r", "O/R"] }], /projects\[0\]\.repos\[1\] repeats projects\[0\]\.repos\[0\]$/],
    [[{ name: "shop", repos: ["o/r"] }, { name: "web", repos: ["O/r"] }], /projects\[1\]\.repos\[0\] is already in projects\[0\] \(shop\)$/],
    [[{ name: "shop", repos: ["o/r"], max_parallel_runs: 0 }], /projects\[0\]\.max_parallel_runs must be a whole number from 1 to 4$/],
    [[{ name: "shop", repos: ["o/r"], max_parallel_runs: 5 }], /projects\[0\]\.max_parallel_runs must be a whole number from 1 to 4$/],
    [[{ name: "shop", repos: ["o/r"], max_parallel_runs: 1.5 }], /projects\[0\]\.max_parallel_runs must be a whole number/],
    [[{ name: "shop", repos: ["o/r"], timeout_min: 0 }], /projects\[0\]\.timeout_min must be a positive number$/],
  ];
  for (const [projects, refusal] of refusals) assert.throws(() => parseConfig(doc(projects)), refusal, JSON.stringify(projects));
});

test("the CLI's own rules: a command word and another key are the CLI's to refuse", () => {
  assert.equal(parseConfig(doc([{ name: "status", repos: ["o/r"] }])).projects[0]?.name, "status");
  assert.deepEqual(parseConfig(doc([{ name: "shop", repos: ["o/r"], slots: 2 }])).projects[0], { name: "shop", repos: ["o/r"], max_parallel_runs: 1, timeout_min: 60 });
});

test("a project's name: the pattern the helper checks too", () => {
  for (const name of ["ab", "shop", "web-2", "a".repeat(32)]) assert.equal(isProjectName(name), true, name);
  for (const name of ["a", "Shop", "2web", "-web", "a".repeat(33), "we_b", "", 3, null]) assert.equal(isProjectName(name), false, String(name));
});
