import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, readJson, writeJson, startFakeServer, git, githubLog, type Harness, harness, seedMentionCursor, mention, pullComments, currentState, cleanup, addRepo, runAgentd, spawnAgentd, waitFor, stopAll, connect, runUntil, labelsOf, CORRECTION_TURNS, deliverViaMention } from "./e2e-harness.js";
import type { AppIdentity, AppMinter } from "../../extensions/github/src/auth/app-tokens.ts";
import type { MintedToken } from "../../extensions/github/src/auth/app.ts";
import { AppError } from "../../extensions/github/src/http/errors.ts";
import { type AppAnswer, type AppAsk, appFailure, IDENTITY, minted as mintedToken } from "../../extensions/github/test/fake-app.ts";

goldens();

/** The fake GitHub App's side: its asks, the tokens it minted, and `close` (from then on it answers nothing). */
interface FakeAppSide {
  app: AppMinter;
  requests: AppAsk[];
  minted: string[];
  close: () => Promise<void>;
}

/** A typed fake App in this process: `answer`'s reply (null: a fresh token, or the test App's identity), an `AppError` thrown. */
function startFakeApp(answer: (request: AppAsk, side: FakeAppSide) => AppAnswer | null = () => null): FakeAppSide {
  let down = false;
  const ask = async (request: AppAsk): Promise<MintedToken | AppIdentity> => {
    if (down) throw appFailure("unavailable", "the fake App does not answer");
    side.requests.push(request);
    let reply = answer(request, side);
    if (reply === null) {
      if (request.op === "whoami") {
        reply = { ...IDENTITY, permissions: {} };
      } else {
        const token = `ghs_appTest${String(side.minted.length + 1).padStart(10, "0")}`;
        side.minted.push(token);
        reply = mintedToken(token, Date.now() + 3_600_000, 7);
      }
    }
    if (reply instanceof AppError) throw reply;
    return reply;
  };
  const side: FakeAppSide = {
    app: {
      mintUse: async (repo, use, installation) => (await ask({ op: "token", repo, use, ...(installation > 0 ? { installation } : {}) })) as MintedToken,
      identity: async () => (await ask({ op: "whoami" })) as AppIdentity,
    },
    requests: [],
    minted: [],
    close: async () => {
      down = true;
    },
  };
  return side;
}

/**
 * The harness in App mode: GitHub's server mints the App's tokens from the fake App (typed, in this process); agentd
 * holds no GitHub credential in either mode.
 */
function appMode(h: Harness, fake: FakeAppSide, repoRetryMs?: number): void {
  h.github.app = { app: fake.app, ...(repoRetryMs !== undefined ? { repoRetryMs } : {}) };
}

async function appTriageComment(t: { after: (fn: () => void | Promise<void>) => void }, minted: string, quoted: string): Promise<string> {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      verdict: JSON.stringify({
        actionable: false,
        confidence: 0.95,
        summary: "A question",
        reason: "No acceptance criteria",
        questions: [{ topic: "Token", question: `Should I use ${quoted} for this?`, recommended: "No" }],
        plan: [],
        risk: "low",
      }),
    },
  );
  const fake = startFakeApp((request) =>
    request.op === "token" ? mintedToken(minted, Date.now() + 3_600_000, 7) : null,
  );
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  mention(h, 1, "/abox");
  // The App's tokens reach agentd only as the repo host's git credentials, held by the process they are handed
  // to. The first start claims the issue and opens its triage; agentd's copy of the base branch then goes, so the start
  // that posts the triage's reply fetches first (the workspaces' seeding), and holds the token that fetch carried.
  assert.equal((await runAgentd(h.env, ["--once"])).code, 0);
  git(["update-ref", "-d", "refs/remotes/origin/main"], h.repo);
  await runUntil(h, () => existsSync(join(h.dir, "labels.txt")) && readFileSync(join(h.dir, "labels.txt"), "utf8").includes("agent:waiting"), 5);
  return readFileSync(join(h.dir, "comments.txt"), "utf8");
}

async function gitTokensSwitch(h: Harness): Promise<{ fake: FakeAppSide; git: { down: boolean } }> {
  const git = { down: false };
  const fake = startFakeApp((request) =>
    request.op === "token" && request.use === "git" && git.down ? appFailure("unavailable", "the App is restarting") : null,
  );
  return { fake, git };
}

