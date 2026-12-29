import { sessionUsage } from "../harness/neutral.js";
import type { Session } from "../contracts.js";
import { branchFor } from "../run/branch.js";
import { baseModelStrings, type RepoConfig } from "../config.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import { QUESTIONS_HEADING, QUESTIONS_REASON } from "../run/blockclass.js";
import { renderStarted, WITHHELD } from "../run/comments.js";
import { post } from "./post.js";
import { buildPrompt, promptOverrideHint, type ThreadView } from "../run/prompts.js";
import { parseVerdict, postableQuestions, type Verdict } from "../run/verdict.js";
import { errorMessage, redact } from "../util.js";
import { startBuild } from "./build.js";
import { models, workspaceOfRun, endRun, secrets } from "./context.js";
import { publicScope } from "./links.js";
import { threadContext, ledgerKeys, wordsOf } from "./items.js";
import { startEvent } from "../task.js";
import { noteClaim, noteRepoStarted, recordOf, restOf, setState, type ThreadRef } from "./threads.js";
import type { Deps } from "./deps.js";
import { block, releaseClaim } from "./outcome.js";
import { prepareRun, preparedAgentsMd, projectContextOf, verdictProjectOf } from "./project-run.js";
import { claimKeys, claimOf, threadUnitOf } from "./thread-unit.js";
import { unitLedgerKeys, unitOfRun } from "../units.js";
import { othersOf, schedule } from "./schedule.js";
import { beginTurn } from "./session.js";
import { startedOn } from "./harnesses.js";
import { noteTaskHarness } from "./runharness.js";
import { enterWaiting } from "./waiting.js";
import { memberOutOfReachText, runOutOfReach } from "./reach.js";
import { keptOf, RESUMED_NOTE } from "./cancelwords.js";
import { decisionLinesOf, roundsLeft } from "./decisions.js";
import { triageRound } from "./triage-round.js";
import { askExplorer } from "./explore.js";
import { planningDir, startPlan } from "./plan.js";

/** The thread a run starts on: its source's canonical thread, branch-safe form, number, title and link (`context`). */
export interface ThreadStart extends ThreadRef {
  thread_short: string;
  number?: number;
  title: string;
  /** The thread's link (the ledger's `thread_url`). */
  url?: string;
}

/**
 * `started`: the prompt was admitted. `retry`: nothing was started or lost (a rate limit, a failed workspace on a
 * re-triage), so the request stays pending. `blocked`: the run began and was blocked with a comment, which settles the
 * request.
 */
