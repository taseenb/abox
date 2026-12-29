import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { isHostError, type Credential, type CredentialUse } from "../src/contracts.js";
import { Git, type GitHost } from "../src/git.js";
import { TEST_AUTHOR } from "./fake-ports.js";

/** fakeRepoHost's credentials, in the order it gives them: `fake-USE-credential-N`. */
const pushCredential = (n: number): string => `fake-push-credential-${n}`;

function runGitProcess(args: string[], cwd: string, input?: Buffer): Promise<{ code: number; stdout: Buffer; stderr: string }> {
  return new Promise((resolve, reject) => {
    const child = spawn("git", args, { cwd, env: { ...process.env, GIT_TERMINAL_PROMPT: "0" } });
    const out: Buffer[] = [];
    const err: Buffer[] = [];
    child.stdout.on("data", (chunk: Buffer) => out.push(chunk));
    child.stderr.on("data", (chunk: Buffer) => err.push(chunk));
    child.on("error", reject);
    child.on("exit", (code) => {
      resolve({ code: code ?? -1, stdout: Buffer.concat(out), stderr: Buffer.concat(err).toString("utf8") });
    });
    if (input) child.stdin.end(input);
    else child.stdin.end();
  });
}

async function runGit(args: string[], cwd: string): Promise<void> {
  const result = await runGitProcess(args, cwd);
  if (result.code !== 0) throw new Error(`git ${args.join(" ")}: ${result.stderr}`);
}

const basic = (password: string): string => `Basic ${Buffer.from(`x-access-token:${password}`).toString("base64")}`;

