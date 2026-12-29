import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, renameSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { commandEnvRefused, parseEnvFile, repoCommandEnv, repoEnvFile, RepoValues } from "../src/repoenv.js";

// A placeholder as `abox secret set` makes one (a catalog prefix, ABOXPH, 32 base62 characters): not secret.
const PLACEHOLDER = `sk_test_ABOXPH${"a1B2".repeat(8)}`;

function scratch(): string {
  return mkdtempSync(join(tmpdir(), "abox-repoenv-"));
}

function writeEnv(dir: string, slug: string, text: string): void {
  const file = repoEnvFile(dir, slug);
  writeFileSync(`${file}.tmp`, text);
  renameSync(`${file}.tmp`, file);
}

test("an env file's NAME=value lines, without quotes; comments, blanks and broken lines skipped", () => {
  assert.deepEqual(parseEnvFile("# abox\nA=1\n\nB=x=y\n=nope\nbad name=1\nC=\nD=two words\n"), {
    A: "1",
    B: "x=y",
    C: "",
    D: "two words",
  });
});

test("a repository's file is <owner>__<repo>.env", () => {
  assert.equal(repoEnvFile("/etc/abox/repo-env", "acme/web"), "/etc/abox/repo-env/acme__web.env");
});

test("a command's environment: the repository's values and the proxy's, never a refused name", () => {
  const dir = scratch();
  try {
    const envDir = join(dir, "repo-env");
    mkdirSync(envDir);
    writeEnv(envDir, "o/r", `STRIPE_SECRET_KEY=${PLACEHOLDER}\nAPP_MODE=staging\nPATH=/evil\nGH_TOKEN=x\nhttps_proxy=http://evil\n`);
    writeEnv(envDir, "o/other", "OTHER=1\n");
    const proxy = join(dir, "proxy-env");
    writeFileSync(proxy, "HTTPS_PROXY=http://127.0.0.1:49382\nNODE_USE_ENV_PROXY=1\n");
    assert.deepEqual(repoCommandEnv(envDir, proxy, "o/r"), {
      STRIPE_SECRET_KEY: PLACEHOLDER,
      APP_MODE: "staging",
      HTTPS_PROXY: "http://127.0.0.1:49382",
      NODE_USE_ENV_PROXY: "1",
    });
    assert.deepEqual(repoCommandEnv(envDir, join(dir, "none"), "o/none"), {});
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the helper takes a repository value or a proxy variable, never a reserved name or a broken value", () => {
  assert.equal(commandEnvRefused("APP_MODE", "staging"), false);
  assert.equal(commandEnvRefused("HTTPS_PROXY", "http://127.0.0.1:49382"), false);
  assert.equal(commandEnvRefused("NODE_EXTRA_CA_CERTS", "/etc/abox/proxy/ca.crt"), false);
  assert.equal(commandEnvRefused("NODE_AUTH_TOKEN", PLACEHOLDER), false);
  assert.equal(commandEnvRefused("OPENCODE_API_KEY", PLACEHOLDER), false, "a harness prefix's own API key is a repository value");
  for (const name of ["PATH", "HOME", "GH_TOKEN", "GIT_DIR", "BASH_ENV", "LD_PRELOAD", "ABOX_X", "OPENCODE_SERVER_PASSWORD", "1BAD"]) {
    assert.equal(commandEnvRefused(name, "x"), true, name);
  }
  assert.equal(commandEnvRefused("A", "two\nlines"), true);
  assert.equal(commandEnvRefused("A", "cr\r"), true);
  assert.equal(commandEnvRefused("A", "nul\u0000"), true);
  assert.equal(commandEnvRefused("A", "x".repeat(8193)), true);
});

test("plain values to mask: 8 characters or more, never a placeholder, read again when a file is replaced", () => {
  const dir = scratch();
  try {
    let clock = Date.now();
    const values = new RepoValues(join(dir, "repo-env"), () => clock);
    assert.deepEqual(values.plain(), [], "no directory yet");
    mkdirSync(join(dir, "repo-env"));
    writeEnv(join(dir, "repo-env"), "o/r", `KEY=${PLACEHOLDER}\nSHORT=dev\nAPP_MODE=staging-sandbox\n`);
    writeEnv(join(dir, "repo-env"), "o/s", "REGION=eu-west-17\nAPP_MODE=staging-sandbox\n");
    writeFileSync(join(dir, "repo-env", "notes.txt"), "IGNORED=not-an-env-file\n");
    assert.deepEqual(values.plain().sort(), ["eu-west-17", "staging-sandbox"]);

    writeEnv(join(dir, "repo-env"), "o/r", "APP_MODE=production-blue\n");
    assert.deepEqual(values.plain().sort(), ["eu-west-17", "production-blue", "staging-sandbox"]);

    const past = new Date(clock - 60_000);
    utimesSync(join(dir, "repo-env"), past, past);
    values.plain();
    writeFileSync(repoEnvFile(join(dir, "repo-env"), "o/s"), "REGION=changed-in-place\n");
    utimesSync(join(dir, "repo-env"), past, past);
    assert.deepEqual(values.plain().sort(), ["eu-west-17", "production-blue", "staging-sandbox"], "cached");
    clock += 1;
    const later = new Date(clock - 30_000);
    utimesSync(join(dir, "repo-env"), later, later);
    assert.deepEqual(values.plain().sort(), ["changed-in-place", "production-blue"]);

    rmSync(join(dir, "repo-env"), { recursive: true });
    assert.deepEqual(values.plain(), [], "the directory went away");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
