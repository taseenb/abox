import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import {
  harnessEnvKeysOf, harnessEnvPrefixesOf, harnessEnvReserved, isReservedEnv, parseConfig, repoHostEnvPrefixesOf,
} from "../src/config.js";
import { repoValueNameRefused } from "../src/repoenv.js";
import { sanitizeProcessEnv, verifyEnv } from "../src/util.js";

// The vectors the Go rules answer too (TestEnvNameVectors): a provider's variable and a repository value's name.
interface Vector {
  name: string;
  provider_env: boolean;
  repo_value: boolean;
}

const file = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "cli", "testdata", "env-name-vectors.json");
const { vectors } = JSON.parse(readFileSync(file, "utf8")) as { vectors: Vector[] };

test("the variable-name rules answer every shared vector as the Go rules do", () => {
  assert.ok(vectors.length >= 30);
  for (const v of vectors) {
    assert.equal(/^[A-Z_][A-Z0-9_]*$/.test(v.name) && !isReservedEnv(v.name), v.provider_env, `${v.name} as a provider's variable`);
    assert.equal(!repoValueNameRefused(v.name, harness.prefixes, harness.keys), v.repo_value, `${v.name} as a repository value`);
  }
});

// The harnesses' env_prefixes (ABOX_HARNESS_ENV_PREFIXES, the apply's) reserve a
// provider's variable (but its own key variable) and a repository value's name (but a key variable), as box.HarnessEnvReserved does.
interface HarnessVector {
  name: string;
  provider: string;
  provider_env: boolean;
  repo_value: boolean;
}

const { harness } = JSON.parse(readFileSync(file, "utf8")) as { harness: { prefixes: string[]; keys: string[]; vectors: HarnessVector[] } };

test("the harnesses' env prefixes answer every shared vector as the Go rule does", () => {
  assert.ok(harness.vectors.length >= 8);
  for (const v of harness.vectors) {
    assert.equal(!harnessEnvReserved(v.name, v.provider, harness.prefixes, harness.keys), v.provider_env, `${v.name} as provider ${v.provider}'s variable`);
    assert.equal(!harnessEnvReserved(v.name, "", harness.prefixes, harness.keys) && !repoValueNameRefused(v.name, [], []), v.repo_value, `${v.name} as a repository value`);
    assert.equal(!repoValueNameRefused(v.name, harness.prefixes, harness.keys), v.repo_value, `${v.name} as a repository value (the prefixes given)`);
  }
});

test("the prefixes come from the unit, checked; a provider's variable under one is refused", () => {
  assert.deepEqual(harnessEnvPrefixesOf({ ABOX_HARNESS_ENV_PREFIXES: "ANTHROPIC_,CLAUDE_,bad,X" }), ["ANTHROPIC_", "CLAUDE_"]);
  assert.deepEqual(harnessEnvPrefixesOf({}), []);
  assert.deepEqual(harnessEnvKeysOf({ ABOX_HARNESS_ENV_KEYS: "ANTHROPIC_API_KEY,bad-name," }), ["ANTHROPIC_API_KEY"]);
  assert.deepEqual(harnessEnvKeysOf({}), []);
  const doc = (id: string, name: string) => ({ schema_version: 4, admin_user: "a", repos: [], providers: { [id]: { env: [name] } } });
  const saved = process.env.ABOX_HARNESS_ENV_PREFIXES;
  process.env.ABOX_HARNESS_ENV_PREFIXES = harness.prefixes.join(",");
  try {
    assert.throws(() => parseConfig(doc("anthropic", "ANTHROPIC_BASE_URL")), /providers\.anthropic\.env: ANTHROPIC_BASE_URL is a reserved variable name/);
    assert.deepEqual(parseConfig(doc("anthropic", "ANTHROPIC_API_KEY")).providerEnv, ["ANTHROPIC_API_KEY"]);
  } finally {
    if (saved === undefined) delete process.env.ABOX_HARNESS_ENV_PREFIXES;
    else process.env.ABOX_HARNESS_ENV_PREFIXES = saved;
  }
});

// A repo host's env_prefixes (ABOX_REPO_HOST_ENV_PREFIXES, the apply's) add to the fixed names, with no key
// exception, as box.RepoHostEnvReserved does: a repository value and a provider's variable under one are refused, and a
// run's environment never carries one.
test("a repo host's env prefixes are refused and scrubbed, with no key exception", () => {
  assert.deepEqual(repoHostEnvPrefixesOf({ ABOX_REPO_HOST_ENV_PREFIXES: "GITLAB_,bad,X" }), ["GITLAB_"]);
  assert.deepEqual(repoHostEnvPrefixesOf({}), []);
  for (const name of ["GITLAB_TOKEN", "GITLAB_API_KEY"]) {
    assert.equal(repoValueNameRefused(name, [], [], ["GITLAB_"]), true, name);
  }
  assert.equal(repoValueNameRefused("GITLABX", [], [], ["GITLAB_"]), false);
  assert.equal(repoValueNameRefused("GITLAB_TOKEN", [], [], []), false);
  const env = verifyEnv({ PATH: "/usr/bin", ABOX_REPO_HOST_ENV_PREFIXES: "GITLAB_", GITLAB_TOKEN: "t", KEEP: "yes" });
  assert.equal(env.GITLAB_TOKEN, undefined);
  assert.equal(env.KEEP, "yes");
  const own: NodeJS.ProcessEnv = { ABOX_REPO_HOST_ENV_PREFIXES: "GITLAB_", GITLAB_TOKEN: "t", KEEP: "yes" };
  sanitizeProcessEnv(own);
  assert.equal(own.GITLAB_TOKEN, undefined);
  assert.equal(own.KEEP, "yes");
  const doc = { schema_version: 4, admin_user: "a", repos: [], providers: { gitlab: { env: ["GITLAB_API_KEY"] } } };
  const saved = process.env.ABOX_REPO_HOST_ENV_PREFIXES;
  process.env.ABOX_REPO_HOST_ENV_PREFIXES = "GITLAB_";
  try {
    assert.throws(() => parseConfig(doc), /providers\.gitlab\.env: GITLAB_API_KEY is a reserved variable name/);
  } finally {
    if (saved === undefined) delete process.env.ABOX_REPO_HOST_ENV_PREFIXES;
    else process.env.ABOX_REPO_HOST_ENV_PREFIXES = saved;
  }
});
