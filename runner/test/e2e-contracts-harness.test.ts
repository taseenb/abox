// e2e:contracts-harness: runs choose their harness, on the contracts' fakes alone (e2e-contracts-rig.ts) with a
// second agent-harness@1 fake installed beside the default (ABOX_HARNESSES). `harness=` names one by its id or alias,
// else the repository's `harness` decides, else the default; every role of the run uses that harness and its models.
// A harness that is not installed, or that has no model, is refused on the thread: nothing starts. `model=` is asked
// of the chosen harness.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { UNUSABLE_MODEL } from "../../contracts/agent-harness@1/fake.ts";
import type { FakeEventsSeed } from "../../contracts/trigger@1/fake.ts";
import type { FakeRepoHostSeed } from "../../contracts/repo-host@1/fake.ts";
import { agentdBuilt, contractsRig, currentState, MODEL, REPO, runUntil, type ContractsRig } from "./e2e-contracts-rig.js";

agentdBuilt();

const THREAD = "acme/api!9";
const OTHER = { id: "other", alias: "oth", model: "other/model" };

function events(text: string): FakeEventsSeed {
  return {
    name: "forge",
    login: "forge-bot",
    items: [
      {
        id: "note-h",
        source: "forge",
        thread: THREAD,
        thread_short: "api-nine",
        kind: "command",
        text,
        person: { id: "u-alice", name: "alice" },
        reply_to: THREAD,
        repo: REPO,
        at: new Date().toISOString(),
      },
    ],
    threads: {
      [THREAD]: { title: "Add a feature", body: "Create feature.txt.", url: "https://forge.example.invalid/t/9", author: "alice", labels: [], comments: [], open: true },
    },
  };
}

const HOST: FakeRepoHostSeed = { repos: [{ slug: REPO, default_branch: "main", can_push: true, private: false, files: {} }] };

/** The sessions a harness fake made: each one's role and model. */
const made = (fake: ContractsRig["harness"]): string[] =>
  fake.calls.filter((c) => c.op === "create").map((c) => `${String(c.arg.role)} ${String(c.arg.model)}`);
const replies = (rig: ContractsRig): string => rig.events.replies.filter((r) => r.thread === THREAD).map((r) => r.text).join("\n---\n");

test("harness= (the alias) starts the run on that harness: triage and the lead use its models, the default makes nothing", async (t) => {
  const rig = await contractsRig(t, { events: events("harness=oth Create feature.txt containing the word implemented."), host: HOST, others: [OTHER] });
  await runUntil(rig, () => currentState(rig).active === null && rig.host.heldChanges.size > 0, 14);

  const other = rig.others.other!;
  assert.equal(rig.host.heldChanges.size, 1, replies(rig));
  assert.deepEqual(made(rig.harness), [], "the default made no session");
  const sessions = made(other);
  assert.ok(sessions.includes(`triage ${OTHER.model}`) && sessions.includes(`lead ${OTHER.model}`), sessions.join(", "));
  assert.ok(sessions.every((s) => s.endsWith(` ${OTHER.model}`)), sessions.join(", "));
  // its models were asked of its own server at the admission, the default's never named them
  assert.ok(other.calls.some((c) => c.op === "models" && JSON.stringify(c.arg).includes(OTHER.model)));
  assert.ok(!rig.harness.calls.some((c) => c.op === "models" && JSON.stringify(c.arg).includes(OTHER.model)));
  // the ledger's run_started says it (abox history, the web's Runs)
  const started = readFileSync(join(rig.state, "runs.jsonl"), "utf8").split("\n").filter((l) => l.includes('"run_started"')).map((l) => JSON.parse(l));
  assert.deepEqual(started.map((l) => l.harness), [OTHER.id]);
});