/** git's smart HTTP over `git http-backend` behind Basic auth (`accepted`: the passwords it takes); every Authorization header sent is kept. */
async function gitServer(root: string, accepted: string[] = []): Promise<{ base: string; authorizations: string[]; close: () => Promise<void> }> {
  const expected = new Set(accepted.map(basic));
  const authorizations: string[] = [];
  const server = createServer((req, res) => {
    if (req.headers.authorization) authorizations.push(req.headers.authorization);
    if (!expected.has(req.headers.authorization ?? "")) {
      res.writeHead(401, { "www-authenticate": 'Basic realm="git"' });
      res.end("unauthorized");
      return;
    }
    const url = new URL(req.url ?? "/", "http://127.0.0.1");
    const chunks: Buffer[] = [];
    req.on("data", (chunk: Buffer) => chunks.push(chunk));
    req.on("end", () => {
      const body = Buffer.concat(chunks);
      const child = spawn("git", ["http-backend"], {
        env: {
          ...process.env,
          GIT_PROJECT_ROOT: root,
          GIT_HTTP_EXPORT_ALL: "1",
          PATH_INFO: url.pathname,
          QUERY_STRING: url.searchParams.toString(),
          REQUEST_METHOD: req.method ?? "GET",
          CONTENT_TYPE: String(req.headers["content-type"] ?? ""),
          CONTENT_LENGTH: String(body.length),
          REMOTE_USER: "x-access-token",
          REMOTE_ADDR: "127.0.0.1",
          GATEWAY_INTERFACE: "CGI/1.1",
          SERVER_PROTOCOL: "HTTP/1.1",
        },
      });
      const out: Buffer[] = [];
      const err: Buffer[] = [];
      child.stdout.on("data", (chunk: Buffer) => out.push(chunk));
      child.stderr.on("data", (chunk: Buffer) => err.push(chunk));
      // http-backend may exit before it reads the body (a refused push): the EPIPE is not the test's subject
      child.stdin.on("error", () => {});
      child.stdin.end(body);
      child.on("exit", (code) => {
        if (code !== 0) {
          res.writeHead(500);
          res.end(Buffer.concat(err));
          return;
        }
        const raw = Buffer.concat(out);
        const split = raw.indexOf("\r\n\r\n");
        const head = raw.slice(0, split).toString("utf8");
        const payload = raw.slice(split + 4);
        let status = 200;
        const headers: Record<string, string> = {};
        for (const line of head.split("\r\n")) {
          const index = line.indexOf(":");
          if (index < 0) continue;
          const key = line.slice(0, index).trim();
          const value = line.slice(index + 1).trim();
          if (key.toLowerCase() === "status") status = Number(value.split(" ")[0]);
          else if (key.toLowerCase() !== "content-length") headers[key] = value;
        }
        res.writeHead(status, headers);
        res.end(payload);
      });
    });
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  return {
    base: `http://127.0.0.1:${address.port}`,
    authorizations,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}

async function repoToPush(root: string): Promise<{ repo: string; pushDir: string }> {
  const repo = join(root, "repo.git");
  await runGit(["init", "--bare", "-b", "main", repo], root);
  await runGit(["config", "http.receivepack", "true"], repo);
  const seed = join(root, "seed");
  await runGit(["clone", repo, seed], root);
  writeFileSync(join(seed, "README.md"), "initial\n");
  await runGit(["add", "-A"], seed);
  await runGit(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "initial"], seed);
  await runGit(["push", "origin", "main"], seed);
  const pushDir = join(root, "push");
  await runGit(["clone", repo, pushDir], root);
  writeFileSync(join(pushDir, "file.txt"), "pushed\n");
  await runGit(["add", "-A"], pushDir);
  await runGit(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "second"], pushDir);
  return { repo, pushDir };
}

/** A git that logs each command's arguments and the credential variables it was given (JSON lines), then runs git. */
function loggingGit(dir: string): { bin: string; calls: () => Array<{ args: string[]; env: Record<string, string | undefined> }> } {
  const bin = join(dir, "git-logged");
  const log = join(dir, "git-calls.jsonl");
  writeFileSync(
    bin,
    `#!${process.execPath}
const { appendFileSync } = require("node:fs");
const { spawnSync } = require("node:child_process");
const e = process.env;
const env = { GH_TOKEN: e.GH_TOKEN, ABOX_GIT_USERNAME: e.ABOX_GIT_USERNAME, ABOX_GIT_PASSWORD: e.ABOX_GIT_PASSWORD };
appendFileSync(${JSON.stringify(log)}, JSON.stringify({ args: process.argv.slice(2), env }) + "\\n");
process.exit(spawnSync("git", process.argv.slice(2), { stdio: "inherit" }).status ?? 1);
`,
    { mode: 0o755 },
  );
  return {
    bin,
    calls: () => (existsSync(log) ? readFileSync(log, "utf8").trim().split("\n").filter(Boolean).map((line) => JSON.parse(line)) : []),
  };
}

function gitFor(base: string, host: GitHost, gitBin = "git"): Git {
  return new Git({
    host,
    author: TEST_AUTHOR,
    gitBin,
    testRemote: { url: () => `${base}/repo.git`, protocols: ["http"] },
  }).forRepo("o/r");
}

test("the helper gets the credential from the repo host, through git's environment only: a real HTTP push", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  const server = await gitServer(root, [pushCredential(1)]);
  t.after(async () => {
    await server.close();
    rmSync(root, { recursive: true, force: true });
  });
  const { repo, pushDir } = await repoToPush(root);
  const host = fakeRepoHost();
  const logged = loggingGit(root);

  const unauthenticated = await fetch(`${server.base}/repo.git/info/refs?service=git-receive-pack`);
  assert.equal(unauthenticated.status, 401);

  await gitFor(server.base, host, logged.bin).push(pushDir, "main");

  assert.deepEqual(host.credentials, [{ slug: "o/r", use: "push" }], "one push credential, asked of the host");
  assert.ok(server.authorizations.includes(basic(pushCredential(1))));
  const [push, track, ...rest] = logged.calls();
  assert.deepEqual(rest, []);
  assert.deepEqual(push?.env, { ABOX_GIT_USERNAME: "x-access-token", ABOX_GIT_PASSWORD: pushCredential(1) });
  assert.deepEqual(track?.env, {}, "a local command got the credential");
  assert.ok(!JSON.stringify(logged.calls().map((call) => call.args)).includes(pushCredential(1)), "the credential is in git's arguments");
  const refs = await runGitProcess(["show-ref"], repo);
  assert.match(refs.stdout.toString("utf8"), /refs\/heads\/main/);
  const tracking = await runGitProcess(["rev-parse", "refs/remotes/origin/main", "main"], pushDir);
  const [remote, local] = tracking.stdout.toString("utf8").trim().split("\n");
  assert.equal(remote, local);
});

