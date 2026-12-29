/** agentd's git runs only in its own bare repository; what the agents changed comes back as an export it scans. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { PREPARED_MISSING, projectAgentsMd, seedWorkspace } from "../src/run/build.js";
import type { StepEvent } from "../src/run/verify.js";
import { WorkspaceClient, WorkspaceError } from "../src/workspace.js";
import { runOnce } from "../../contracts/lib/run.js";
import { resolveRoleModels, type RepoConfig } from "../src/config.js";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { deliverFlat as verifyAndDeliver, deliveryRig, prepareFlat, rigGit, type DeliveryRig } from "./delivery-rig.js";

const repo: RepoConfig = {
  slug: "o/r",
  base: "main",
  setup: [],
  test: [],
  timeout_min: 60,
  enabled: true,
  max_parallel_runs: 1,
};

const ISSUE = { number: 1, title: "A feature", labels: [], author: "unknown", open: true, url: "", body: "", comments: [] };

type Host = ReturnType<typeof fakeRepoHost>;

/** A repo host (repo-host@1's fake) whose first draft fails, the branch pushed; the next makes the change. */
function flakyHost(): Host {
  const host = fakeRepoHost();
  const draft = host.draft;
  let created = 0;
  host.draft = async (body) => {
    created += 1;
    if (created === 1) throw new Error("the host said no");
    return draft(body);
  };
  return host;
}

/** A repo host that already holds the branch's open change: asked for none. */
function existingHost(): Host {
  const host = fakeRepoHost({ changes: [{ id: "o/r#7", url: "u", state: "open", head: "agent/issue-1", base: "main" }] });
  host.draft = async () => assert.fail("a second change");
  return host;
}

function deliveryOptions(rig: DeliveryRig, given: Record<string, unknown> = {}): Parameters<typeof verifyAndDeliver>[0] {
  const { host, ...over } = given;
  return {
    target: {
      kind: "draft",
      host: host ?? fakeRepoHost(),
      runID: "run-1",
      models: resolveRoleModels({ model: "deepseek/deepseek-flash", roles: {} }),
      cost: { totalUSD: 0, sessions: [], unpriced: false },
      durationMs: 1,
      scope: { otherRepos: [] },
    },
    git: rig.git(),
    access: rig.access,
    repo,
    thread: ISSUE,
    branch: "agent/issue-1",
    modelKeys: [],
    summary: "did it",
    log: () => {},
    ...over,
  } as unknown as Parameters<typeof verifyAndDeliver>[0];
}

/** A correction's: the existing change as the target. */
function correctionOptions(rig: DeliveryRig, given: Partial<Parameters<typeof verifyAndDeliver>[0]> = {}): Parameters<typeof verifyAndDeliver>[0] {
  return { target: { kind: "existing" }, git: rig.git(), access: rig.access, repo, thread: ISSUE, branch: "agent/issue-1", summary: "x", modelKeys: [], log: () => {}, ...given };
}

test("the one prepare (a flat unit) discards a dirty previous run before switching branches, in the agents' tree", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "README.md"), "leftover\n");
  rigGit(rig.tree, "add", "README.md");
  await prepareFlat({ git: rig.git(), access: rig.access, repo, branch: "agent/issue-2" });
  assert.equal(rigGit(rig.tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-2");
  assert.equal(rigGit(rig.tree, "status", "--porcelain").trim(), "");
  assert.equal(readFileSync(join(rig.tree, "README.md"), "utf8"), "base\n");
  assert.equal(rigGit(rig.repoDir, "rev-parse", "--is-bare-repository").trim(), "true");
});

test("delivery: agentd commits the exported tree itself and pushes it, whatever the tests do to the agents' index", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const sneaky = "printf 'sneaked in\\n' > extra.txt && git add extra.txt && git -c user.name=x -c user.email=x@y commit -qm sneaky";
  const result = await verifyAndDeliver(deliveryOptions(rig, { repo: { ...repo, test: [sneaky] } }));
  assert.equal((result as { status: string }).status, "delivered", JSON.stringify(result));
  assert.equal(rig.originFile("agent/issue-1", "feature.txt"), "implemented\n");
  assert.throws(() => rig.originFile("agent/issue-1", "extra.txt"), "the file staged by a test was pushed");
  assert.equal(rigGit(rig.dir, "--git-dir", rig.origin, "log", "-1", "--format=%s%n%an <%ae>", "agent/issue-1").trim(), "agent: A feature (#1)\nabox <abox@localhost>");
});

