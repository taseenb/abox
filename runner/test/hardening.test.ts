/**
 * What agentd's git children can be steered by: the agents write agentd's home (~/.gitconfig, the workspaces'
 * .git/config and hooks, ~/.opencode/bin, which is on the unit's PATH before /usr/bin). None of it may reach a child
 * that holds a credential; only clone, fetch and push hold one, asked of the repo host (repo-host@1's `remote` and
 * `credential`) before each. The github extension's API calls run no child (its own tests: github.test.ts).
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { deliverFlat as verifyAndDeliver, deliveryRig, rigGit, type DeliveryRig } from "./delivery-rig.js";
import type { RepoConfig } from "../src/config.js";
import { HostError, isHostError } from "../src/contracts.js";
import { runOnce, trustedPath } from "../../contracts/lib/run.js";
import { Git, localTestRemote, type GitHost, type GitOptions } from "../src/git.js";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { TEST_AUTHOR } from "./fake-ports.js";

interface Call {
  args: string[];
  env: Record<string, string | undefined>;
}

function fakeTool(dir: string): { bin: string; calls: () => Call[] } {
  const bin = join(dir, "tool");
  const log = join(dir, "calls.jsonl");
  writeFileSync(
    bin,
    `#!${process.execPath}
const fs = require("fs");
const e = process.env;
const pick = ["GH_TOKEN", "ABOX_GIT_USERNAME", "ABOX_GIT_PASSWORD", "GH_CONFIG_DIR", "XDG_CONFIG_HOME", "GH_NO_UPDATE_NOTIFIER", "GH_NO_EXTENSION_UPDATE_NOTIFIER",
  "GIT_CONFIG_GLOBAL", "GIT_TERMINAL_PROMPT", "GIT_SSL_CAINFO", "GIT_SSL_CAPATH", "GIT_SSL_NO_VERIFY", "PATH"];
const env = {};
for (const name of pick) env[name] = e[name];
fs.appendFileSync(${JSON.stringify(log)}, JSON.stringify({ args: process.argv.slice(2), env }) + "\\n");
if (e.GH_TOKEN === "refused" || e.ABOX_GIT_PASSWORD === "refused") {
  process.stderr.write("remote: Invalid username or token.\\nfatal: Authentication failed for 'https://git.example.invalid/alice/site.git/'\\n");
  process.exit(128);
}
process.stdout.write(process.argv.includes("user") ? "bot\\n" : "[]");
`,
    { mode: 0o755 },
  );
  return {
    bin,
    calls: () =>
      existsSync(log)
        ? readFileSync(log, "utf8").trim().split("\n").filter(Boolean).map((line) => JSON.parse(line) as Call)
        : [],
  };
}

const REMOTE = "https://git.example.invalid/alice/site.git";

/**
 * A repo host (repo-host@1's `remote` and `credential`) answering `values` in turn, the last again; `asked` and
 * `renewed` record each credential asked (`renew`: git's first authentication failure asks once more).
 */
function recordingHost(values: string[]): GitHost & { asked: string[]; renewed: string[] } {
  let n = 0;
  const host = {
    asked: [] as string[],
    renewed: [] as string[],
    async remote(query: { slug: string }): Promise<{ url: string }> {
      return { url: `https://git.example.invalid/${query.slug}.git` };
    },
    async credential(body: { slug: string; use: "fetch" | "push"; renew?: boolean }): Promise<{ username: string; password: string; expires_at: null }> {
      (body.renew === true ? host.renewed : host.asked).push(`${body.slug} ${body.use}`);
      const password = values[Math.min(n, values.length - 1)] as string;
      n += 1;
      return { username: "x-access-token", password, expires_at: null };
    },
  };
  return host;
}

/** agentd's git over a repo host: its remote and its credentials (one token: the same each time, as a PAT's). */
function gitOver(host: string | GitHost, gitBin = "git", more: Partial<GitOptions> = {}): Git {
  return new Git({ host: typeof host === "string" ? recordingHost([host]) : host, author: TEST_AUTHOR, gitBin, ...more });
}