test("a 401 on the first push asks the host once more (renew): the fresh credential pushes; a second 401 fails", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  const server = await gitServer(root, [pushCredential(2)]);
  const refusing = await gitServer(root);
  t.after(async () => {
    await server.close();
    await refusing.close();
    rmSync(root, { recursive: true, force: true });
  });
  const { repo, pushDir } = await repoToPush(root);
  const logged = loggingGit(root);

  const host = fakeRepoHost();
  await gitFor(server.base, host, logged.bin).push(pushDir, "main");
  assert.deepEqual(host.credentials, [{ slug: "o/r", use: "push" }, { slug: "o/r", use: "push", renew: true }]);
  assert.deepEqual(logged.calls().filter((call) => call.args.includes("push")).map((call) => call.env.ABOX_GIT_PASSWORD), [pushCredential(1), pushCredential(2)]);
  assert.match((await runGitProcess(["log", "-1", "--format=%s", "main"], repo)).stdout.toString("utf8"), /second/);

  const refused = fakeRepoHost();
  let message = "";
  await assert.rejects(gitFor(refusing.base, refused, logged.bin).push(pushDir, "main"), (error: unknown) => {
    message = (error as Error).message;
    return /^git push http:\/\/127\.0\.0\.1:\d+\/repo\.git refs\/heads\/main:refs\/heads\/main failed \(exit 128\): .*Authentication failed/s.test(message);
  });
  assert.deepEqual(refused.credentials, [{ slug: "o/r", use: "push" }, { slug: "o/r", use: "push", renew: true }], "renewed once, not twice");
  const everything = JSON.stringify([message, logged.calls().map((call) => call.args)]);
  for (const n of [1, 2, 3]) assert.ok(!everything.includes(pushCredential(n)), `credential ${n} is in an argument or the error`);
});

test("a host with no fresher credential answers the same one: git does not try it again", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  const server = await gitServer(root);
  t.after(async () => {
    await server.close();
    rmSync(root, { recursive: true, force: true });
  });
  const { pushDir } = await repoToPush(root);
  const logged = loggingGit(root);
  const asked: Array<{ slug: string; use: CredentialUse; renew?: boolean }> = [];
  const pat: GitHost = {
    remote: async () => assert.fail("the test remote wins"),
    credential: async (body): Promise<Credential> => {
      asked.push(body);
      return { username: "x-access-token", password: "ghp_the-same-token", expires_at: null };
    },
  };
  await assert.rejects(gitFor(server.base, pat, logged.bin).push(pushDir, "main"), /Authentication failed/);
  assert.deepEqual(asked, [{ slug: "o/r", use: "push" }, { slug: "o/r", use: "push", renew: true }]);
  assert.equal(logged.calls().length, 1, "the same credential was tried again");
});

test("the host's 429 to git is its rate limit; a name with 429 in another failure is not", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  await runGit(["init", "-q", "--bare", root], root);
  const server = createServer((_req, res) => res.writeHead(429).end("slow down"));
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => {
    server.close();
    rmSync(root, { recursive: true, force: true });
  });
  const { port } = server.address() as { port: number };
  await assert.rejects(gitFor(`http://127.0.0.1:${port}`, fakeRepoHost()).fetch(root), (error: unknown) => isHostError(error) && error.kind === "rate");
  // the same address with nothing behind it
  await assert.rejects(gitFor("http://127.0.0.1:1/error-429-too-many-requests", fakeRepoHost()).fetch(root), (error: unknown) => !isHostError(error) && /429/.test(String(error)));
});

test("a credential holding a control character is refused before git runs", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const logged = loggingGit(root);
  for (const [username, password] of [["x-access-token", "a\nprotocol=http"], ["x\rhost=evil", "p"]] as const) {
    const host: GitHost = { remote: async () => ({ url: "https://example.invalid/o/r.git" }), credential: async () => ({ username, password, expires_at: null }) };
    await assert.rejects(gitFor("http://127.0.0.1:1", host, logged.bin).fetch(root), /credential for o\/r is not a username and a password of plain text/);
  }
  assert.deepEqual(logged.calls(), []);
});