function stepTrace(events: StepEvent[]): { trace: string[]; timed: boolean } {
  return {
    trace: events.map((event) => (event.phase === "start" ? `${event.step}:start` : `${event.step}:${event.outcome}`)),
    timed: events.every((event) => event.phase === "start" || event.outcome === "skipped" || (typeof event.ms === "number" && event.ms >= 0)),
  };
}

test("each step of a delivery is a start and an end with its time and outcome; a command's time is kept", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const events: StepEvent[] = [];
  const result = await verifyAndDeliver(deliveryOptions(rig, { repo: { ...repo, test: ["true"] }, onStep: (event: StepEvent) => events.push(event) }));
  assert.equal((result as { status: string }).status, "delivered", JSON.stringify(result));
  const { trace, timed } = stepTrace(events);
  assert.deepEqual(trace, ["export:start", "export:ok", "tests:start", "tests:ok", "scan:start", "scan:ok", "push:start", "push:ok", "change:start", "change:ok"]);
  assert.ok(timed, JSON.stringify(events));
  assert.deepEqual((result as { paths: string[] }).paths, ["feature.txt"]);
  const validation = (result as { validation: Array<{ ms?: number }> }).validation;
  assert.equal(typeof validation[0]?.ms, "number");

  const none = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(none.tree, "feature.txt"), "implemented\n");
  const noneEvents: StepEvent[] = [];
  await verifyAndDeliver(deliveryOptions(none, { onStep: (event: StepEvent) => noneEvents.push(event) }));
  assert.deepEqual(stepTrace(noneEvents).trace.slice(2, 4), ["tests:start", "tests:skipped"]);
  const failing = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(failing.tree, "feature.txt"), "implemented\n");
  const failingEvents: StepEvent[] = [];
  const failed = await verifyAndDeliver(deliveryOptions(failing, { repo: { ...repo, test: ["false"] }, onStep: (event: StepEvent) => failingEvents.push(event) }));
  assert.equal((failed as { status: string }).status, "blocked");
  assert.deepEqual(stepTrace(failingEvents).trace, ["export:start", "export:ok", "tests:start", "tests:failed"]);

  const ci = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  mkdirSync(join(ci.tree, ".github", "workflows"), { recursive: true });
  writeFileSync(join(ci.tree, ".github", "workflows", "ci.yml"), "on: push\n");
  const ciEvents: StepEvent[] = [];
  await verifyAndDeliver(deliveryOptions(ci, { onStep: (event: StepEvent) => ciEvents.push(event) }));
  assert.deepEqual(stepTrace(ciEvents).trace.slice(-2), ["scan:start", "scan:ok"], "a CI file waits for a person: nothing is pushed");
});

test("the shortcuts write the steps they do not run as skipped: an existing pull request, a recovered push", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const existing = existingHost();
  const events: StepEvent[] = [];
  const result = await verifyAndDeliver(deliveryOptions(rig, { host: existing, onStep: (event: StepEvent) => events.push(event) }));
  assert.equal((result as { status: string }).status, "delivered");
  assert.deepEqual(stepTrace(events).trace, ["export:skipped", "tests:skipped", "scan:skipped", "push:skipped", "change:skipped"]);
  assert.deepEqual((result as { paths: string[] }).paths, []);

  const failingPr = flakyHost();
  const first: StepEvent[] = [];
  await verifyAndDeliver(deliveryOptions(rig, { host: failingPr, onStep: (event: StepEvent) => first.push(event) }));
  assert.deepEqual(stepTrace(first).trace.slice(-2), ["change:start", "change:failed"]);
  const second: StepEvent[] = [];
  await verifyAndDeliver(deliveryOptions(rig, { host: failingPr, onStep: (event: StepEvent) => second.push(event) }));
  assert.deepEqual(stepTrace(second).trace, ["export:start", "export:ok", "tests:skipped", "scan:skipped", "push:skipped", "change:start", "change:ok"]);

  const pr = await deliveryRig(repo, { "README.md": "base\n" }, { t, pr: { "feature.txt": "implemented\n" } });
  writeFileSync(join(pr.tree, "feature.txt"), "implemented\ncorrected\n");
  const correction: StepEvent[] = [];
  const corrected = await verifyAndDeliver(correctionOptions(pr, { onStep: (event) => correction.push(event) }));
  assert.equal((corrected as { status: string }).status, "delivered", JSON.stringify(corrected));
  assert.deepEqual(stepTrace(correction).trace, ["export:start", "export:ok", "tests:start", "tests:skipped", "scan:start", "scan:ok", "push:start", "push:ok"]);
});