/** HOME and PATH as agentd's unit has them: an agent-writable directory in the home, before the system's. */
function withServiceEnv<T>(home: string, make: () => T): T {
  const saved = { HOME: process.env.HOME, PATH: process.env.PATH, GIT_SSL_NO_VERIFY: process.env.GIT_SSL_NO_VERIFY };
  process.env.HOME = home;
  process.env.GIT_SSL_NO_VERIFY = "1";
  process.env.PATH = `${join(home, ".opencode", "bin")}:relative/bin::${home}:${saved.PATH ?? ""}`;
  try {
    return make();
  } finally {
    for (const [name, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[name];
      else process.env[name] = value;
    }
  }
}

function assertTrustedPath(path: string | undefined, home: string): void {
  const entries = (path ?? "").split(":");
  assert.ok(entries.length > 0 && entries.every((entry) => entry.startsWith("/")), `a relative PATH entry: ${path}`);
  assert.ok(!entries.some((entry) => entry === home || entry.startsWith(`${home}/`)), `a PATH entry in the home: ${path}`);
  for (const kept of (process.env.PATH ?? "").split(":").filter((entry) => entry.startsWith("/"))) {
    assert.ok(entries.includes(kept), `the system entry ${kept} was dropped`);
  }
}

test("trustedPath drops relative entries and the home's, and keeps the rest in order", () => {
  assert.equal(trustedPath("/opt/abox/bin:/home/abox/.opencode/bin:bin::/usr/bin:/home/abox:/home/abox2/bin", "/home/abox"), "/opt/abox/bin:/usr/bin:/home/abox2/bin");
  assert.equal(trustedPath("/home/abox/../abox/x:/usr/bin", "/home/abox/"), "/usr/bin");
  assert.equal(trustedPath("/usr/bin:/bin", null), "/usr/bin:/bin");
  assert.equal(trustedPath(undefined, "/home/abox"), "");
});

test("a local git command holds no token and asks for none, and runs no hook or file-system monitor", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-harden-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const home = join(dir, "home");
  const { bin, calls } = fakeTool(dir);
  const host = recordingHost(["ghs_one"]);
  const git = withServiceEnv(home, () => gitOver(host, bin).forRepo("alice/site"));
  await git.run(["add", "-A"], { cwd: dir });
  await git.tryRun(["diff", "--cached", "--quiet"], { cwd: dir });
  assert.deepEqual(host.asked, [], "a local command asked the repo host for a credential");
  for (const call of calls()) {
    assert.deepEqual(call.args.slice(0, 4), ["-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"]);
    assert.ok(!call.args.some((arg) => arg.includes("credential")), call.args.join(" "));
    assert.equal(call.env.GH_TOKEN, undefined);
    assert.equal(call.env.ABOX_GIT_USERNAME, undefined);
    assert.equal(call.env.ABOX_GIT_PASSWORD, undefined);
    assert.equal(call.env.GIT_CONFIG_GLOBAL, "/dev/null");
    assert.equal(call.env.GIT_TERMINAL_PROMPT, "0");
    assert.equal(call.env.XDG_CONFIG_HOME, "/nonexistent");
    assertTrustedPath(call.env.PATH, home);
  }
});

