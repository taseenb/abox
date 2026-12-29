// e2e:source: an outside event source, the file inbox `abox ext init --provides trigger@1` writes (its golden,
// cli/internal/cmds/extcmd/testdata/golden/init-provides-trigger-1/, run as it is), found beside GitHub's (trigger@1 is
// multi). A listed person's signal for the box's repository becomes a run on it through GitHub's repo host (the fake gh) and its
// replies land in the inbox's outbox; an item for a repository the box does not have gets the refusal, once, and is
// settled. One agentd run.
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess, spawn } from "node:child_process";
import { cpSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  cleanup,
  connect,
  currentState,
  currentStatus,
  deliveredPrs,
  goldens,
  harness,
  ledgerEvents,
  repoRoot,
  runUntil,
  startFakeServer,
  stopAll,
  waitFor,
  writeProviders,
} from "./e2e-harness.js";

goldens();

const GOLDEN = join(repoRoot, "cli", "internal", "cmds", "extcmd", "testdata", "golden", "init-provides-trigger-1");

const outbox = (data: string): Array<Record<string, any>> =>
  existsSync(join(data, "outbox.jsonl"))
    ? readFileSync(join(data, "outbox.jsonl"), "utf8").split("\n").filter(Boolean).map((line) => JSON.parse(line) as Record<string, any>)
    : [];

test("SRC1: an inbox item runs on the box's repository through GitHub's repo host, its replies in the outbox; one for another repository is refused", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs)); // before the harness's folder goes
  cleanup(t, h, server);
  connect(h, server);

  // the inbox's folder (its name the source's login) and its socket beside ws.sock (macOS: 104 bytes a socket path)
  const data = join(h.dir, "inbox");
  const socket = join(h.dir, "in.sock");
  mkdirSync(join(data, "inbox"), { recursive: true });
  const item = (name: string, fields: Record<string, unknown>): void =>
    writeFileSync(join(data, "inbox", name), JSON.stringify({ person: "alice", ...fields }));
  item("0001.json", { id: "1", repo: "o/r", thread: "readme", body: "Create feature.txt containing the word implemented." });
  item("0002.json", { id: "2", repo: "x/unconfigured", thread: "elsewhere", body: "Fix the other one" });
  // the tree as ext init writes it: the golden and the copies of the registry's files its service imports, which a
  // golden does not hold: contracts/lib/listen.ts and serve.ts, and trigger@1's types.ts
  const tree = join(h.dir, "ext");
  cpSync(GOLDEN, tree, { recursive: true });
  for (const rel of ["lib/listen.ts", "lib/serve.ts", "lib/host-error.ts", "trigger@1/types.ts"]) cpSync(join(repoRoot, "contracts", rel), join(tree, "contracts", rel));
  // the box's Node runs it as it is: no tsx loader, nothing of the host's abox
  const source = spawn(process.execPath, [join(tree, "services", "source.ts"), socket, data], { env: { PATH: process.env.PATH ?? "", HOME: h.dir }, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(source);
  let said = "";
  source.stdout?.on("data", (chunk: Buffer) => (said += chunk.toString("utf8")));
  source.stderr?.on("data", (chunk: Buffer) => (said += chunk.toString("utf8")));
  await waitFor(() => said.includes("listening "), 10_000);
  writeProviders(h.svc, {
    "trigger-1": { github: h.github.events, inbox: socket },
    "repo-host-1": { github: h.github.repoHost },
  });

  await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 14);

  assert.equal(deliveredPrs(h), 1, said);
  const started = ledgerEvents(h).filter((event) => event.stage === "run_started");
  assert.deepEqual(started.map((event) => [event.source, event.thread, event.repo]), [["inbox", "readme", "o/r"]]);
  const prs = JSON.parse(readFileSync(join(h.dir, "prs.json"), "utf8")) as Array<{ headRefName?: string; head?: string }>;
  assert.match(String(prs[0]?.headRefName ?? prs[0]?.head ?? ""), /^agent\/readme-/, JSON.stringify(prs));

  // the outbox: the refusal, once, on its item's thread; the run's statuses, its start comment and its
  // result, which names the change
  const lines = outbox(data);
  const run = started[0]?.run_id;
  assert.deepEqual(lines.map((line) => [line.kind, line.thread, line.kind === "reply" ? line.reply_to : line.state, line.from, line.run_id]), [
    ["reply", "elsewhere", "elsewhere", undefined, undefined],
    ["status", "readme", "working", undefined, run],
    ["reply", "readme", "readme", undefined, run],
    ["reply", "readme", "readme", undefined, run],
    ["status", "readme", "review", "working", run],
  ], JSON.stringify(lines));
  // the start comment, then nothing until the result: no status edited
  assert.match(String(lines[2]?.text), /^Working on it\. Follow it: `abox tasks 'readme'` or `abox web --open \/tasks\/\S+%3Areadme`\n\n<sub>abox · started · /);
  assert.equal(lines[0]?.text,
    "`x/unconfigured` is not one of this box's repositories; an admin adds it with `sudo abox repos add x/unconfigured`\n\n<sub>abox · refused</sub>");
  assert.match(String(lines[3]?.text), /^Draft PR \[#101\]\(https:\/\/github\.com\/o\/r\/pull\/101\) is ready for review\.\n/);
  // not the repo host's source: its action line names the pull request alone, not GitHub's `/abox`
  assert.match(String(lines[3]?.text), new RegExp(`\\nAsk for changes on the PR\\.\\n\\n<sub>abox · delivered · PR #101 · [^<]* · run ${String(run).slice(-8)}</sub>\\n\\n<!-- abox-delivery:${run} -->$`));
  const state = currentState(h);
  assert.ok(state.mentions.processed["inbox:1"] && state.mentions.processed["inbox:2"], JSON.stringify(state.mentions.processed));
  assert.deepEqual(currentStatus(h).sources?.inbox, { state: "ok", login: "inbox" });
});