test("a correction's pushed commit is the change's subject with [correction]", async (t) => {
  const pr = await deliveryRig(repo, { "README.md": "base\n" }, { t, pr: { "feature.txt": "implemented\n" } });
  writeFileSync(join(pr.tree, "feature.txt"), "implemented\ncorrected\n");
  const corrected = await verifyAndDeliver(correctionOptions(pr));
  assert.equal((corrected as { status: string }).status, "delivered", JSON.stringify(corrected));
  assert.equal(rigGit(pr.dir, "--git-dir", pr.origin, "log", "-1", "--format=%s", "agent/issue-1").trim(), "agent: A feature (#1) [correction]");
});

function diffSink(): { texts: string[]; storeDiff: (text: string) => boolean } {
  const texts: string[] = [];
  return { texts, storeDiff: (text) => (texts.push(text), true) };
}

const diffOf = (result: unknown): Record<string, unknown> | undefined => (result as { diff?: Record<string, unknown> }).diff;

test("the delivered diff is stored masked, with git's counts of the whole change; without a store none is made", async (t) => {
  const PLAIN = "plain-value-12345";
  const rig = await deliveryRig(repo, { "README.md": "base\n", "conf.txt": `one\nendpoint ${PLAIN}\nthree\n` }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  writeFileSync(join(rig.tree, "README.md"), "base\nmore\n");
  writeFileSync(join(rig.tree, "conf.txt"), `one\nendpoint ${PLAIN}\nTHREE\n`);
  writeFileSync(join(rig.tree, ".env"), "HOST=db.internal\nDB_USER=app\nDB_PASSWORD=hunter2hunter2\n");
  const sink = diffSink();
  const result = await verifyAndDeliver(deliveryOptions(rig, { plain: [PLAIN], storeDiff: sink.storeDiff }));
  assert.equal((result as { status: string }).status, "delivered", JSON.stringify(result));
  assert.deepEqual(diffOf(result), { files: 4, added: 6, removed: 1, stored: true });
  assert.equal(sink.texts.length, 1);
  const text = sink.texts[0] as string;
  assert.match(text, /^diff --git a\/feature\.txt b\/feature\.txt$/m);
  assert.match(text, /^\+implemented$/m);
  assert.match(text, /^\+HOST=\[MASKED\]$/m, "the .env file's three lines");
  assert.ok(!text.includes("hunter2"), text);
  assert.match(text, /^ endpoint \[MASKED\]$/m, "a plain value in a context line (-U3)");
  assert.match(text, /^-three$/m);

  const none = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(none.tree, "feature.txt"), "implemented\n");
  const plain = await verifyAndDeliver(deliveryOptions(none));
  assert.equal((plain as { status: string }).status, "delivered");
  assert.equal("diff" in plain, false);
});

