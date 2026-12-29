import { test } from "node:test";
import assert from "node:assert/strict";

import { classifyBlock, HOST_HINT, recoveryOf } from "../src/run/blockclass.js";
import { renderBlocked, renderDelivered } from "../src/run/comments.js";
import { renderMaintainerInstruction, renderSteerPrompt } from "../src/feedback.js";
import { buildCorrectionPrompt } from "../src/run/build.js";
import { NEUTRAL_WORDS, type Words } from "../src/words.js";
import { wordsOf } from "../src/daemon/items.js";
import type { RepoConfig } from "../src/config.js";

const MR: Words = { thread: "ticket", threads: "tickets", change: "merge request", changes: "merge requests", short: "MR" };

test("wordsOf: the source's and the host's words, the neutral ones when a provider gave none", () => {
  const health = {
    sources: { forge: { login: "bot", words: { thread: "ticket", threads: "tickets" } }, other: { login: "o" } },
    host: { auth: "token", login: "bot", unavailable: {}, words: { change: "merge request", changes: "merge requests", short: "MR" } },
  };
  assert.deepEqual(wordsOf({ health } as never, "forge"), MR);
  assert.deepEqual(wordsOf({ health } as never, "other"), { ...MR, thread: "thread", threads: "threads" });
  assert.deepEqual(wordsOf({ health: { sources: {}, host: null } }, undefined), NEUTRAL_WORDS);
  const noShort = { ...health, host: { ...health.host, words: { change: "patch", changes: "patches" } } };
  assert.equal(wordsOf({ health: noShort } as never, "forge").short, "patch");
});

test("the replies say the provider's words, and none of GitHub's", () => {
  const ctx = { words: MR, prefix: "/abox" };
  const texts = [
    renderDelivered([{ id: "!7", url: "https://forge.example/acme/api/-/merge_requests/7" }], "Done.", ctx),
    renderDelivered([{ id: "!7", url: "u" }], "Done.", { ...ctx, otherSource: true }),
    recoveryOf("stopped by user", ctx).join("\n"),
    recoveryOf("push failed: denied", ctx).join("\n"),
    renderBlocked("could not start triage: x", "r1", ctx),
    renderSteerPrompt([{ id: 1, source: "change", author: "a", body: "x", createdAt: "t" }], MR),
    renderMaintainerInstruction(undefined, MR),
  ];
  for (const text of texts) assert.doesNotMatch(text, /\bissues?\b|pull request|\bPR\b/i, text);
  assert.match(texts[0]!, /^Draft MR \[!7\]\(https:/m);
  assert.match(texts[1]!, /Ask for changes on the MR\./);
  assert.match(texts[2]!, /on the ticket to run it again/);
  assert.match(texts[3]!, /or the merge request could not be opened\./);
  assert.match(texts[5]!, /\[merge request\]/);
  assert.match(recoveryOf("stopped by user").join("\n"), /on the thread to run it again/);
});

test("a failed push's recover names the host's test, or the host's hint", () => {
  const plain = recoveryOf("the branch was pushed but the draft change could not be created: refused", { host: "forge" }).join("\n");
  assert.equal(classifyBlock("the branch was pushed but the draft change could not be created: refused"), "push");
  assert.match(plain, /\(sudo abox auth test forge\)/);
  const reason = `the branch was pushed but the draft change could not be created: refused\n\n${HOST_HINT}Run \`sudo abox auth login forge\` again.`;
  const hinted = recoveryOf(reason, { host: "forge" }).join("\n");
  assert.match(hinted, /^Recover: Run `sudo abox auth login forge` again\. Then reply to try again\.$/m);
  assert.equal(renderBlocked(reason, "r-1a2b3c4d", { host: "forge" }), "abox cannot continue: the branch was pushed but the draft change could not be created: refused. An admin can see the steps: `abox history 1a2b3c4d`. Reply once it is fixed.");
  assert.doesNotMatch(hinted, /auth test/);
  assert.equal(hinted.split("auth login forge").length, 2, "the hint is said once");
});

test("the correction prompt names the change in the host's words, its ref and the protected paths", () => {
  const repo = { slug: "acme/api", base: "main", setup: [], test: [], timeout_min: 30 } as unknown as RepoConfig;
  const thread = { number: 0, title: "t", url: "u", author: "a", body: "b", labels: [], comments: [] };
  const prompt = buildCorrectionPrompt({ issue: thread as never, repo, branch: "agent/x", base: "main", pr: "!7", diff: "", feedback: [], slot: 0, builders: 1, words: MR, protected: ["ci/*.yml"] });
  assert.match(prompt, /existing draft merge request in the repository/);
  assert.match(prompt, /merge request !7\./);
  assert.match(prompt, /`\.gitlab-ci\.yml`.*`ci\/\*\.yml`/s);
  assert.doesNotMatch(prompt, /\{\{|pull request|\bPR\b/);
  assert.match(buildCorrectionPrompt({ issue: thread as never, repo, branch: "b", base: "main", pr: 7, diff: "", feedback: [], slot: 0, builders: 1 }), /change #7\./);
});