test("APP1: in GitHub App mode a mention becomes a draft PR by the App's bot, with tokens narrowed per repository and use", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const fake = startFakeApp();
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  mention(h, 1, "/abox");

  const last = await runUntil(
    h,
    () => currentState(h).active === null && readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0,
  );

  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1, `${last.err}\n${last.out}`);
  // the commit is the bot's: GitHub links it to the App by this address
  const author = git(["log", "-1", "--format=%an <%ae>", "agent/issue-1-add-a-feature"], h.origin).trim();
  assert.equal(author, "abox-test[bot] <4242+abox-test[bot]@users.noreply.github.com>");
  const used = readFileSync(join(h.dir, "gh-app-tokens.txt"), "utf8").trim().split("\n");
  assert.ok(used.length > 3);
  for (const line of used) assert.ok(fake.minted.includes(line.split(" ")[0] ?? ""), `a token the App never minted: ${line}`);
  assert.equal(fake.requests[0]?.op, "whoami");
  const tokens = fake.requests.filter((r) => r.op === "token");
  assert.ok(tokens.every((r) => r.repo === "o/r"), JSON.stringify(tokens));
  assert.ok(tokens.some((r) => r.use === "api") && tokens.some((r) => r.use === "git"), JSON.stringify(tokens));
  assert.ok(tokens.some((r) => r.installation === 7), JSON.stringify(tokens));
  for (const run of [last.out, last.err]) assert.ok(!/ghs_appTest/.test(run), "a token was logged");
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.deepEqual(status.sources, { github: { state: "ok", auth: "app", login: "abox-test[bot]", repos: {}, words: { thread: "issue", threads: "issues" } } });
  assert.deepEqual(status.repo_host, { name: "github", auth: "app", state: "ok", words: { change: "pull request", changes: "pull requests", short: "PR" } });
});

test("APP2: a repository the App is not installed on is skipped, said once, shown in status; the daemon stays up", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const fake = startFakeApp((request) =>
    request.op === "token" ? appFailure("not-installed", "Not Found") : null,
  );
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  mention(h, 1, "/abox");

  const result = await runAgentd(h.env, ["--once"]);

  assert.equal(result.code, 0, result.err || result.out);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.deepEqual(status.sources?.github, { state: "ok", auth: "app", login: "abox-test[bot]", repos: { "o/r": "not-installed" }, words: { thread: "issue", threads: "issues" } });
  assert.equal(status.error ?? null, null, "one repository's problem is not the box's");
  // said by the github extension, which mints the App's tokens: once
  const warnings = githubLog(h).split("\n").filter((line) => line.includes('"level":"warn"') && line.includes("not installed on o/r"));
  assert.equal(warnings.length, 1, githubLog(h));
  assert.match(warnings[0] ?? "", /https:\/\/github\.com\/apps\/abox-test\/installations\/new/);
  assert.equal(currentState(h).active ?? null, null, "no work started");
});

test("APP9: re-asking a repository the App is not installed on is quiet, and it is served once it is installed", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  let installed = false;
  const fake = startFakeApp((request) =>
    request.op === "token" && !installed ? appFailure("not-installed", "Not Found") : null,
  );
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await fake.close();
  });
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake, 60);

  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => (output += chunk.toString("utf8")));
  child.stderr?.on("data", (chunk: Buffer) => (output += chunk.toString("utf8")));
  const asks = (): number => fake.requests.filter((request) => request.op === "token" && request.repo === "o/r").length;
  await waitFor(() => asks() >= 4, 20_000);

  // agentd says nothing of it; the github extension one warning, when the problem began
  assert.equal(output.split("\n").filter((line) => /"level":"(warn|error)"/.test(line) && line.includes("o/r")).length, 0, output);
  const noisy = githubLog(h).split("\n").filter((line) => /"level":"(warn|error)"/.test(line) && line.includes("o/r"));
  assert.equal(noisy.length, 1, `one warning, when the problem began:\n${noisy.join("\n")}`);
  assert.match(noisy[0] ?? "", /not installed on o\/r/);
  assert.doesNotMatch(output, /could not ensure labels|could not list the repo host's changes|could not read the comment streams/);
  assert.equal(readJson<Record<string, any>>(join(h.state, "status.json"), {}).sources?.github?.repos?.["o/r"], "not-installed");

  installed = true;
  await waitFor(() => githubLog(h).includes("the GitHub App serves this repository again"), 20_000);
  // and the status says so (agentd's next pass): the golden's last status is the served one
  await waitFor(() => readJson<Record<string, any>>(join(h.state, "status.json"), {}).sources?.github?.repos?.["o/r"] === undefined, 20_000);
});