test("the delivered diff is cut after the last whole file under 256 KiB; one file over 1 MiB is cut at a line", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  const lines = (file: number, count: number): string => Array.from({ length: count }, (_, i) => `file ${file} line ${String(i).padStart(5, "0")} ${"x".repeat(60)}`).join("\n") + "\n";
  for (let file = 0; file < 40; file += 1) writeFileSync(join(rig.tree, `f${String(file).padStart(2, "0")}.txt`), lines(file, 100));
  const sink = diffSink();
  const result = await verifyAndDeliver(deliveryOptions(rig, { storeDiff: sink.storeDiff }));
  assert.deepEqual(diffOf(result), { files: 40, added: 4000, removed: 0, stored: true, truncated: true });
  const text = sink.texts[0] as string;
  assert.ok(Buffer.byteLength(text) <= 256 * 1024, String(Buffer.byteLength(text)));
  const sections = text.split(/^(?=diff --git )/m);
  assert.ok(sections.length > 20 && sections.length < 40, String(sections.length));
  for (const section of sections) assert.equal(section.split("\n").filter((line) => line.startsWith("+file ")).length, 100, "every kept file is whole");

  const big = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(big.tree, "big.txt"), lines(0, 20_000));
  const bigSink = diffSink();
  const bigResult = await verifyAndDeliver(deliveryOptions(big, { storeDiff: bigSink.storeDiff }));
  assert.deepEqual(diffOf(bigResult), { files: 1, added: 20_000, removed: 0, stored: true, truncated: true });
  const bigText = bigSink.texts[0] as string;
  assert.ok(Buffer.byteLength(bigText) <= 256 * 1024 && bigText.endsWith("\n"));
  assert.ok(bigText.split("\n").slice(6, -1).every((line) => /^\+file 0 line \d{5} x{60}$/.test(line)), "only whole lines");
});

test("the delivered diff of the shortcuts: an existing pull request has none, a recovered push stores it; a correction's", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const existing = existingHost();
  const sink = diffSink();
  assert.deepEqual(diffOf(await verifyAndDeliver(deliveryOptions(rig, { host: existing, storeDiff: sink.storeDiff }))), { stored: false, reason: "existing change" });
  assert.equal(sink.texts.length, 0);

  const failingPr = flakyHost();
  await verifyAndDeliver(deliveryOptions(rig, { host: failingPr, storeDiff: sink.storeDiff }));
  const recovered = await verifyAndDeliver(deliveryOptions(rig, { host: failingPr, storeDiff: sink.storeDiff }));
  assert.deepEqual(diffOf(recovered), { files: 1, added: 1, removed: 0, stored: true });
  assert.equal(sink.texts.length, 2, "kept on each tick whose scan passed (the first, before its pull request failed)");
  assert.equal(sink.texts[1], sink.texts[0]);

  const failing = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(failing.tree, "feature.txt"), "implemented\n");
  const unstored = await verifyAndDeliver(deliveryOptions(failing, { storeDiff: () => false }));
  assert.equal((unstored as { status: string }).status, "delivered");
  assert.deepEqual(diffOf(unstored), { files: 1, added: 1, removed: 0, stored: false, reason: "failed" });

  const pr = await deliveryRig(repo, { "README.md": "base\n" }, { t, pr: { "feature.txt": "implemented\n" } });
  writeFileSync(join(pr.tree, "feature.txt"), "implemented\ncorrected\n");
  const correctionSink = diffSink();
  const corrected = await verifyAndDeliver(correctionOptions(pr, { storeDiff: correctionSink.storeDiff }));
  assert.deepEqual(diffOf(corrected), { files: 1, added: 1, removed: 0, stored: true });
  assert.match(correctionSink.texts[0] as string, /^ implemented\n\+corrected$/m, "the correction's own change, on the pull request's commit");
  const answered = await deliveryRig(repo, { "README.md": "base\n" }, { t, pr: { "feature.txt": "implemented\n" } });
  const answer = await verifyAndDeliver(correctionOptions(answered, { storeDiff: correctionSink.storeDiff }));
  assert.equal((answer as { status: string }).status, "answered");
  assert.equal("diff" in answer, false);
});

test("a filter or a diff driver of the agents' clone never runs in agentd's repository", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  const marker = join(rig.dir, "ran-in");
  const script = join(rig.dir, "agent-script");
  writeFileSync(script, `#!/bin/sh\npwd >> ${JSON.stringify(marker)}\ncat\n`, { mode: 0o755 });
  writeFileSync(join(rig.tree, ".gitattributes"), "*.txt filter=agent diff=agent\n");
  rigGit(rig.tree, "config", "filter.agent.clean", script);
  rigGit(rig.tree, "config", "filter.agent.smudge", script);
  rigGit(rig.tree, "config", "diff.agent.textconv", script);
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const result = await verifyAndDeliver(deliveryOptions(rig));
  assert.equal((result as { status: string }).status, "delivered", JSON.stringify(result));
  const ran = existsSync(marker) ? readFileSync(marker, "utf8").trim().split("\n") : [];
  assert.ok(ran.every((dir) => !dir.startsWith(rig.repoDir) && !dir.includes("/repos/")), ran.join(", "));
});