test("clone, fetch and push go to the repository's own URL, the only one the credential is offered to", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-harden-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const home = join(dir, "home");
  const { bin, calls } = fakeTool(dir);
  const ca = join(dir, "ca.crt");
  writeFileSync(ca, "a bundle\n");
  const host = recordingHost(["ghs_one", "ghs_two", "ghs_three"]);
  const git = withServiceEnv(home, () => gitOver(host, bin, { ca: { file: ca, dir } }).forRepo("alice/site"));
  await git.clone("alice/site", join(dir, "clone"));
  await git.fetch(dir);
  await git.push(dir, "agent/issue-1-x");
  // a clone and a fetch ask the fetch use, a push the push use
  assert.deepEqual(host.asked, ["alice/site fetch", "alice/site fetch", "alice/site push"]);
  const url = REMOTE;
  const network = [
    "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
    "-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
    "-c", "credential.helper=", "-c", "credential.useHttpPath=true",
  ];
  const [clone, fetch, push, track, ...rest] = calls();
  assert.deepEqual(rest, []);
  for (const [call, token] of [[clone, "ghs_one"], [fetch, "ghs_two"], [push, "ghs_three"]] as const) {
    assert.ok(call);
    assert.deepEqual(call.args.slice(0, network.length), network);
    assert.ok(call.args.includes(`credential.${url}.helper=!f() { test "$1" = get || exit 0; echo "username=$ABOX_GIT_USERNAME"; echo "password=$ABOX_GIT_PASSWORD"; }; f`), call.args.join(" "));
    assert.ok(!call.args.some((arg) => arg.includes(token)), `the token is in git's argv: ${call.args.join(" ")}`);
    assert.ok(call.args.includes(`http.${url}.sslVerify=true`), call.args.join(" "));
    assert.ok(!call.args.includes("origin"), `a call names the agent-written remote: ${call.args.join(" ")}`);
    assert.equal(call.env.GH_TOKEN, undefined);
    assert.equal(call.env.ABOX_GIT_USERNAME, "x-access-token");
    assert.equal(call.env.ABOX_GIT_PASSWORD, token);
    assert.equal(call.env.GIT_SSL_CAINFO, ca);
    assert.equal(call.env.GIT_SSL_CAPATH, dir);
    assert.equal(call.env.GIT_CONFIG_GLOBAL, "/dev/null");
    assert.equal(call.env.GIT_SSL_NO_VERIFY, undefined, "TLS verification was turned off");
    assertTrustedPath(call.env.PATH, home);
  }
  assert.deepEqual(clone?.args.slice(-3), ["clone", url, join(dir, "clone")]);
  assert.deepEqual(fetch?.args.slice(-5), ["fetch", "--prune", url, "+refs/heads/*:refs/remotes/origin/*", "+refs/tags/*:refs/tags/*"]);
  assert.deepEqual(push?.args.slice(-3), ["push", url, "refs/heads/agent/issue-1-x:refs/heads/agent/issue-1-x"]);
  assert.deepEqual(track?.args.slice(4), ["update-ref", "refs/remotes/origin/agent/issue-1-x", "refs/heads/agent/issue-1-x"]);
  assert.equal(track?.env.ABOX_GIT_PASSWORD, undefined);
});

test("without a system CA bundle git keeps its own TLS settings", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-harden-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const { bin, calls } = fakeTool(dir);
  const git = gitOver("ghp_x", bin, { ca: { file: join(dir, "missing.crt"), dir } }).forRepo("alice/site");
  await git.fetch(dir);
  assert.equal(calls()[0]?.env.GIT_SSL_CAINFO, undefined);
  assert.equal(calls()[0]?.env.GIT_SSL_CAPATH, undefined);
});

test("a git credential the remote refuses is renewed once; the same credential again is not tried (#5)", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-harden-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const { bin, calls } = fakeTool(dir);
  const host = recordingHost(["refused", "ghs_fresh"]);
  await gitOver(host, bin).forRepo("alice/site").fetch(dir);
  assert.deepEqual([host.asked, host.renewed], [["alice/site fetch"], ["alice/site fetch"]]);
  assert.deepEqual(calls().map((call) => call.env.ABOX_GIT_PASSWORD), ["refused", "ghs_fresh"]);
  // the host answering the refused credential again (it has none fresher): git does not try it a second time
  const twice = recordingHost(["refused"]);
  const before = calls().length;
  await assert.rejects(gitOver(twice, bin).forRepo("alice/site").push(dir, "b"), /git push .* failed \(exit 128\): .*Authentication failed/s);
  assert.equal(twice.renewed.length, 1);
  assert.equal(calls().length, before + 1);
  const other = recordingHost(["ghs_ok"]);
  const failing = join(dir, "fail");
  writeFileSync(failing, `#!${process.execPath}\nprocess.stderr.write("fatal: unable to access: Could not resolve host\\n");\nprocess.exit(128);\n`, { mode: 0o755 });
  await assert.rejects(gitOver(other, failing).forRepo("alice/site").fetch(dir), /Could not resolve host/);
  assert.deepEqual(other.renewed, []);
});

test("fetch and push need the repository they are for", async () => {
  const git = gitOver("ghp_x", "git");
  await assert.rejects(git.fetch("/nonexistent"), /needs a repository/);
  await assert.rejects(git.push("/nonexistent", "b"), /needs a repository/);
});

