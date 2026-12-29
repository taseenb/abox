/** The build phase: the lead's session on the issue (its outcome is delivered as a draft change: `deliver.ts`). */
import type { Session } from "../contracts.js";
import { buildBuildPrompt } from "../run/build.js";
import { budgetBlockReason, settleRun } from "../budgets.js";
import { baseModelStrings, type RepoConfig } from "../config.js";
import type { ActiveRun } from "../state.js";
import type { ThreadView } from "../run/prompts.js";
import type { Verdict } from "../run/verdict.js";
import { errorMessage } from "../util.js";
import { models, repoFor, workspaceOfRun } from "./context.js";
import { threadContext, ledgerKeys, wordsOf } from "./items.js";
import type { Deps } from "./deps.js";
import { block } from "./outcome.js";
import { keptOf, RESUMED_NOTE } from "./cancelwords.js";
import { recordOf } from "./threads.js";
import { prepareRun, projectContextOf, projectGone, runTimeoutMs } from "./project-run.js";
import { beginTurn } from "./session.js";
import { decisionsSection } from "./decisions.js";

export async function startBuild(d: Deps, active: ActiveRun, verdict: Verdict, triage: Session | null): Promise<void> {
  const repo = repoFor(d, active.repo);
  if (!repo) {
    await block(d, active, `repository ${active.repo} is no longer configured`);
    return;
  }
  const gone = projectGone(d, active);
  if (gone) {
    await block(d, active, gone);
    return;
  }
  const over = d.costs.budgetHitFor(active);
  if (over) {
    await block(d, active, budgetBlockReason(over, d.config.mentions.prefix));
    return;
  }
  // the run's source in its back-off (or the repo host in its): the build reads its thread there, so it waits
  if (d.backoff.sourceWaits(active.source)) {
    d.backoff.deferLog("build start", active.source, { repo: active.repo, thread: active.thread });
    return;
  }

  try {
    const detail = await threadContext(d, active);
    const workspace = workspaceOfRun(d, active);
    // the run's unit prepared again, every member on the branch at its base; a stopped run's kept work continued, still
    // named by the task until a delivery or a new task
    await prepareRun(d, active);
    const resumed = keptOf(recordOf(d, active)).some((entry) => entry.branch === active.branch);

    active.verdict = verdict;
    await beginTurn(d, active, {
      phase: "building",
      agent: "lead",
      directory: workspace,
      title: `abox build ${active.thread}`,
      model: models(d, active).lead,
      timeoutMs: runTimeoutMs(d, active, repo),
      builders: true,
      rotates: true,
      prompt: () => (resumed ? `${buildPromptOf(d, repo, active, verdict, detail)}\n\n${RESUMED_NOTE}` : buildPromptOf(d, repo, active, verdict, detail)),
      steers: true,
      // Settle triage's cost before the lead takes over; nothing awaits before the state save, so a retry cannot settle
      // the same session twice.
      ready: () => {
        if (triage) settleRun(active, d.costs.measuredCost(active, triage));
      },
      ledger: (session) => ({
        ...ledgerKeys(active),
        stage: "build_started",
        session,
        model: baseModelStrings(models(d, active)).lead,
        branch: active.branch,
        ...(active.builders ? { builders: active.builders } : {}),
      }),
    });
  } catch (error) {
    if (d.backoff.noteHostFailure("build start", error)) {
      d.backoff.deferLog("build start", active.source, { repo: active.repo, thread: active.thread });
      return;
    }
    await block(d, active, `could not start the build: ${errorMessage(error)}`);
  }
}

/**
 * The lead's first prompt: the thread, the verdict, the branch and the run's builders (a start's and a resume's); a
 * project run's names its project, with `repo` the issue's own member.
 */
export function buildPromptOf(d: Deps, repo: RepoConfig, active: ActiveRun, verdict: Verdict, detail: ThreadView): string {
  const project = projectContextOf(d, active);
  return buildBuildPrompt({
    words: wordsOf(d, active.source),
    protected: d.health.host?.protected ?? [],
    issue: detail,
    repo,
    verdict,
    branch: active.branch,
    trigger: active.trigger,
    slot: active.slot ?? 0,
    builders: active.builders ?? 1,
    decisions: decisionsSection(d, active),
    ...(project ? { project } : {}),
  });
}