test("a delivery with no prepared commit is refused with what to do", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  rigGit(rig.repoDir, "update-ref", "-d", "refs/abox/prepared/agent/issue-1");
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const result = await verifyAndDeliver(deliveryOptions(rig));
  assert.deepEqual(result, { status: "blocked", reason: PREPARED_MISSING, validation: [], highRisk: [], paths: [] });
  const correction = await verifyAndDeliver(correctionOptions(rig));
  assert.equal((correction as { reason?: string }).reason, PREPARED_MISSING);
});

test("a pushed build whose PR is missing is recovered without the tests; another commit on the branch is not", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const tested = join(rig.dir, "tested");
  const withTests = { repo: { ...repo, test: [`touch ${JSON.stringify(tested)}`] } };
  const failingPr = flakyHost();
  const first = await verifyAndDeliver(deliveryOptions(rig, { ...withTests, host: failingPr }));
  assert.equal((first as { retryable?: boolean }).retryable, true);
  rmSync(tested);
  const second = await verifyAndDeliver(deliveryOptions(rig, { ...withTests, host: failingPr }));
  assert.equal((second as { status: string }).status, "delivered");
  assert.equal(existsSync(tested), false, "the recovered delivery ran the tests again");

  const other = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(other.tree, "feature.txt"), "implemented\n");
  const base = rigGit(other.repoDir, "rev-parse", "refs/abox/prepared/agent/issue-1").trim();
  const exported = await other.access.helper.export({ git: other.git(), repoDir: other.repoDir, repo: repo.slug, base });
  assert.ok(exported);
  const foreign = rigGit(other.repoDir, "commit-tree", exported.tree, "-p", base, "-m", "someone else").trim();
  rigGit(other.repoDir, "update-ref", "refs/remotes/origin/agent/issue-1", foreign);
  const otherTested = join(other.dir, "tested");
  await verifyAndDeliver(deliveryOptions(other, { repo: { ...repo, test: [`touch ${JSON.stringify(otherTested)}`] } }));
  assert.equal(existsSync(otherTested), true, "a foreign commit was taken for agentd's push");
});

test("the project's AGENTS.md comes from agentd's repository; a link is not followed", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n", "AGENTS.md": "be kind\n" }, { t });
  const prepared = rigGit(rig.repoDir, "rev-parse", "refs/abox/prepared/agent/issue-1").trim();
  assert.equal(await projectAgentsMd(rig.git(), rig.repoDir, prepared), "be kind\n");
  const linked = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  const seed = join(linked.dir, "seed2");
  rigGit(linked.dir, "clone", "-q", linked.origin, seed);
  symlinkSync("/run/credentials/abox-agentd.service/gh_token", join(seed, "AGENTS.md"));
  rigGit(seed, "add", "-A");
  rigGit(seed, "commit", "-qm", "a link");
  rigGit(seed, "push", "-q", "origin", "HEAD:main");
  const commit = await prepareFlat({ git: linked.git(), access: linked.access, repo, branch: "agent/issue-3" });
  assert.equal(await projectAgentsMd(linked.git(), linked.repoDir, commit), null);
});

/** The security-sensitive files of a change that waits for a person. */
const heldFiles = (result: Awaited<ReturnType<typeof verifyAndDeliver>>): string[] => {
  assert.equal(result.status, "held", JSON.stringify(result));
  return result.status === "held" ? result.members.flatMap((member) => member.guarded) : [];
};

