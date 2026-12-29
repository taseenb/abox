/**
 * A contradiction end to end, the interpreter scripted (`h.opencode.interpret`; never a model):
 * a lead's round is answered and the build resumes; "use plain text after all" (a `revise` of decision 2) posts the
 * question, the lead hands off for it (`ask: "confirm"`), and the task waits on the confirmation (`agent:waiting`). A
 * plain `yes` writes the change and resumes the task: the next session's first prompt holds the change and the decisions
 * show it, and the run delivers. In review, a second change is held at once and a `no` keeps the log and the review.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import type { Handoff, Question } from "../../contracts/agent-harness@1/types.js";
import { goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, issueComments, labelsOf } from "./e2e-harness.js";

goldens();

const prs = (h: { dir: string }): unknown[] => readJson<unknown[]>(join(h.dir, "prs.json"), []);

const HANDOFF: Handoff = { goal: "Create the feature files.", done: ["part 1"], next: ["part 2"], findings: ["the first session's finding"] };
const HELD: Handoff = { goal: "Create the feature files.", done: ["part 2"], next: ["feature.txt"] };
const QUESTIONS: Question[] = [
  { topic: "File name", question: "Should the feature live in feature.txt?", recommended: "Yes, feature.txt" },
  { topic: "Style", question: "Plain text or Markdown?", recommended: "Plain text", options: ["Plain text", "Markdown"] },
];

test("CONF1: a change to a decision holds the build until a yes; the next session has it; in review a no keeps the log", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 8, leadTurns: [{ file: "part1.txt" }, { file: "part2.txt" }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  // the first lead session asks and hands off once its turn ended; the second hands off when asked to for the change
  const first = (id: string, state: string): boolean => leads()[0] === id && state !== "busy";
  h.opencode.questions = (session) => (first(session.id, session.state) ? QUESTIONS : null);
  h.opencode.handoff = (session, held) => (first(session.id, session.state) ? HANDOFF : held.ask === "confirm" && session.state !== "busy" ? HELD : null);
  connect(h, server);
  mention(h, 1, "/abox");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "waiting" && task().on === "answers", 60);
  mention(h, 1, "/abox 1 yes, 2: b");
  await runUntil(h, () => leads().length === 2 && currentState(h).active !== null, 30);

  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"revise"}],"revise":[{"n":2,"was":"Markdown","now":"Plain text"}]}'];
  mention(h, 1, "use plain text after all", { seed: false });
  await runUntil(h, () => task().state === "waiting" && task().on === "confirm" && currentState(h).active === null, 40);
  assert.match(issueComments(h), /This changes decision 2 \(Style\): Markdown → Plain text\. Reply yes to confirm, or no to keep Markdown\./);
  assert.equal(h.opencode.handoffs?.get(leads()[1]!)?.ask, "confirm", "the lead was asked to hand off for it");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "paused").map((event) => event.reason).join(","), "answers,confirm");
  assert.equal(prs(h).length, 0, "nothing pushed");
  await runUntil(h, () => labelsOf(h, 1).has("agent:waiting"), 30);

  mention(h, 1, "yes", { seed: false });
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0 && task().state === "review", 60);
  const third = String(server.prompts.find((prompt) => prompt.sessionID === leads()[2] && prompt.kind === "start")?.text ?? "");
  assert.match(third, /A person changed decision 2 to Plain text: use plain text after all/);
  assert.match(third, /## Decisions\n[^#]*2\. Style: Plain text\n/, "the decisions show the change");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "triage_started").length, 1, "the resume ran no triage");

  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"revise"}],"revise":[{"n":1,"was":"Yes, feature.txt","now":"feature.md"}]}'];
  mention(h, 1, "put it in feature.md instead", { seed: false });
  await runUntil(h, () => task().state === "waiting" && task().on === "confirm", 30);
  assert.match(issueComments(h), /This changes decision 1 \(File name\): Yes, feature\.txt → feature\.md\./);
  mention(h, 1, "no", { seed: false });
  await runUntil(h, () => task().state === "review" && task().confirm === undefined && labelsOf(h, 1).has("agent:review"), 30);
  assert.equal(currentState(h).active, null, "no run started");
  assert.equal(prs(h).length, 1);
});
