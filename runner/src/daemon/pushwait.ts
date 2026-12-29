/**
 * A person approves a security-sensitive change before its push, as a code host may run a changed CI file as soon as
 * its branch is there. A run whose change passed its tests and its scan ends kept (`holdForPush`), its commits in
 * agentd's repository (`run/held.ts`), and the task waits on `push`. A listed person's `PREFIX go`, or the box's,
 * pushes exactly those commits (`approvePush`): a run with no session, no slot and no tests again, whose one step is
 * the delivery (`poll.ts`, `deliver.ts`). A message changes the work instead (`changeHeld`): the task resumes from the
 * kept branch with those words, and the new change is checked and held again. A push that fails after the approval puts
 * the wait back (`pushAgain`), so the same change can be pushed once its cause is fixed. No model's answer approves.
 */
import { ledgerGuarded, ledgerHighRisk, ledgerPaths } from "../budgets.js";
import type { RepoConfig } from "../config.js";
import type { Session } from "../contracts.js";
import { withoutOptions } from "../grammar.js";
import type { ResolvedThread } from "../route.js";
import { blockHead, classifyBlock, recoveryOf } from "../run/blockclass.js";
import { postable } from "../run/comments.js";
import type { HeldMember } from "../run/held.js";
import { agreedText, approvedPushText, canPushAgain, olderText, pushCause, pushFailedText, pushWaitRefusal, renderHeld, whichChange } from "../run/held-text.js";
import type { DeliveryResult } from "../run/verify.js";
import type { ActiveRun, DeliveryRecord, RunTrigger, ThreadRecord } from "../state.js";
import { changeId, type HeldRun, type PendingPush } from "../state-push.js";
import type { TaskState } from "../task.js";
import { unitLedgerKeys } from "../units.js";
import { errorMessage, redact, truncate } from "../util.js";
import { admission } from "./admission.js";
import { carrySpend } from "./budgetwait.js";
import { cancelTask } from "./cancel.js";
import { mentioned } from "./cancelwords.js";
import { commandReply } from "./command-reply.js";
import { endRun, maskedLine, models, repoFor, secrets } from "./context.js";
import type { VerbOutcome } from "./control-pause.js";
import { resumeOn } from "./control-pause.js";
import type { ControlVerb } from "./control.js";
import { queueFromMention, triggerFor } from "./control-start.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import type { Deps } from "./deps.js";
import { endKept } from "./endkept.js";
import { rotationOf } from "./handoffpoint.js";
import { storeHandoff } from "./handoffs.js";
import { type Incoming, ledgerKeys, MAX_TRIGGER_MESSAGE, saidBefore, threadContext } from "./items.js";
import { renderContext } from "./links.js";
import { settle } from "./mentions.js";
import { noneHandoff } from "./pause.js";
import { post, STALE } from "./post.js";
import { runTimeoutMs } from "./project-run.js";
import { correctWithSteers } from "./steerqueue.js";
import { noteActive, recordOf, setState, threadsWhere, type ThreadRef } from "./threads.js";

type Held = Extract<DeliveryResult, { status: "held" }>;

/** The change the task waits to push, in `state` (a queued turn's: the state it left); a confirmation and a budget go first. */
export function waitingPush(record: ThreadRecord | undefined, state: TaskState): PendingPush | undefined {
  if (state !== "waiting" || record?.confirm?.held === true || record?.budget?.hit !== undefined) return undefined;
  return record?.push;
}

/** Each member's security-sensitive files as one list; when a member is not the task's own repository, each names its own. */
function guardedPaths(members: ReadonlyArray<{ repo: string; guarded: readonly string[] }>, home: string): string[] {
  const named = members.some((member) => member.repo !== home);
  return members.flatMap((member) => member.guarded.map((path) => (named ? `${member.repo}: ${path}` : path)));
}

/** The record's security-sensitive files (every member's), and who approved the push. */
export function guardedOf(active: ActiveRun, result: Exclude<DeliveryResult, { status: "held" | "stopped" | "blocked" }>): Pick<DeliveryRecord, "guarded" | "guarded_more" | "approved_by"> {
  const paths = result.status !== "delivered" ? [] : result.members ? guardedPaths(result.members, active.repo) : result.guarded;
  return { ...ledgerGuarded(paths), ...(paths.length > 0 && active.push ? { approved_by: active.push.approved_by } : {}) };
}

