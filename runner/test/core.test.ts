import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git, networkArgs } from "../src/git.js";
import { StateStore } from "../src/state.js";
import { TEST_AUTHOR } from "./fake-ports.js";

function git(args: string[], cwd: string): string {
  return execFileSync("git", args, {
    cwd,
    encoding: "utf8",
    env: { ...process.env, GIT_TERMINAL_PROMPT: "0" },
  });
}

// The transient helper answers a `get` only, for the repository's own URL: a rewritten URL, another repository or
// another host get nothing.
test("the transient git helper hands the credential in its environment to the repository's own URL only", () => {
  const token = "test-gh-token-not-a-real-secret";
  const credential = { ABOX_GIT_USERNAME: "x-access-token", ABOX_GIT_PASSWORD: token };
  const args = networkArgs("https://github.com/alice/site.git", ["https"]);
  const fill = (input: string): { code: number; out: string } => {
    try {
      const out = execFileSync("git", [...args, "credential", "fill"], {
        input,
        encoding: "utf8",
        stdio: ["pipe", "pipe", "pipe"],
        env: { ...process.env, ...credential, GIT_TERMINAL_PROMPT: "0", GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_NOSYSTEM: "1", GIT_ASKPASS: "", SSH_ASKPASS: "" },
      });
      return { code: 0, out };
    } catch (error) {
      return { code: 1, out: String((error as { stdout?: string }).stdout ?? "") };
    }
  };
  const own = fill("protocol=https\nhost=github.com\npath=alice/site.git\n\n");
  assert.equal(own.code, 0);
  assert.match(own.out, /username=x-access-token/);
  assert.match(own.out, new RegExp(`password=${token}`));
  for (const other of [
    "protocol=https\nhost=evil.example\npath=alice/site.git\n\n",
    "protocol=https\nhost=github.com\npath=alice/other.git\n\n",
    "protocol=https\nhost=github.com\n\n",
    "protocol=http\nhost=github.com\npath=alice/site.git\n\n",
  ]) {
    assert.ok(!fill(other).out.includes(token), `the token was offered to ${JSON.stringify(other)}`);
  }
  const helper = args.find((arg) => arg.includes(".helper=!"))?.split(".helper=!")[1] ?? "";
  for (const action of ["store", "erase"]) {
    const out = execFileSync("sh", ["-c", `${helper} ${action}`], { input: "", encoding: "utf8", env: { ...process.env, ...credential } });
    assert.equal(out, "", action);
  }
  assert.equal(execFileSync("sh", ["-c", `${helper} get`], { input: "", encoding: "utf8", env: { ...process.env, ...credential } }), `username=x-access-token\npassword=${token}\n`);
  assert.ok(!args.join(" ").includes(token), "the credential is in git's arguments");
});

test("cloning does not write a credential helper into the clone", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-git-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const origin = join(dir, "origin.git");
  git(["init", "--bare", "-b", "main", origin], dir);
  const seed = join(dir, "seed");
  git(["clone", origin, seed], dir);
  writeFileSync(join(seed, "README.md"), "initial\n");
  git(["add", "-A"], seed);
  git(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "initial"], seed);
  git(["push", "origin", "main"], seed);

  const clone = join(dir, "clone");
  mkdirSync(clone);
  const gitClient = new Git({
    host: fakeRepoHost(),
    author: TEST_AUTHOR,
    testRemote: { url: () => origin, protocols: ["file"] },
  });
  await gitClient.clone("o/r", clone);
  const config = execFileSync("git", ["config", "--local", "--list"], { cwd: clone, encoding: "utf8" });
  assert.doesNotMatch(config, /credential|protocol\.|hookspath|fsmonitor/i, "a command-line setting was written into the clone");
  let helpers = "";
  try {
    helpers = execFileSync("git", ["config", "--local", "--get-all", "credential.helper"], {
      cwd: clone,
      encoding: "utf8",
      env: { ...process.env, GIT_TERMINAL_PROMPT: "0" },
    });
  } catch {
    helpers = "";
  }
  assert.equal(helpers.trim(), "");
});

test("state.json round-trips atomically and corrupt state is rejected", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-state-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "state.json");
  const store = new StateStore(file);
  const initial = store.load();
  assert.equal(initial.schema_version, 1);
  assert.deepEqual(initial.runs, []);
  assert.deepEqual(initial.threads, {});
  assert.deepEqual(initial.server_instances, {});

  const state = store.load();
  state.last_repo = "o/r";
  state.server_instances = { opencode: "42" };
  state.runs = [{
    run_id: "run-1",
    source: "github",
    thread: "o/r#1",
    repo: "o/r",
    number: 1,
    title: "x",
    phase: "triaging",
    session_id: "ses_1",
    branch: "agent/issue-1-x",
    base: "main",
    change: null,
    started_at: new Date().toISOString(),
    timeout_at: new Date(Date.now() + 1000).toISOString(),
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
  }];
  store.save(state);
  const loaded = store.load();
  assert.equal(loaded.last_repo, "o/r");
  assert.deepEqual(loaded.server_instances, { opencode: "42" });
  assert.equal(loaded.runs[0]?.session_id, "ses_1");
  assert.equal(existsSync(`${file}.${process.pid}.tmp`), false);

  writeFileSync(file, "{not json\n");
  assert.throws(() => store.load(), /state\.json is corrupt/);
  writeFileSync(file, JSON.stringify({ schema_version: 99 }));
  assert.throws(() => store.load(), /unsupported state schema_version/);
});

