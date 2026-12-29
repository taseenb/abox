/** The two-phase plan that the phases' end-to-end tests share: its files, the lead's turns, and `planned`, a task whose plan waits for approval. */
import { execFileSync } from "node:child_process";
import { join } from "node:path";

import { type FakeLeadTurn, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, writeJson, addIssue, currentStatus } from "./e2e-harness.js";

export const DIR = "plans/2-add-a-settings-loader";
export const PHASE1 = `${DIR}/phase-1-loader.md`;
export const PHASE2 = `${DIR}/phase-2-tests.md`;
export const PLAN: Record<string, string> = { [PHASE1]: "# The loader\n\n- [ ] read the file\n- [ ] parse it\n", [PHASE2]: "# The tests\n\n- [ ] test it\n" };
export const TICKED1 = "# The loader\n\n- [x] read the file\n- [x] parse it\n";
export const TICKED2 = "# The tests\n\n- [x] test it\n";
export const LEAD: FakeLeadTurn[] = [
  { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: PLAN },
  { file: "feature.txt", content: "the loader\n", files: { [PHASE1]: TICKED1 } },
  { file: "loader.test.txt", content: "the tests\n", files: { [PHASE2]: TICKED2 } },
];

export const prs = (h: { dir: string }): Array<Record<string, any>> => readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
export const git = (h: { origin: string }, ...args: string[]): string => execFileSync("git", ["--git-dir", h.origin, ...args], { encoding: "utf8" });
/** The answers to the source's `go`s, as the ledger keeps them. */
export const goAnswers = (h: Parameters<typeof ledgerEvents>[0]): string[] =>
  ledgerEvents(h).filter((event) => event.stage === "control" && event.verb === "go").map((event) => String(event.why));

/** What each run cost, by the ledger's closing line. */
export const runCosts = (h: Parameters<typeof ledgerEvents>[0], runs: string[]): number[] =>
  runs.map((id) => Number(ledgerEvents(h).filter((event) => event.run_id === id && typeof event.cost_total_usd === "number").at(-1)?.cost_total_usd ?? 0));

export async function planned(t: Parameters<typeof cleanup>[0], keepPlan = true, fake: Parameters<typeof startFakeServer>[1] = {}) {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadTurns: LEAD, ...fake });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "200";
  if (!keepPlan) {
    const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
    config.repos[0].keep_plan = false;
    writeJson(join(h.dir, "config.json"), config);
  }
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  const idle = (): boolean => (currentStatus(h).runs ?? []).length === 0 && currentState(h).active === null;
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.stage === "approval", 60);
  return { h, server, task, idle, head: String(prs(h)[0]!.headRefName) };
}

/** The lead's first prompts, in order. */
export const startsOf = (server: { prompts: Array<Record<string, any>> }): string[] =>
  server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text));

export const LONGER = "# The tests\n\n- [ ] test it\n- [ ] test an empty file\n";