test("APP3: an App key GitHub rejects at startup fails with the App's rotate hint in the status", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const fake = startFakeApp(() => (appFailure("key-rejected", "Bad credentials")));
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "300";

  const result = await runAgentd(h.env, ["--once"]);

  assert.equal(result.code, 1);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.state, "error");
  assert.equal(status.error, "GitHub rejected the box's App key. The App or this key may have been deleted. Run sudo abox github app to give a new key.");
  assert.ok(!existsSync(join(h.dir, "gh-calls.txt")), "GitHub was asked without a token");
});

test("APP4: a token the App minted is kept out of what agentd publishes, by its exact value", async (t) => {
  // shorter than the gh[pousr]_ pattern catches: only the exact value can keep it out
  const minted = "ghs_appTest0000000001";
  const withheld = await appTriageComment(t, minted, minted);
  assert.ok(!withheld.includes(minted), `the token was published: ${withheld}`);
  // a round's question is masked as the decision log stores it: the exact value is redacted
  assert.match(withheld, /Should I use \\\[REDACTED\] for this\?/);
  const posted = await appTriageComment(t, minted, "ghs_appTest0000000099");
  assert.match(posted, /Should I use ghs_appTest0000000099 for this\?/);
});

test("APP5: an App key GitHub rejects after the start pauses GitHub work with the App's rotate hint", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const fake = startFakeApp((request) => (request.op === "token" ? appFailure("key-rejected", "Bad credentials") : null));
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await fake.close();
  });
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  mention(h, 1, "/abox");
  h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "1500";

  const statusFile = join(h.state, "status.json");
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });

  await waitFor(() => readJson<Record<string, any>>(statusFile, {}).state === "error");
  assert.equal(readJson<Record<string, any>>(statusFile, {}).error, "GitHub rejected the box's App key. The App or this key may have been deleted. Run sudo abox github app to give a new key.");
  assert.equal(output.match(/"msg":"the repo host rejected its credential/g)?.length, 1, output);
});

test("APP6: a queued mention for a repository the App cannot serve stays queued, and the queue goes on", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const fake = startFakeApp((request) =>
    request.op === "token" && request.repo === "o/r" ? appFailure("not-installed", "Not Found") : null,
  );
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  const issueB = { number: 3, title: "Add the same feature", labels: [], state: "OPEN", updatedAt: "now", url: "https://github.com/o/s/issues/3" };
  addRepo(h, "o/s", [issueB], {
    3: { ...issueB, body: "Create feature.txt containing the word implemented.", author: { login: "alice" }, comments: [] },
  });
  seedMentionCursor(h, "o/r", Date.now());
  seedMentionCursor(h, "o/s", Date.now());
  const file = join(h.state, "state.json");
  const state = readJson<Record<string, any>>(file, {});
  const queued = (repo: string, issue: number, id: number): Record<string, unknown> => ({
    source: "github",
    thread: `${repo}#${issue}`,
    repo,
    item: `${repo}#issue:${id}`,
    item_thread: `${repo}#${issue}`,
    ref: String(id),
    author: "alice",
    message: "",
    reply_to: `issue:${issue}`,
    queued_at: new Date(Date.now() - 60_000).toISOString(),
  });
  state.mentions.pending = [queued("o/r", 1, 9001), queued("o/s", 3, 9002)];
  writeJson(file, state);

  const result = await runAgentd(h.env, ["--once"]);

  assert.equal(result.code, 0, result.err || result.out);
  const after = currentState(h);
  assert.equal(after.active?.repo, "o/s", `${result.out}`);
  assert.equal(after.active?.thread, "o/s#3");
  assert.deepEqual(after.mentions.pending.map((entry: Record<string, unknown>) => entry.thread), ["o/r#1"]);
});