/** The same facts on a delivery's ledger line. */
export function guardedLine(record: DeliveryRecord): Record<string, unknown> {
  const { guarded, guarded_more, approved_by } = record;
  return { ...(guarded ? { guarded } : {}), ...(guarded_more ? { guarded_more } : {}), ...(approved_by ? { approved_by } : {}) };
}

/** Why the box's credential cannot push these files, as the code host says it; undefined: it can, or it does not tell. */
async function cannotPush(d: Deps, members: readonly HeldMember[]): Promise<string | undefined> {
  for (const { repo, guarded } of members) {
    if (guarded.length === 0) continue;
    try {
      const { paths } = await d.host.access({ slug: repo, paths: guarded.slice(0, 50) });
      if (paths?.ok === false) return truncate(redact(paths.why ?? "The box's credential cannot push these files.", secrets(d)), 400);
    } catch (error) {
      // a host that does not answer this has nothing to add: the push itself tells
      d.log({ level: "info", msg: "could not ask whether the box can push the change's files", repo, error: errorMessage(error) });
    }
  }
  return undefined;
}

function heldRunOf(active: ActiveRun): HeldRun {
  const { run_id, repo, number, title, harness, models_unpriced, branch, base, change, change_number, change_url, correction, project, members, unit, opened, trigger, review, review_limit } = active;
  const run = { run_id, repo, number, title, harness, models_unpriced, branch, base, change, change_number, change_url, correction, project, members, unit, opened, trigger, review, review_limit };
  return JSON.parse(JSON.stringify(run)) as HeldRun;
}

/** The run ended with its change held: its work and its commits kept, the task waiting, the question on the thread. */
export async function holdForPush(d: Deps, active: ActiveRun, info: Session, result: Held, summary: string): Promise<void> {
  const record = recordOf(d, active);
  if (!d.store.get(active.run_id) || record === undefined) return;
  const note = await cannotPush(d, result.members);
  const context = await renderContext(d, active);
  // a stop said meanwhile ends the run (`endIfStopped`): there is nothing to ask
  if (d.store.get(active.run_id)?.stop_requested) return;
  const started = Date.parse(active.started_at);
  // an approved change held again (the host now guards more files) keeps the facts of the run that made it
  const facts = active.push ?? {
    summary: redact(summary, secrets(d)),
    cost: d.costs.runCostOf(active, info),
    duration_ms: Number.isFinite(started) ? d.now() - started : 0,
    models: models(d, active),
    run: heldRunOf(active),
  };
  const { cost, duration_ms, models: used, run } = facts;
  record.push = { at: new Date(d.now()).toISOString(), members: result.members, ...(note !== undefined ? { note } : {}), summary: facts.summary, cost, duration_ms, models: used, run };
  const body = renderHeld({
    repo: active.repo,
    members: result.members.filter((member) => member.guarded.length > 0),
    shown: result.shown, summary: facts.summary, tested: result.validation.length > 0, existing: active.change !== null, prefix: d.config.mentions.prefix,
    ...(result.pushed ? { pushed: result.pushed } : {}),
    ...(note !== undefined ? { note } : {}),
  }, context);
  record.push.question = { run_id: active.run_id, text: redact(body, secrets(d)) };
  if (active.push === undefined) keepHandoff(d, active, facts.summary);
  carrySpend(d, active);
  d.log({ level: "info", msg: "a security-sensitive change waits for a person's approval before its push", ...ledgerKeys(active), files: guardedPaths(result.members, active.repo) });
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
  await endKept(d, active, "push", async () => {
    if (await stoppedMeanwhile(d, active)) return;
    // words said before the question change the work first; the question then waits (`stale.ts`), for a stop of that turn
    await correctWithSteers(d, active);
    await askForPush(d, active);
    noteActive(d, active);
  }, {
    ...ledgerGuarded(guardedPaths(result.members, active.repo)),
    ...ledgerHighRisk(result.highRisk),
    ...ledgerPaths(result.paths),
    ...(result.diff ? { diff: result.diff } : {}),
  });
}

/** A stop said while the run ended: the task ends, as a stop of a waiting one. */
async function stoppedMeanwhile(d: Deps, active: ActiveRun): Promise<boolean> {
  if (active.stop_requested !== true || recordOf(d, active)?.state !== "waiting") return false;
  await cancelTask(d, active, "waiting", recordOf(d, active)?.stopped_by);
  return true;
}

