import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { readProviderEnvFile } from "../src/config.js";
import { cleanEnv } from "../../contracts/lib/run.js";
import { readProviderKeys, sanitizeProcessEnv, setScrubbedEnv, verifyEnv } from "../src/util.js";

test("cleanEnv strips GitHub tokens and credential paths, and forces third-party telemetry off", () => {
  const env = cleanEnv({
    PATH: "/usr/bin",
    HOME: "/home/abox",
    GH_TOKEN: "fake-gh",
    GITHUB_TOKEN: "fake-github",
    GH_ENTERPRISE_TOKEN: "fake-enterprise",
    CREDENTIALS_DIRECTORY: "/run/credentials/abox-agentd.service",
    SOME_PROVIDER_API_KEY: "fake-model-key",
    DO_NOT_TRACK: "0",
    DISABLE_TELEMETRY: "0",
  });

  assert.equal(env.GH_TOKEN, undefined);
  assert.equal(env.GITHUB_TOKEN, undefined);
  assert.equal(env.GH_ENTERPRISE_TOKEN, undefined);
  assert.equal(env.CREDENTIALS_DIRECTORY, undefined);
  assert.equal(env.SOME_PROVIDER_API_KEY, "fake-model-key");
  assert.equal(env.DO_NOT_TRACK, "1");
  assert.equal(env.DISABLE_TELEMETRY, "1");
  assert.equal(env.DISABLE_ERROR_REPORTING, "1");
  assert.equal(env.OTEL_SDK_DISABLED, "true");
});

test("cleanEnv strips every variable under the harnesses' env_prefixes", () => {
  const env = cleanEnv({ PATH: "/usr/bin", H1_PASSWORD: "x", H1_DIR: "/d", H2_X: "y", OTHER: "kept" }, [], ["H1_", "H2_"]);
  assert.deepEqual(Object.keys(env).filter((k) => !/^(DO_NOT_TRACK|DISABLE_|OTEL_)/.test(k)).sort(), ["OTHER", "PATH"]);
});

test("verifyEnv strips the model key, server password, and OpenCode paths too", (t) => {
  setScrubbedEnv(["SOME_PROVIDER_API_KEY"]);
  t.after(() => setScrubbedEnv([]));
  const env = verifyEnv({
    PATH: "/usr/bin",
    HOME: "/home/abox",
    GH_TOKEN: "fake-gh",
    CREDENTIALS_DIRECTORY: "/run/credentials/abox-agentd.service",
    SOME_PROVIDER_API_KEY: "fake-model-key",
    OPENCODE_SERVER_PASSWORD: "fake-server-password",
    OPENCODE_DB: "/tmp/opencode.db",
    OPENCODE_CONFIG_DIR: "/etc/abox/opencode",
    ABOX_HARNESS_ENV_PREFIXES: "OPENCODE_,CLAUDE_",
  });

  assert.equal(env.GH_TOKEN, undefined);
  assert.equal(env.CREDENTIALS_DIRECTORY, undefined);
  assert.equal(env.SOME_PROVIDER_API_KEY, undefined);
  assert.equal(env.OPENCODE_SERVER_PASSWORD, undefined);
  assert.equal(env.OPENCODE_DB, undefined);
  assert.equal(env.OPENCODE_CONFIG_DIR, undefined);
  assert.equal(env.DO_NOT_TRACK, "1");
});

test("verifyEnv also strips the variables the configured provider declares", (t) => {
  setScrubbedEnv(["OTHER_API_KEY", "OTHER_ALIAS_KEY"]);
  t.after(() => setScrubbedEnv([]));
  const env = verifyEnv({
    PATH: "/usr/bin",
    OTHER_API_KEY: "fake-other-key",
    OTHER_ALIAS_KEY: "fake-other-key",
    UNRELATED: "kept",
  });
  assert.equal(env.OTHER_API_KEY, undefined);
  assert.equal(env.OTHER_ALIAS_KEY, undefined);
  assert.equal(env.UNRELATED, "kept");
  assert.equal(env.PATH, "/usr/bin");
});

test("without declared provider variables only the fixed credentials are scrubbed, and no provider is named", () => {
  setScrubbedEnv([]);
  const env = verifyEnv({
    OTHER_API_KEY: "left-alone",
    DEEPSEEK_API_KEY: "left-alone-too",
    OPENCODE_SERVER_PASSWORD: "fake-password",
    ABOX_HARNESS_ENV_PREFIXES: "OPENCODE_",
  });
  assert.equal(env.OTHER_API_KEY, "left-alone");
  // no provider is special: the config or provider-env declares what is scrubbed, never abox code
  assert.equal(env.DEEPSEEK_API_KEY, "left-alone-too");
  assert.equal(env.OPENCODE_SERVER_PASSWORD, undefined);
});

test("sanitizeProcessEnv removes the fixed credentials, every declared provider variable and the harnesses' (their env_prefixes)", (t) => {
  setScrubbedEnv(["OTHER_API_KEY"]);
  t.after(() => setScrubbedEnv([]));
  const env: NodeJS.ProcessEnv = {
    PATH: "/usr/bin",
    CREDENTIALS_DIRECTORY: "/run/credentials/x",
    GH_TOKEN: "fake-gh",
    GITHUB_TOKEN: "fake-github",
    GH_ENTERPRISE_TOKEN: "fake-enterprise",
    OPENCODE_SERVER_PASSWORD: "fake-password",
    HARNESSX_ANY: "fake-any",
    OTHER_API_KEY: "fake-other",
    ABOX_HARNESS_ENV_PREFIXES: "OPENCODE_,HARNESSX_",
    KEEP: "yes",
  };
  sanitizeProcessEnv(env);
  assert.deepEqual(env, { PATH: "/usr/bin", ABOX_HARNESS_ENV_PREFIXES: "OPENCODE_,HARNESSX_", KEEP: "yes" });
});

test("readProviderKeys reads every provider credential the unit loaded, and nothing else", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-creds-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "gh_token"), "fake-gh\n");
  writeFileSync(join(dir, "opencode_server_password"), "fake-password\n");
  writeFileSync(join(dir, "provider_groq"), "  fake-groq-key \n");
  writeFileSync(join(dir, "provider_moonshotai-cn"), "fake-moonshot-key");
  writeFileSync(join(dir, "provider_empty"), "\n");
  writeFileSync(join(dir, "provider_Upper"), "not-a-provider-credential");
  writeFileSync(join(dir, "provider_dup"), "fake-groq-key");
  assert.deepEqual(readProviderKeys(dir), ["fake-groq-key", "fake-moonshot-key"]);
  assert.deepEqual(readProviderKeys(join(dir, "missing")), []);
  assert.deepEqual(readProviderKeys(undefined), []);
});

test("readProviderEnvFile reads the first token of each line and ignores what is not a variable name", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-penv-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "provider-env");
  writeFileSync(file, [
    "DEEPSEEK_API_KEY",
    "GROQ_API_KEY provider_groq",
    "GROQ_API_KEY provider_groq",
    "PATH provider_x",
    "OPENCODE_SERVER_PASSWORD provider_x",
    "lower provider_x",
    "",
    "OPENCODE_API_KEY provider_opencode",
  ].join("\n"));
  // a name under a harness's env prefix is a provider's own key variable only
  assert.deepEqual(readProviderEnvFile(file, ["OPENCODE_"]), ["DEEPSEEK_API_KEY", "GROQ_API_KEY", "OPENCODE_API_KEY"]);
  assert.deepEqual(readProviderEnvFile(join(dir, "missing")), []);
});