test("the host's remote must be an https:// URL with no user or password; the test remote wins over it", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const logged = loggingGit(root);
  for (const url of ["http://example.com/o/r.git", "https://user:pass@example.com/o/r.git", "ftp://example.com/o/r.git", "https://example.com/o r.git", "/srv/o/r.git"]) {
    const host = fakeRepoHost({ remote: () => url });
    const git = new Git({ host, author: TEST_AUTHOR, gitBin: logged.bin }).forRepo("o/r");
    await assert.rejects(git.fetch(root), /the repo host's remote for o\/r is not an https:\/\/ URL without a user or password/, url);
    assert.deepEqual(host.credentials, [], `a credential was asked for ${url}`);
  }
  const host = fakeRepoHost({ remote: () => "https://git.example.invalid/o/r.git" });
  const git = new Git({ host, author: TEST_AUTHOR }).forRepo("o/r");
  assert.equal(await git.remoteOf("o/r"), "https://git.example.invalid/o/r.git");
  assert.equal(await git.forRepo("o/r").remoteOf("o/r"), "https://git.example.invalid/o/r.git");
  assert.equal(host.calls.filter((call) => call.op === "remote").length, 1, "the remote is asked once per repository");
  assert.equal(await gitFor("http://127.0.0.1:9", host).remoteOf("o/r"), "http://127.0.0.1:9/repo.git");
  assert.deepEqual(logged.calls(), []);
});

// the workspace's .git is the agents' to write: their push URL, URL rewrite or hook never gets the credential
test("a push URL, a URL rewrite or a pre-push hook an agent wrote never gets the credential", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "abox-git-http-"));
  const server = await gitServer(root, [pushCredential(1), pushCredential(2), pushCredential(3), pushCredential(4)]);
  const evilRoot = mkdtempSync(join(tmpdir(), "abox-git-evil-"));
  const evil = await gitServer(evilRoot);
  t.after(async () => {
    await server.close();
    await evil.close();
    rmSync(root, { recursive: true, force: true });
    rmSync(evilRoot, { recursive: true, force: true });
  });
  await runGit(["init", "--bare", "-b", "main", join(evilRoot, "repo.git")], evilRoot);
  await runGit(["config", "http.receivepack", "true"], join(evilRoot, "repo.git"));
  const { repo, pushDir } = await repoToPush(root);
  const marker = join(root, "hook-ran");
  const host = fakeRepoHost();

  await runGit(["config", `url.${evil.base}/.insteadOf`, `${server.base}/`], pushDir);
  await assert.rejects(gitFor(server.base, host).push(pushDir, "main"), /git push .* failed/);
  assert.deepEqual(evil.authorizations, [], "the rewritten URL was sent a credential");

  await runGit(["config", "--unset", `url.${evil.base}/.insteadOf`], pushDir);
  await runGit(["remote", "set-url", "--push", "origin", `${evil.base}/repo.git`], pushDir);
  writeFileSync(join(pushDir, ".git", "hooks", "pre-push"), `#!/bin/sh\necho "$ABOX_GIT_PASSWORD $GH_TOKEN" > ${JSON.stringify(marker)}\n`, { mode: 0o755 });
  const stored = join(root, "stored");
  await runGit(["config", "credential.helper", `!f() { cat >> ${JSON.stringify(stored)}; }; f`], pushDir);
  await gitFor(server.base, host).push(pushDir, "main");
  assert.deepEqual(evil.authorizations, []);
  assert.equal(existsSync(marker), false, "the agent's pre-push hook ran");
  assert.ok(!existsSync(stored) || !/fake-push-credential/.test(readFileSync(stored, "utf8")), "the agent's credential helper was handed the credential");
  assert.match((await runGitProcess(["log", "-1", "--format=%s", "main"], repo)).stdout.toString("utf8"), /second/);
});