/** Posts the question that is not on the thread yet. The wait counts from here: an approval said before it saw nothing. */
async function askForPush(d: Deps, at: ThreadRef & { repo?: string }): Promise<void> {
  const push = recordOf(d, at)?.push;
  if (push?.question === undefined) return;
  const { run_id, text } = push.question;
  const posted = await post(d, at, text, { kind: "approval", run: { run_id }, once: `<!-- abox-approval:${run_id} -->`, stale: "push", failed: "could not ask for the approval of a push" });
  if (posted === null || posted === STALE) return;
  delete push.question;
  push.at = new Date(d.now()).toISOString();
  d.state.save();
}

/** The questions that a failed post or a restart kept off their threads: asked again at the loop's cadence until posted. */
export async function askOwedPushes(d: Deps): Promise<void> {
  for (const at of threadsWhere(d, (record) => record.on === "push" && record.push?.question !== undefined)) {
    if (!d.backoff.sourceWaits(at.source)) await askForPush(d, at);
  }
}

/** What the next session reads, if a person asks for a change: the lead ended its work, so abox writes the handoff. */
function keepHandoff(d: Deps, active: ActiveRun, summary: string): void {
  const n = rotationOf(active)?.n ?? recordOf(d, active)?.sessions ?? 1;
  const fields = {
    ...noneHandoff(d, active),
    done: [`The work was finished and its tests passed. Its summary: ${truncate(summary, 2_000)}`],
    next: ["A person asked for a change before abox pushes this work. Make it in the kept work.", "End with your summary of the whole change, not only of this part."],
  };
  storeHandoff(d, active, { session: n, at: new Date(d.now()).toISOString(), run: active.run_id, reason: "push", fields }, secrets(d));
  const record = recordOf(d, active);
  if (record) record.handoff = n;
}

/** A person's approval: their id (or `admin`), the name the texts show, and how the ledger names the approval. */
interface PushApproval {
  by: string;
  name: string;
  trigger: Record<string, unknown>;
}

const PUSHING = "abox is pushing the approved change.";

/** The held change's push started; or why not. */
async function approvePush(d: Deps, at: ThreadRef, held: PendingPush, approval: PushApproval): Promise<VerbOutcome> {
  const refused = (why: string): VerbOutcome => ({ answer: "refused", why });
  if (d.store.forThread(at.source, at.thread)) return refused("abox is working on this task now, so there is nothing to approve.");
  const repo = repoFor(d, held.run.repo);
  if (!repo?.enabled) return refused(`${held.run.repo} is not enabled on this box, so abox cannot push the change.`);
  const now = d.now();
  const run_id = d.ledger.newRunID();
  const active: ActiveRun = {
    ...held.run,
    run_id,
    source: at.source,
    thread: at.thread,
    phase: "delivering",
    session_id: "pending",
    prompt_queued: true,
    started_at: new Date(now).toISOString(),
    timeout_at: new Date(now + runTimeoutMs(d, held.run, repo)).toISOString(),
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 0,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    push: { ...held, approved_by: approval.name },
  };
  d.store.save(active);
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "run_started",
    title: active.title,
    branch: active.branch,
    base: active.base,
    ...unitLedgerKeys(d.config, active),
    ...(active.harness ? { harness: active.harness } : {}),
    ...(active.change !== null ? { change: active.change } : {}),
    correction: active.correction,
    approves: held.run.run_id,
    trigger: approval.trigger,
  });
  d.log({ level: "info", msg: "a person approved the push of a security-sensitive change", ...ledgerKeys(active), by: approval.by, held: held.run.run_id });
  await setState(d, active, "go", "working", { from: "waiting", run_id });
  d.state.save();
  await commandReply(d, active, approvedPushText(mentioned(approval.by) ? undefined : approval.name), approval.by, active);
  return { answer: "accepted", why: PUSHING };
}

/** `go` from the box (`cli`, `web`) on a task that waits for its push. */
export async function approvePushFromBox(d: Deps, at: ThreadRef, held: PendingPush, via: "cli" | "web", change?: string): Promise<VerbOutcome | null> {
  const id = changeId(held);
  if (change !== id) return { answer: "refused", why: whichChange(`${at.source}:${at.thread}`, id, change !== undefined) };
  if (d.backoff.sourceWaits(at.source)) return null;
  try {
    if (!(await threadContext(d, at)).open) return { answer: "refused", why: `${at.thread} is closed, so abox does not push its change.` };
  } catch (error) {
    if (d.backoff.noteHostFailure("approve", error)) return null;
    return { answer: "refused", why: `The thread could not be read: ${maskedLine(d, error)}` };
  }
  return approvePush(d, at, held, { by: "admin", name: "an admin", trigger: { kind: "admin", via, author: "" } });
}