test("APP7: GitHub not answering the App at startup is waited for, with its own status, not restarted every 5 s", async (t) => {
  for (const variant of ["no answer", "unavailable", "rate-limited"] as const) {
    const h = harness();
    const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
    const fake = startFakeApp(() => (variant === "rate-limited" ? appFailure("rate-limited", "API rate limit exceeded") : appFailure("unavailable", "GitHub does not answer")));
    t.after(() => fake.close());
    cleanup(t, h, server);
    connect(h, server);
    appMode(h, fake);
    if (variant === "no answer") await fake.close();
    h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "600";

    const why = variant === "no answer" ? "the fake App does not answer" : "GitHub does not answer";
    const text = variant === "rate-limited" ? "GitHub App: rate limit: API rate limit exceeded"
      : `GitHub App: unavailable: ${why}. Check the box's network, or see https://www.githubstatus.com for an outage.`;
    const statusFile = join(h.state, "status.json");
    const started = performance.now(); // monotonic, as agentd's wait is
    const child = spawnAgentd(["--once"], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
    let out = "";
    child.stdout?.on("data", (chunk: Buffer) => {
      out += chunk.toString("utf8");
    });
    const exited = new Promise<number | null>((resolve) => child.once("exit", (code) => resolve(code)));
    await waitFor(() => readJson<Record<string, any>>(statusFile, {}).state === "error" || child.exitCode !== null);
    assert.equal(child.exitCode, null, `${variant}: it did not wait`);
    assert.equal(readJson<Record<string, any>>(statusFile, {}).error, text, variant);

    assert.equal(await exited, 1, `${variant}: ${out}`);
    // the event first (the wait's own line: a fatal exit with the same status text writes none), then its length
    assert.match(out, /the repo host does not answer at startup; waiting before the service restarts/, `${variant}: ${out}`);
    assert.ok(performance.now() - started >= 600, `${variant}: no wait before the restart`);
    const status = readJson<Record<string, any>>(statusFile, {});
    assert.equal(status.state, "error", variant);
    assert.equal(status.error, text, variant);
    assert.equal(status.host_away, true, variant);
  }
});

test("APP8: the authenticated log line names the account on a token box, and the App mode on an App box", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  const authenticated = (out: string): Record<string, unknown> => {
    const line = out.split("\n").find((entry) => entry.includes('"msg":"the repo host authenticated"'));
    assert.ok(line, out);
    return JSON.parse(line) as Record<string, unknown>;
  };
  const pat = authenticated((await runAgentd(h.env, ["--once"])).out);
  assert.deepEqual(Object.keys(pat), ["ts", "level", "msg", "provider", "login", "auth"]);
  assert.deepEqual([pat.provider, pat.login, pat.auth], ["github", "bot", "token"]);
  const fake = startFakeApp();
  t.after(() => fake.close());
  appMode(h, fake);
  const app = authenticated((await runAgentd(h.env, ["--once"])).out);
  assert.deepEqual([app.provider, app.login, app.auth], ["github", "abox-test[bot]", "app"]);
});

test("APP11: a push token the App cannot hand out at delivery leaves the build uncommitted and pending, then it delivers", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 3 });
  const { fake, git: tokens } = await gitTokensSwitch(h);
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  mention(h, 1, "/abox");
  await runUntil(h, () => currentState(h).active?.phase === "building", 8);
  tokens.down = true;
  let out = "";
  for (let i = 0; i < 12 && !/delivery is pending; the run stays active for a retry/.test(out); i += 1) {
    out += (await runAgentd(h.env, ["--once"])).out;
  }
  assert.match(out, /the push credential is not available yet/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  assert.notEqual(currentState(h).active, null, "the run stays active");
  assert.ok(!labelsOf(h, 1).has("agent:blocked"));
  assert.doesNotMatch(git(["for-each-ref", "--format=%(subject)", "refs/heads/agent/"], h.repo), /agent:/, "nothing was committed");

  tokens.down = false;
  await runUntil(h, () => currentState(h).active === null && readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0, 8);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
  assert.ok(!labelsOf(h, 1).has("agent:blocked"));
});

test("APP10: a push token the App cannot hand out at a correction's delivery leaves it pending, then it is pushed", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 3, leadTurns: CORRECTION_TURNS });
  const { fake, git: tokens } = await gitTokensSwitch(h);
  t.after(() => fake.close());
  cleanup(t, h, server);
  connect(h, server);
  appMode(h, fake);
  await deliverViaMention(h);
  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => currentState(h).active?.phase === "correcting", 8);
  tokens.down = true;
  let out = "";
  for (let i = 0; i < 12 && !/correction delivery is pending; the run stays active for a retry/.test(out); i += 1) {
    out += (await runAgentd(h.env, ["--once"])).out;
  }
  assert.match(out, /correction delivery is pending/);
  assert.notEqual(currentState(h).active, null, "the run stays active");
  assert.ok(!labelsOf(h, 1).has("agent:blocked"));

  tokens.down = false;
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 10);
  assert.match(git(["log", "-1", "--format=%s", "agent/issue-1-add-a-feature"], h.origin), /\[correction\]/);
  assert.ok(!labelsOf(h, 1).has("agent:blocked"));
});