test("the scan sees a moved workflow, a non-ASCII path under .github and a credential in a file git calls binary", async (t) => {
  const moved = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  const seed = join(moved.dir, "seed3");
  rigGit(moved.dir, "clone", "-q", moved.origin, seed);
  mkdirSync(join(seed, ".github", "workflows"), { recursive: true });
  writeFileSync(join(seed, ".github", "workflows", "ci.yml"), "on: push\n");
  rigGit(seed, "add", "-A");
  rigGit(seed, "commit", "-qm", "ci");
  rigGit(seed, "push", "-q", "origin", "HEAD:main");
  await prepareFlat({ git: moved.git(), access: moved.access, repo, branch: "agent/issue-1" });
  rigGit(moved.tree, "mv", ".github/workflows/ci.yml", "ci.yml");
  const one = await verifyAndDeliver(deliveryOptions(moved));
  assert.deepEqual(heldFiles(one), [".github/workflows/ci.yml"]);

  const unicode = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  mkdirSync(join(unicode.tree, ".github", "actions", "é"), { recursive: true });
  writeFileSync(join(unicode.tree, ".github", "actions", "é", "action.yml"), "runs: {}\n");
  const two = await verifyAndDeliver(deliveryOptions(unicode));
  assert.deepEqual(heldFiles(two), [".github/actions/é/action.yml"]);

  const binary = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(binary.tree, ".gitattributes"), "*.dat -diff\n");
  writeFileSync(join(binary.tree, "blob.dat"), Buffer.concat([Buffer.from("\0\0bin\n"), Buffer.from(`key = ${"gh" + "p_"}${"0123456789abcdefghij".repeat(2)}\n`)]));
  const three = await verifyAndDeliver(deliveryOptions(binary));
  assert.equal((three as { reason?: string }).reason, "the diff or summary contains a credential-looking value");
});

test("the scan reads an added line that looks like a diff header, and holds docs/CODEOWNERS and a linked .github", async (t) => {
  // an added line whose text begins `++ b/` is `+++ b/...` in the diff, a header only above a hunk
  const header = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(header.tree, "notes.txt"), `++ b/${"gh" + "p_"}${"0123456789abcdefghij".repeat(2)}\n`);
  const one = await verifyAndDeliver(deliveryOptions(header));
  assert.equal((one as { reason?: string }).reason, "the diff or summary contains a credential-looking value");

  const owners = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  mkdirSync(join(owners.tree, "docs"));
  writeFileSync(join(owners.tree, "docs", "CODEOWNERS"), "* @someone\n");
  const two = await verifyAndDeliver(deliveryOptions(owners));
  assert.deepEqual(heldFiles(two), ["docs/CODEOWNERS"]);

  const linked = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  mkdirSync(join(linked.tree, "ci", "workflows"), { recursive: true });
  writeFileSync(join(linked.tree, "ci", "workflows", "x.yml"), "on: push\n");
  symlinkSync("ci", join(linked.tree, ".github"));
  const three = await verifyAndDeliver(deliveryOptions(linked));
  assert.deepEqual(heldFiles(three), [".github"]);
});

test("a helper that does not answer at delivery leaves the run pending, not blocked (code review C6)", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const real = rig.access.helper;
  const down = {
    prepare: real.prepare.bind(real),
    export: real.export.bind(real),
    validate: async () => {
      throw new WorkspaceError("the workspace helper does not answer: connect ENOENT /run/abox-workspace/socket", true);
    },
  } as unknown as WorkspaceClient;
  const result = await verifyAndDeliver(deliveryOptions(rig, { access: { helper: down, repoDir: rig.repoDir }, repo: { ...repo, test: ["true"] } }));
  assert.equal((result as { status: string }).status, "blocked");
  assert.equal((result as { retryable?: boolean }).retryable, true);
  const unreachable = { ...down, export: async () => {
    throw new WorkspaceError("the workspace helper does not answer: connect ECONNREFUSED", true);
  } } as unknown as WorkspaceClient;
  const exported = await verifyAndDeliver(deliveryOptions(rig, { access: { helper: unreachable, repoDir: rig.repoDir } }));
  assert.equal((exported as { retryable?: boolean }).retryable, true);
});

test("a pushed build whose tree the agents changed since is committed on top of agentd's push", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const flaky = flakyHost();
  const first = await verifyAndDeliver(deliveryOptions(rig, { host: flaky }));
  assert.equal((first as { retryable?: boolean }).retryable, true);
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\nand more\n");
  const second = await verifyAndDeliver(deliveryOptions(rig, { host: flaky }));
  assert.equal((second as { status: string }).status, "delivered", JSON.stringify(second));
  assert.equal(rig.originFile("agent/issue-1", "feature.txt"), "implemented\nand more\n");
  assert.equal(rigGit(rig.dir, "--git-dir", rig.origin, "rev-list", "--count", "main..agent/issue-1").trim(), "2", "a fast-forward on agentd's push");
});