/** A source's command on a task that waits for its push; null: a verb that goes on as anywhere (a stop). */
export async function pushVerb(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, verb: ControlVerb | "help", held: PendingPush): Promise<Step | null> {
  switch (verb) {
    case "go": {
      const { person, ref } = incoming.comment;
      // an approval is for the change its person saw: one written before the question is for an earlier change, or none
      const asked = held.question === undefined;
      if (!asked) await askForPush(d, thread);
      if (!asked || saidBefore(incoming, held.at)) return refuseOn(d, incoming, thread, olderText(d.config.mentions.prefix));
      const out = await approvePush(d, thread, held, { by: person.id, name: person.name, trigger: { ...(ref !== undefined ? { ref } : {}), author: person.name } });
      return out.answer === "refused" ? refuseOn(d, incoming, thread, out.why) : done(await settle(d, incoming), out.why);
    }
    case "answer":
    case "start":
    case "steer":
      return changeHeld(d, repo, incoming, thread);
    case "pause":
    case "resume":
    case "retry":
      return refuseOn(d, incoming, thread, pushWaitRefusal(d.config.mentions.prefix));
    default:
      return null;
  }
}

/** Words that only agree: they ask for no change, and only the literal verb approves. */
const AGREES = /^(?:yes|y|ok|okay|approved?|i approve(?: (?:it|this))?|lgtm|go|go ahead|looks good(?: to me)?|ship it|push it|👍|\+1)[\s.!]*$/iu;

/** A person's words on the held change: the task resumes from its kept work with them; a busy slot queues it. */
async function changeHeld(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
  if (withoutOptions(incoming.message).trim() === "") return refuseOn(d, incoming, thread, pushWaitRefusal(d.config.mentions.prefix));
  if (AGREES.test(withoutOptions(incoming.message).trim())) return refuseOn(d, incoming, thread, agreedText(d.config.mentions.prefix));
  const wait = admission(d, thread.repo, thread);
  if (wait !== null) {
    if (incoming.fromQueue) return { result: "done", answer: "queued", why: "", held: true };
    return queueFromMention(d, incoming, thread, { position: d.state.data.mentions.pending.length + 1, reason: wait });
  }
  const trigger: RunTrigger = { ...triggerFor(incoming, thread), message: truncate(withoutOptions(incoming.message), MAX_TRIGGER_MESSAGE) };
  const out = await resumeOn(d, repo, thread, "waiting", { person: incoming.comment.person.id, text: incoming.message, trigger, held: true });
  if (out === "retry") return AGAIN;
  if (out.answer === "refused") return refuseOn(d, incoming, thread, out.why);
  // the new run makes another change: this one is never pushed
  delete recordOf(d, thread)?.push;
  d.state.save();
  return done(await settle(d, incoming), "abox changes the work before it pushes it.");
}

/** An approved push that failed: the run ends blocked, and the task waits for the same change's push again. */
export async function pushAgain(d: Deps, active: ActiveRun, reason: string): Promise<void> {
  if (!d.store.get(active.run_id)) return;
  const clean = redact(reason, secrets(d));
  const context = await renderContext(d, active);
  if (d.store.get(active.run_id)?.stop_requested) return;
  const first = pushCause(blockHead(clean).text);
  d.log({ level: "error", msg: "an approved push failed: the change waits again", ...ledgerKeys(active), reason: clean });
  const why = postable(first, context, "its reason is on the box", { inline: true, prepare: (text) => truncate(text, 400) });
  const push = recordOf(d, active)?.push;
  if (push) push.question = { run_id: active.run_id, text: pushFailedText(why, d.config.mentions.prefix, canPushAgain(clean)) };
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
  d.ledger.appendEvent({
    ...ledgerKeys(active), stage: "blocked", phase: active.phase, reason: blockHead(clean).text, class: classifyBlock(clean), recover: recoveryOf(clean, context).join("\n"), cost_total_usd: 0,
  });
  await endRun(d, active);
  d.state.save();
  if (await stoppedMeanwhile(d, active)) return;
  await correctWithSteers(d, active);
  await askForPush(d, active);
}

/** The session an approved push has none of, as the delivery reads one. */
export function noSession(active: ActiveRun): Session {
  return {
    id: active.session_id, parent: null, role: "lead", directory: "", title: active.title, state: "idle", turns: 0, error: null, agent: "lead", model: null, variant: null,
    cost: 0, tokens: { input: 0, output: 0 }, outcome: "succeeded", created: 0, updated: 0, busy: null, idle: 0, context: null,
  } as unknown as Session;
}