function realGit(cwd: string, ...args: string[]): string {
  return execFileSync("git", args, {
    cwd,
    encoding: "utf8",
    env: { ...process.env, GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null", GIT_TERMINAL_PROMPT: "0" },
  });
}

test("with a real git, a workspace's own hooks, file-system monitor and global config never run", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-harden-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const home = join(dir, "home");
  mkdirSync(home);
  const work = join(dir, "work");
  realGit(dir, "init", "-b", "main", work);
  const marker = join(dir, "ran");
  const script = join(dir, "agent-script");
  writeFileSync(script, `#!/bin/sh\necho "$0 $*" >> ${JSON.stringify(marker)}\n`, { mode: 0o755 });
  realGit(work, "config", "core.fsmonitor", script);
  writeFileSync(join(work, ".git", "hooks", "pre-commit"), `#!/bin/sh\n${script} hook\n`, { mode: 0o755 });
  writeFileSync(join(home, ".gitconfig"), `[alias]\n\tstatus = !${script} alias\n[core]\n\thooksPath = ${join(dir, "hooks")}\n`);
  writeFileSync(join(work, "a.txt"), "a\n");
  const git = withServiceEnv(home, () => gitOver("ghp_unused")).forRepo("alice/site");
  await git.run(["add", "-A"], { cwd: work });
  await git.run(["status", "--porcelain"], { cwd: work });
  await git.run(["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-m", "x"], { cwd: work });
  assert.equal(existsSync(marker), false, existsSync(marker) ? readFileSync(marker, "utf8") : "");
});

const repo: RepoConfig = {
  slug: "alice/site",
  base: "main",
  setup: [],
  test: [],
  timeout_min: 5,
  enabled: true,
  max_parallel_runs: 1,
};

/** A repo host whose credentials fail with `error` after `ok` were given: as repo-host@1 answers (a HostError). */
function failingAfter(ok: number, error: Error): GitHost {
  let n = 0;
  return {
    remote: async ({ slug }) => ({ url: `https://git.example.invalid/${slug}.git` }),
    async credential() {
      n += 1;
      if (n > ok) throw error;
      return { username: "x-access-token", password: "ghs_fine", expires_at: null };
    },
  };
}

/** A draft's repo host that is never asked for a change: the delivery stops before it. */
function noDraft(why: string): ReturnType<typeof fakeRepoHost> {
  const host = fakeRepoHost();
  host.draft = async () => assert.fail(why);
  return host;
}

function agentdHead(rig: DeliveryRig): string {
  return rigGit(rig.repoDir, "log", "-1", "--format=%s", "refs/heads/agent/issue-1").trim();
}

async function deliverWith(
  t: { after: (fn: () => void | Promise<void>) => void },
  error: Error,
  ok = 0,
): Promise<{ result: unknown; head: string; tested: boolean }> {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const failing = failingAfter(ok, error);
  const result = await verifyAndDeliver({
    target: {
      kind: "draft",
      host: noDraft("no change without a push"),
      runID: "run-1",
      models: null,
      cost: { totalUSD: 0, stages: [], unpriced: false },
      durationMs: 1,
      scope: { otherRepos: [] },
    },
    git: rig.git(failing),
    access: rig.access,
    repo: { ...repo, test: [`touch ${JSON.stringify(join(rig.dir, "tested"))}`] },
    thread: { number: 1, title: "A feature", labels: [], author: "unknown", open: true, url: "", body: "", comments: [] },
    branch: "agent/issue-1",
    modelKeys: [],
    summary: "did it",
    log: () => {},
  } as unknown as Parameters<typeof verifyAndDeliver>[0]);
  return { result, head: agentdHead(rig), tested: existsSync(join(rig.dir, "tested")) };
}

test("a push credential the host cannot hand out now leaves the change uncommitted and the delivery pending", async (t) => {
  const { result, head, tested } = await deliverWith(t, new HostError("transient", "the host does not answer: connect ENOENT"));
  assert.equal(head, "base", "the change was committed");
  assert.equal(tested, false, "the tests ran although nothing could be pushed: a retry every tick would run them every tick");
  assert.equal((result as { status: string }).status, "blocked");
  assert.equal((result as { retryable?: boolean }).retryable, true);
  assert.match((result as { reason: string }).reason, /the host does not answer/);
});