export async function startTriage(
  d: Deps,
  repo: RepoConfig,
  start: ThreadStart,
  options: {
    reTriage?: boolean;
    /** A retry's start: the task's start comment was posted at its first start. */
    retry?: boolean;
    rounds?: number;
    trigger?: RunTrigger;
    /** A paused task's resume: no triage, the build's first session opened from its handoff. */
    resume?: (active: ActiveRun) => Promise<void>;
  } = {},
): Promise<"started" | "retry" | "blocked"> {
  const reTriage = options.reTriage === true;
  const rounds = Math.max(1, options.rounds ?? 1);
  const runID = d.ledger.newRunID();
  const thread: ThreadRef & { repo: string } = { source: start.source, thread: start.thread, repo: repo.slug };
  // the thread's unit (its record's, else for a new task the configuration's): a nested unit's branch names the
  // issue's own member's folder, a flat one's none
  const claimed = claimOf(d, thread, threadUnitOf(d, start, repo.slug));
  const nested = claimed.unit.layout === "nested";
  // a retry of a stopped run continues its kept work on its branch (the build's prepare takes it); a claim forgot it
  const resumed = keptOf(recordOf(d, thread));
  const branch = resumed[0]?.branch ?? branchFor(start.thread_short, start.title, claimed.folder);
  const now = d.now();
  const keys = claimKeys(claimed);
  const claim = (): void => noteClaim(d, { ...thread, ...keys }, rounds, branch);
  // where a start that does not begin leaves the thread: a re-triage's questions, else the state it was in
  const rest = reTriage ? "waiting" : restOf(d, thread);
  // the thread's state before this claim: a blocked one's members are read past the access cache
  const before = recordOf(d, thread)?.state;

  // a re-triage takes the questions away at once; a claim takes nothing (a retry's block stays until its run is admitted)
  await setState(d, thread, reTriage ? "answer" : options.resume ? "resume" : startEvent(before ?? "idle", "claim"), "working", { from: reTriage ? "waiting" : null, run_id: runID });
  // the run's source in its back-off (or the repo host in its): the start waits
  if (d.backoff.sourceWaits(start.source)) {
    await setState(d, thread, "release", rest, { from: "working", undo: true, run_id: runID });
    return "retry";
  }

  const active: ActiveRun = {
    run_id: runID,
    source: start.source,
    thread: start.thread,
    repo: repo.slug,
    ...(start.number !== undefined ? { number: start.number } : {}),
    title: start.title,
    phase: "triaging",
    session_id: "pending",
    ...startedOn(d, options.trigger),
    branch,
    base: repo.base,
    change: null,
    started_at: new Date(now).toISOString(),
    timeout_at: new Date(now + d.tuning.triageTimeoutMs).toISOString(),
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: rounds,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    prompt_queued: false,
    slot: d.store.freeSlot(unitOfRun(d.config, { repo: repo.slug, ...keys })) ?? 0,
    ...keys,
    ...(options.trigger ? { trigger: options.trigger } : {}),
    left: { state: rest },
  };

  noteRepoStarted(d, repo.slug);
  // A re-triage counts its round only once the prompt is admitted, so a failed start leaves the trusted answer pending.
  if (!reTriage) claim();
  d.store.save(active);
  noteTaskHarness(d, active);

  d.log({
    level: "info",
    msg: reTriage ? "claiming thread for re-triage" : "claiming thread",
    run_id: runID,
    repo: repo.slug,
    thread: start.thread,
    branch,
    triage_rounds: rounds,
  });

  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "run_started",
    title: start.title,
    branch,
    base: repo.base,
    ...unitLedgerKeys(d.config, active),
    ...(active.harness ? { harness: active.harness } : {}),
    ...(start.url ? { thread_url: start.url } : {}),
    triage_rounds: rounds,
    re_triage: reTriage,
    ...(options.trigger
      ? {
          trigger: {
            ...(options.trigger.kind ? { kind: options.trigger.kind } : {}),
            ...(options.trigger.via ? { via: options.trigger.via } : {}),
            ...(options.trigger.ref !== undefined ? { ref: options.trigger.ref } : {}),
            ...(options.trigger.location !== undefined ? { location: options.trigger.location } : {}),
            author: options.trigger.author,
            ...(options.trigger.override ? { override: options.trigger.override } : {}),
          },
        }
      : {}),
  });

  let admitted = false;
  try {
    // a project's member the box cannot reach: the task does not start (one line, not git's words per member)
    const out = nested ? await runOutOfReach(d, active, before) : null;
    if (out !== null) {
      await block(d, active, memberOutOfReachText(out));
      return "blocked";
    }
    const workspace = workspaceOfRun(d, active);
    const prepared = await prepareRun(d, active);
    if (options.resume) {
      admitted = true;
      await options.resume(active);
      return "started";
    }
    const agentsMd = async (): Promise<string | null> => await preparedAgentsMd(d, prepared);
    d.log({ level: "info", msg: "workspace prepared", repo: repo.slug, thread: start.thread });
    const detail: ThreadView = await threadContext(d, active);
    const logged = (msg: string, session: string): void =>
      d.log({ level: "info", msg, session_id: session, repo: repo.slug, thread: start.thread, triage_rounds: rounds });
    await beginTurn(d, active, {
      phase: "triaging",
      agent: "triage",
      directory: workspace,
      title: `abox triage ${start.thread}`,
      model: models(d, active).triage,
      timeoutMs: d.tuning.triageTimeoutMs,
      builders: false,
      // a re-triage reads the steers queued while the task waited; a claim's leaves them to its build
      steers: reTriage,
      prompt: async () => {
        const text = buildPrompt(detail, repo, await agentsMd(), active.trigger, {
          words: wordsOf(d, active.source),
          protected: d.health.host?.protected ?? [],
          decisions: decisionLinesOf(d, active),
          maxRounds: d.config.limits.max_question_rounds,
          plans: planningDir(d, active) !== null,
        }, projectContextOf(d, active));
        return keptOf(recordOf(d, thread)).length > 0 ? `${text}\n\n${RESUMED_NOTE}` : text;
      },
      created: (session) => logged("triage session created", session.id),
      queued: () => {
        admitted = true;
        claim();
      },
      saved: async () => logged("triage prompt queued", active.session_id),
      ledger: (session) => ({
        ...ledgerKeys(active),
        stage: "triage_started",
        session,
        model: baseModelStrings(models(d, active)).triage,
        triage_rounds: rounds,
        re_triage: reTriage,
      }),
    });
    // the start comment, once per task's start: a re-triage, a retry and a resume post none
    if (!reTriage && options.retry !== true && options.resume === undefined) {
      await post(d, active, renderStarted(recordOf(d, active)?.plan !== undefined, active.source, active.thread), { kind: "started", run: active });
    }
    return "started";
  } catch (error) {
    if (admitted) {
      await block(d, active, `could not start triage: ${errorMessage(error)}`);
      return "blocked";
    }
    if (reTriage) {
      // The round was not counted: the questions show again and the next discovery pass retries.
      await releaseClaim(d, active, redact(`could not start re-triage: ${errorMessage(error)}`, secrets(d)), { state: "waiting" });
      return "retry";
    }
    if (d.backoff.noteHostFailure("triage start", error)) {
      await releaseClaim(d, active, `triage deferred by ${d.backoff.backoffName(start.source)}`, { state: rest, undo: true });
      return "retry";
    }
    await block(d, active, `could not start triage: ${errorMessage(error)}`);
    return "blocked";
  }
}