test("the repository's harness when the task names none; the task's word wins over it", async (t) => {
  const rig = await contractsRig(t, { events: events("Create feature.txt."), host: HOST, repo: { harness: OTHER.id }, others: [OTHER] });
  await runUntil(rig, () => made(rig.others.other!).length > 0, 6);
  assert.deepEqual(made(rig.others.other!), [`triage ${OTHER.model}`]);
  assert.deepEqual(made(rig.harness), []);
  assert.equal(currentState(rig).active?.harness, OTHER.id, "the run records its harness");

  const named = await contractsRig(t, { events: events("harness=fake Create feature.txt."), host: HOST, repo: { harness: OTHER.id }, others: [OTHER] });
  await runUntil(named, () => made(named.harness).length > 0, 6);
  assert.deepEqual(made(named.harness), [`triage ${MODEL}`], "harness= names the default by its id");
  assert.deepEqual(made(named.others.other!), []);
});

test("refused on the thread, nothing started: a harness not installed, one with no model, a malformed harness=", async (t) => {
  const cases: Array<[string, Parameters<typeof contractsRig>[1]["others"], RegExp]> = [
    ["harness=nope Create it.", [OTHER], /The harness `nope` is not installed on this box, so nothing was started\. `abox ext list`/],
    ["harness=oth Create it.", [{ id: OTHER.id, alias: OTHER.alias }], /No model is configured for the harness `other`, so nothing was started\..*`sudo abox model set --harness other default PROVIDER\/MODEL`/s],
    ["harness=Oth! Create it.", [OTHER], /`harness=` takes a harness's id or its alias.*Nothing was started/],
    ["harness=oth harness=fake Create it.", [OTHER], /Give `harness=` once\./],
  ];
  for (const [text, others, reply] of cases) {
    const rig = await contractsRig(t, { events: events(text), host: HOST, others });
    await runUntil(rig, () => rig.events.replies.length > 0, 4);
    assert.match(replies(rig), reply, text);
    assert.deepEqual([...made(rig.harness), ...Object.values(rig.others).flatMap(made)], [], `${text}: nothing started`);
    assert.equal(currentState(rig).active, null, text);
  }
});

test("the repository's harness not installed is refused with its fix; model= is asked of the chosen harness", async (t) => {
  const gone = await contractsRig(t, { events: events("Create it."), host: HOST, repo: { harness: "gone" }, others: [OTHER] });
  await runUntil(gone, () => gone.events.replies.length > 0, 4);
  assert.match(replies(gone), /The harness `gone` is not installed on this box.*`sudo abox ext add gone`.*for the repository/s);
  assert.deepEqual(made(gone.harness), []);

  const rig = await contractsRig(t, { events: events(`harness=oth model=${UNUSABLE_MODEL} Create it.`), host: HOST, others: [OTHER] });
  await runUntil(rig, () => rig.events.replies.length > 0, 4);
  assert.match(replies(rig), /The model override `fake\/unusable` cannot be used/);
  assert.ok(rig.others.other!.calls.some((c) => c.op === "models" && JSON.stringify(c.arg).includes(UNUSABLE_MODEL)), "asked of the chosen harness");
  assert.ok(!rig.harness.calls.some((c) => c.op === "models" && JSON.stringify(c.arg).includes(UNUSABLE_MODEL)), "never of the default");
  assert.deepEqual([...made(rig.harness), ...made(rig.others.other!)], []);
});

const item = (id: string, author: string, text: string) => ({
  id, source: "forge", thread: THREAD, thread_short: "api-nine", kind: "command" as const, text,
  person: { id: `u-${author}`, name: author }, reply_to: THREAD, repo: REPO, at: new Date().toISOString(),
});

test("no owners: any trusted author starts work on another harness, by its word or the repository's", async (t) => {
  const named = await contractsRig(t, { events: { ...events(""), items: [item("n1", "bob", "harness=oth Create it.")] }, host: HOST, others: [OTHER] });
  await runUntil(named, () => made(named.others.other!).length > 0, 6);
  assert.doesNotMatch(replies(named), /subscription|owner/);

  const repo = await contractsRig(t, { events: { ...events(""), items: [item("n3", "bob", "Create it.")] }, host: HOST, repo: { harness: "other" }, others: [OTHER] });
  await runUntil(repo, () => made(repo.others.other!).length > 0, 6);
  assert.doesNotMatch(replies(repo), /subscription|owner/);
});