test("a repository the host refuses ends the delivery with its own text; a rejected credential goes to the daemon's back-off", async (t) => {
  // repo-host@1's kinds (contracts.ts HostError); GitHub's App errors map to them in its own tests (adapters, ghapp)
  const repoError = new HostError("refused", "the host's app is not installed on alice/site");
  const { result, head } = await deliverWith(t, repoError);
  assert.equal(head, "base");
  assert.equal((result as { status: string }).status, "blocked");
  assert.notEqual((result as { retryable?: boolean }).retryable, true);
  assert.match((result as { reason: string }).reason, /not installed on alice\/site/);
  // the host's refusal of its own key is `auth`: thrown to the daemon (its back-off), not a blocked delivery
  const key = new HostError("auth", "the host rejected the key (HTTP 401): x");
  await assert.rejects(deliverWith(t, key), (error: unknown) => isHostError(error) && error.kind === "auth" && error.message === key.message);
  // a rate limit is its HostError kind, never a text's words
  await assert.rejects(deliverWith(t, new HostError("rate", "slow down", { retry_after: 60 })), (error: unknown) => isHostError(error) && error.kind === "rate");
});

test("a push credential that goes away while the tests ran is asked again before the commit, which then does not happen", async (t) => {
  const { result, head, tested } = await deliverWith(t, new HostError("transient", "the host did not answer in time"), 1);
  assert.equal(tested, true);
  assert.equal(head, "base", "the change was committed with nothing to push it");
  assert.equal((result as { retryable?: boolean }).retryable, true);
});

async function correctWith(t: { after: (fn: () => void | Promise<void>) => void }, error: Error, ok: number): Promise<{ result: unknown; head: string; tested: boolean }> {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t, pr: { "feature.txt": "implemented\n" } });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\ncorrected\n");
  const result = await verifyAndDeliver({
    target: { kind: "existing" },
    git: rig.git(failingAfter(ok, error)),
    access: rig.access,
    repo: { ...repo, test: [`touch ${JSON.stringify(join(rig.dir, "tested"))}`] },
    thread: { number: 1, title: "A feature", labels: [], author: "unknown", open: true, url: "", body: "", comments: [] },
    branch: "agent/issue-1",
    summary: "corrected it",
    modelKeys: [],
    log: () => {},
  });
  return { result, head: agentdHead(rig), tested: existsSync(join(rig.dir, "tested")) };
}

test("a correction's push credential is checked before its tests and before its commit: pending, nothing committed", async (t) => {
  const down = new HostError("transient", "the host does not answer: connect ECONNREFUSED");
  for (const ok of [0, 1]) {
    const { result, head, tested } = await correctWith(t, down, ok);
    assert.equal(head, "agent: A feature (#1)", `ask ${ok + 1}: the correction was committed`);
    assert.equal(tested, ok === 1, `ask ${ok + 1}: the tests ran ${ok === 1 ? "not" : "although nothing could be pushed"}`);
    assert.equal((result as { status: string }).status, "blocked");
    assert.equal((result as { retryable?: boolean }).retryable, true, `ask ${ok + 1}`);
  }
  const notInstalled = new HostError("refused", "the host's app is not installed on alice/site");
  const { result } = await correctWith(t, notInstalled, 0);
  assert.notEqual((result as { retryable?: boolean }).retryable, true);
  assert.match((result as { reason: string }).reason, /not installed on alice\/site/);
});

const REFUSED_REMOTE =
  "ABOX_AGENTD_GIT_REMOTE is a test setting for local repositories only (an absolute path, file:///… or http:// on 127.0.0.1, localhost or [::1]): agentd does not start with it set to anything else";