export async function finishTriage(d: Deps, active: ActiveRun, info: Session, text: string): Promise<void> {
  const usage = sessionUsage(info);
  const rounds = Math.max(1, active.triage_rounds ?? 1);

  let verdict: Verdict;
  try {
    verdict = parseVerdict(text, verdictProjectOf(d, active));
  } catch (error) {
    await block(d, active, `triage output was not a valid verdict: ${errorMessage(error)}${promptOverrideHint("triage")}`);
    return;
  }

  if (!verdict.actionable && verdict.question) {
    await finishQuestion(d, active, verdict, usage, info);
    return;
  }

  // A build start put off (a rate limit) ends this turn again on a later step: the verdict, kept on the run, says it
  // was written.
  if (!active.verdict) {
    d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "triage_verdict",
      actionable: verdict.actionable,
      ...(verdict.type !== undefined ? { type: verdict.type } : {}),
      confidence: verdict.confidence,
      risk: verdict.risk,
      plan: verdict.plan,
      areas: verdict.areas ?? [],
      triage_rounds: rounds,
      cost_usd: usage.costUSD,
      tokens: { input: usage.input, output: usage.output },
    });
    active.verdict = verdict;
    d.state.save();
  }

  // a task that plans first: an actionable verdict, or one with questions (the planner asks them), plans
  if (planningDir(d, active) !== null && (verdict.actionable || verdict.questions.length > 0)) {
    await startPlan(d, active, verdict, info);
    return;
  }
  if (!verdict.actionable) {
    // a reason alone (no question would unblock it) is a block as any other (its ledger event is `block`'s)
    if (verdict.questions.length === 0) return await block(d, active, `triage found no code change to make: ${verdict.reason}`);
    // the task asked its rounds (`limits.max_question_rounds`, triage and the lead together): blocked, with the
    // questions listed
    if (roundsLeft(d, active) === 0) {
      // The questions are the model's text and the blocked comment is public.
      const { shown, withheld } = postableQuestions(verdict.questions, await publicScope(d, active.repo, active.project, active.members));
      const questions = [...shown.map((question) => `- ${question}`), ...(withheld ? ["", WITHHELD] : [])].join("\n");
      d.ledger.appendEvent({
        ...ledgerKeys(active),
        stage: "run_finished",
        verdict: "needs-info-exhausted",
        triage_rounds: rounds,
        cost_usd: usage.costUSD,
        tokens: { input: usage.input, output: usage.output },
        ...d.costs.ledgerCost(active, info),
      });
      const max = d.config.limits.max_question_rounds;
      const why = max === 0
        ? "triage had questions, and this box asks none (limits.max_question_rounds is 0); no further automatic triage will run."
        : `${QUESTIONS_REASON} ${max} rounds; no further automatic triage will run.`;
      await block(d, active, why + (questions ? `\n\n${QUESTIONS_HEADING}\n${questions}` : ""));
      return;
    }
    await triageRound(d, active, verdict.questions, rounds, info);
    return;
  }

  active.areas = verdict.areas ?? [];
  d.state.save();
  if (othersOf(d, active).length > 0) {
    const decision = await schedule(d, active);
    if (!d.store.get(active.run_id)) return;
    if (decision.decision === "wait") {
      await enterWaiting(d, active, decision, { triage: info });
      return;
    }
  }
  await startBuild(d, active, verdict, info);
}

/**
 * A request that only asks a question: the triage run ends (its slot freed), the task is done, and the asking message
 * goes to the explorer (`explore.ts`), whose answer is the thread's reply.
 */
export async function finishQuestion(
  d: Deps,
  active: ActiveRun,
  verdict: Verdict,
  usage: ReturnType<typeof sessionUsage>,
  info: Session,
): Promise<void> {
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "triage_verdict",
    actionable: false,
    question: true,
    confidence: verdict.confidence,
    risk: verdict.risk,
    triage_rounds: Math.max(1, active.triage_rounds ?? 1),
    cost_usd: usage.costUSD,
    tokens: { input: usage.input, output: usage.output },
  });
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "run_finished",
    verdict: "question",
    cost_usd: usage.costUSD,
    tokens: { input: usage.input, output: usage.output },
    ...d.costs.ledgerCost(active, info),
  });
  await setState(d, active, "done", "done", { from: "working", run_id: active.run_id });
  d.log({ level: "info", msg: "triage handed a question to the explorer", repo: active.repo, thread: active.thread, run_id: active.run_id });
  const trigger = active.trigger;
  const admin = trigger === undefined || trigger.kind === "admin";
  await endRun(d, active);
  // the trigger got its 👀 at the claim: no item, so none again
  await askExplorer(d, { source: active.source, thread: active.thread, repo: active.repo }, [{
    by: admin ? "admin" : trigger.author, at: active.started_at, text: admin ? active.title : trigger.message,
    ...(trigger?.reply_to !== undefined ? { reply_to: trigger.reply_to } : {}),
    ...(trigger?.ref !== undefined ? { ref: trigger.ref } : {}), ...(trigger?.location !== undefined ? { location: trigger.location } : {}),
  }]);
}