test("a seed makes agentd's repository when it has none yet (code review C2)", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  const other = { ...rig.access, repoDir: join(rig.dir, "repos", "fresh.git") };
  // the clone beside slot 0's worktree (a seed makes the clone only, never a slot)
  const clone = rig.tree.replace(/@0$/, "");
  rmSync(rig.tree, { recursive: true, force: true });
  rmSync(clone, { recursive: true, force: true });
  assert.equal(await seedWorkspace({ git: rig.git(), access: other, repo, log: () => {} }), true);
  assert.equal(existsSync(join(other.repoDir, "HEAD")), true);
  assert.equal(rigGit(clone, "show", "refs/remotes/origin/main:README.md"), "base\n");
  assert.equal(existsSync(rig.tree), false, "no slot");
});

test("a killed command whose child escaped its process group does not hold the caller (code review C7)", async () => {
  const started = Date.now();
  const result = await runOnce("sh", ["-c", "python3 -c 'import os,time; os.setsid(); time.sleep(30)' & sleep 30"], { timeoutMs: 300 });
  assert.equal(result.timedOut, true);
  assert.ok(Date.now() - started < 15_000, `${Date.now() - started} ms`);
});

function gone(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return false;
  } catch {
    return true;
  }
}

test("a stop during the tests closes the helper's connection: the commands stop and nothing is pushed", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const pidFile = join(rig.dir, "test.pid");
  const abort = new AbortController();
  let requested = false;
  const started = Date.now();
  const timer = setInterval(() => {
    if (!existsSync(pidFile) || readFileSync(pidFile, "utf8").trim() === "") return;
    clearInterval(timer);
    requested = true;
    abort.abort();
  }, 50);
  t.after(() => clearInterval(timer));
  const result = await verifyAndDeliver(
    deliveryOptions(rig, { repo: { ...repo, test: [`echo $$ > ${pidFile}; sleep 30`] }, stop: { requested: () => requested, signal: abort.signal } }),
  );
  assert.equal(result.status, "stopped", JSON.stringify(result));
  assert.ok(Date.now() - started < 20_000, `${Date.now() - started} ms`);
  assert.throws(() => rig.originFile("agent/issue-1", "feature.txt"), "nothing was pushed");
  const pid = Number(readFileSync(pidFile, "utf8").trim());
  const deadline = Date.now() + 15_000;
  while (!gone(pid) && Date.now() < deadline) await new Promise((resolve) => setTimeout(resolve, 100));
  assert.ok(gone(pid), "the test command was stopped");
});

test("a stop asked before the step's export, or before its push, ends it with nothing pushed", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "implemented\n");
  const served = rig.helper.served();
  const before = await verifyAndDeliver(deliveryOptions(rig, { stop: { requested: () => true } }));
  assert.deepEqual(before, { status: "stopped", validation: [] });
  assert.equal(rig.helper.served(), served, "the helper was not asked for the export");
  let looks = 0;
  const late = await verifyAndDeliver(deliveryOptions(rig, { repo: { ...repo, test: ["true"] }, stop: { requested: () => ++looks >= 3 } }));
  assert.equal(late.status, "stopped", JSON.stringify(late));
  assert.equal(looks, 3);
  assert.deepEqual((late as { validation: Array<{ code: number }> }).validation.map((entry) => entry.code), [0], "the tests ran");
  assert.throws(() => rig.originFile("agent/issue-1", "feature.txt"), "nothing was pushed");
});

test("a correction stopped after its tests pushes nothing to the pull request's branch", async (t) => {
  const rig = await deliveryRig(repo, { "README.md": "base\n" }, { t, pr: { "feature.txt": "v1\n" } });
  writeFileSync(join(rig.tree, "feature.txt"), "v2\n");
  let looks = 0;
  const result = await verifyAndDeliver(correctionOptions(rig, { repo: { ...repo, test: ["true"] }, summary: "fixed", stop: { requested: () => ++looks >= 2 } }));
  assert.equal(result.status, "stopped", JSON.stringify(result));
  assert.equal(rig.originFile("agent/issue-1", "feature.txt"), "v1\n");
});

test("a missing workspace asks to send /abox again, naming no abox version", () => {
  assert.match(PREPARED_MISSING, /send `\/abox` again/);
  assert.doesNotMatch(PREPARED_MISSING, /\d+\.\d+/);
});