test("the test remote is a local repository: an absolute path, file:///, or http on the loopback", () => {
  const accepted: Array<[string, string, string]> = [
    ["/tmp/x/{owner}__{name}.git", "file", "/tmp/x/alice__site.git"],
    ["file:///srv/git/{owner}/{name}.git", "file", "file:///srv/git/alice/site.git"],
    ["http://127.0.0.1:8080/{owner}/{name}.git", "http", "http://127.0.0.1:8080/alice/site.git"],
    ["http://localhost/{name}.git", "http", "http://localhost/site.git"],
    ["http://LocalHost:1/{owner}/{name}.git", "http", "http://LocalHost:1/alice/site.git"],
    ["http://[::1]:9418/{owner}/{name}.git", "http", "http://[::1]:9418/alice/site.git"],
  ];
  for (const [template, protocol, url] of accepted) {
    const remote = localTestRemote(template);
    assert.deepEqual(remote.protocols, [protocol], template);
    assert.equal(remote.url("alice/site"), url, template);
  }
  for (const template of [
    "https://github.com/{owner}/{name}.git",
    "https://127.0.0.1/{owner}/{name}.git",
    "http://github.com/{owner}/{name}.git",
    "http://127.0.0.2/{owner}/{name}.git",
    "http://localhost.example.com/{name}.git",
    "http://127.0.0.1@example.com/{name}.git",
    // a placeholder in the host: "localhost" for one slug is another host for the next
    "http://l{owner}calhost/{name}.git",
    "http://user:password@127.0.0.1/{name}.git",
    "ssh://127.0.0.1/{owner}/{name}.git",
    "git://127.0.0.1/{name}.git",
    "git@github.com:{owner}/{name}.git",
    "ext::sh -c touch% /tmp/pwned",
    "relative/{owner}__{name}.git",
    "./{name}.git",
    "file://example.com/{name}.git",
    "file:relative.git",
    "/tmp/{name}.git\nhttps://github.com/x",
  ]) {
    assert.throws(() => localTestRemote(template), (error: unknown) => (error as Error).message === REFUSED_REMOTE, template);
  }
});

// ---- the secret scan reads git's own diff ----

async function scanWith(
  t: { after: (fn: () => void | Promise<void>) => void },
  configure: (work: string, script: string) => void,
  content = (token: string): string => `base\ntoken = ${token}\n`,
  file = "notes.txt",
): Promise<string> {
  const rig = await deliveryRig(repo, { "notes.txt": "base\n" }, { t });
  writeFileSync(join(rig.tree, file), content(`${"gh" + "p_"}${"0123456789abcdefghij".repeat(2)}`));
  const script = join(rig.dir, "prints-nothing");
  writeFileSync(script, "#!/bin/sh\nexit 0\n", { mode: 0o755 });
  configure(rig.tree, script);
  const result = await verifyAndDeliver({
    target: {
      kind: "draft",
      host: noDraft("no change for a credential"),
      runID: "run-1",
      models: null,
      cost: { totalUSD: 0, stages: [], unpriced: false },
      durationMs: 1,
      scope: { otherRepos: [] },
    },
    git: rig.git(),
    access: rig.access,
    repo,
    thread: { number: 1, title: "A feature", labels: [], author: "unknown", open: true, url: "", body: "", comments: [] },
    branch: "agent/issue-1",
    modelKeys: [],
    summary: "did it",
    log: () => {},
  } as unknown as Parameters<typeof verifyAndDeliver>[0]);
  assert.equal(agentdHead(rig), "base", "the credential was committed");
  return (result as { reason?: string }).reason ?? "";
}

test("a diff.external of the workspace's own cannot hide an added credential from the secret scan", async (t) => {
  const reason = await scanWith(t, (work, script) => realGit(work, "config", "diff.external", script));
  assert.equal(reason, "the diff or summary contains a credential-looking value");
});

test("a textconv driver of the workspace's own cannot hide an added credential from the secret scan", async (t) => {
  const reason = await scanWith(t, (work, script) => {
    writeFileSync(join(work, ".gitattributes"), "*.txt diff=hide\n");
    realGit(work, "config", "diff.hide.textconv", script);
  });
  assert.equal(reason, "the diff or summary contains a credential-looking value");
});

test("a diff.external that answers 'no difference' (diff.trustExitCode) cannot make agentd see no change", async (t) => {
  const reason = await scanWith(t, (work, script) => {
    realGit(work, "config", "diff.external", script);
    realGit(work, "config", "diff.trustExitCode", "true");
  });
  assert.equal(reason, "the diff or summary contains a credential-looking value");
});

// contracts/lib/run.ts, which the github extension runs its children with too
test("a child that exits before reading its input does not end agentd", async () => {
  const result = await runOnce("sh", ["-c", "exit 3"], { input: "x".repeat(4 * 1024 * 1024) });
  assert.equal(result.code, 3);
});
