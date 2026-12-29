/**
 * The explorer's lane: a question asked on a thread is kept on its record (`explore`), queued per repository (the
 * oldest first, one running a repository), admitted without a slot, and started as a read-only session of the role
 * `explorer` in the repository's `@explore` tree. It is never a run in flight: the runs' store, their poll, their cost
 * meter and the slots never see it. Its poll, bounds, post and recovery: `explore-run.ts`.
 */
import { join } from "node:path";

import { dailyQuestionWait, spendOn } from "../budgets.js";
import { headroomShort } from "../capacity.js";
import { modelString, type RepoConfig } from "../config.js";
import { buildExplorePrompt, type ExploreCheckout } from "../run/explore-prompt.js";
import { ensureRepository } from "../run/build.js";
import { changesOf, type MemberChange } from "../state-changes.js";
import { joinAsked, MAX_ASKED, MAX_ASKED_BYTES, type ExploreAsked, type ExploreEntry } from "../state-explore.js";
import type { ThreadRecord } from "../state.js";
import { errorMessage, redact } from "../util.js";
import { prepareExplore } from "../workspace-explore.js";
import { exploreTree } from "../workspace-proto.js";
import { restartOwed } from "./admission.js";
import { accessFor, repoFor, secrets } from "./context.js";
import { decisionLinesOf } from "./decisions.js";
import type { Deps } from "./deps.js";
import { endExplorer, exploreCapUSD, explorersOf, type Explorer } from "./explore-run.js";
import { readHandoff } from "./handoffs.js";
import { harnessModels, runtimeFor } from "./harnesses.js";
import { eventsOf, threadContext } from "./items.js";
import { aimOf, post } from "./post.js";
import { taskHarness } from "./runharness.js";
import { ensure, noteActive, recordOf, type ThreadRef } from "./threads.js";

const sameRepo = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();
const queuedAt = (entry: ExploreEntry): number => Date.parse(entry.at);

/**
 * A question for the explorer: queued on the thread's record, or joined to the one queued there (`asked`), or kept for
 * after the one it answers now (`next`). Each message kept gets the 👀. The messages past the cap get none, and the
 * thread one reply for the batch (`tellFull`).
 */
export async function askExplorer(d: Deps, at: ThreadRef & { repo: string }, messages: readonly ExploreAsked[]): Promise<void> {
  const values = secrets(d);
  const masked = messages.map((message) => ({ ...message, text: redact(message.text, values) }));
  const entry = recordOf(d, at)?.explore;
  const held = entry === undefined ? [] : entry.state === "queued" ? entry.asked : (entry.next ?? []);
  const { kept, left } = joinAsked(held, masked);
  const asked = kept.slice(held.length);
  if (asked.length > 0) {
    const record = ensure(d, at);
    if (entry === undefined) record.explore = { state: "queued", repo: at.repo, asked, at: new Date(d.now()).toISOString(), attempts: 0 };
    else if (entry.state === "queued") entry.asked = kept;
    else entry.next = kept;
    noteActive(d, at);
    d.state.save();
  }
  if (left.length > 0) await tellFull(d, at, kept.length, left);
  for (const message of asked) {
    if (message.item === undefined) continue;
    try {
      await eventsOf(d, at.source).ack({ id: message.item });
    } catch (error) {
      if (!d.backoff.noteHostFailure("reaction", error)) d.log({ level: "warn", msg: "could not react to a question", thread: at.thread, error: errorMessage(error) });
    }
  }
  // a queued question is not told so: the 👀 says it was seen
}

/** Messages the cap left out: one reply for the batch, at its newest, and no 👀 on them. */
async function tellFull(d: Deps, at: ThreadRef & { repo: string }, kept: number, left: readonly ExploreAsked[]): Promise<void> {
  const newest = left.at(-1)!;
  const place = { source: at.source, repo: at.repo, thread: at.thread, ...(newest.reply_to !== undefined ? { replyTo: newest.reply_to } : {}) };
  // the count cut, else the bytes': each in its own words
  const held = kept < MAX_ASKED ? `${MAX_ASKED_BYTES / 1024} KiB of question text` : `${MAX_ASKED} questions`;
  const text = `abox holds ${held} here at a time. Ask this again after the answers.`;
  d.log({ level: "info", msg: "questions past the explorer's cap were left out", thread: at.thread, left: left.length });
  await post(d, place, text, { kind: "reply", ...aimOf(place) });
}

/** A question the day's cap holds is told so once, in the day cap's words; the queue answers it when the day turns. */
async function tellCapped(d: Deps, mine: Explorer): Promise<void> {
  if (mine.entry.capped) return;
  const newest = mine.entry.asked.at(-1)!;
  const place = { source: mine.at.source, repo: mine.entry.repo, thread: mine.at.thread, ...(newest.reply_to !== undefined ? { replyTo: newest.reply_to } : {}) };
  const text = dailyQuestionWait(spendOn(d.state.data.spend, d.now()), d.config.limits.max_cost_per_day_usd);
  if ((await post(d, place, text, { kind: "reply", ...aimOf(place) })) !== null) {
    mine.entry.capped = true;
    noteActive(d, mine.at);
    d.state.save();
  }
}

/**
 * What holds a repository's next question now: a restart owed to the harness, the box's headroom, the day's cap (room
 * for one explorer's cost bound) and the source's back-off. Never the slots. Null: it may start.
 */
export function exploreAdmission(d: Deps, source: string): string | null {
  if (restartOwed(d) || d.reload.checkOwed) return "restart-owed";
  const short = d.capacity.headroom ? headroomShort(d.capacity.headroom) : null;
  if (short) return short;
  const cap = d.config.limits.max_cost_per_day_usd;
  if (cap > 0 && !d.modelsUnpriced && spendOn(d.state.data.spend, d.now()) + exploreCapUSD(d) > cap) return "budget";
  if (d.backoff.sourceWaits(source)) return "backoff";
  return null;
}

/** Each repository with none running starts its oldest queued question, when admitted. */
export async function pumpExplorers(d: Deps): Promise<void> {
  const all = explorersOf(d);
  const repos = [...new Set(all.map(({ entry }) => entry.repo.toLowerCase()))];
  for (const repo of repos) {
    const mine = all.filter(({ entry }) => entry.repo.toLowerCase() === repo);
    if (mine.some(({ entry }) => entry.state === "running")) continue;
    const next = mine.filter(({ entry }) => entry.state === "queued").sort((a, b) => queuedAt(a.entry) - queuedAt(b.entry))[0];
    if (next === undefined) continue;
    const held = exploreAdmission(d, next.at.source);
    if (held === "budget") await tellCapped(d, next);
    if (held !== null) continue;
    d.watchdog.mark(`starting the explorer on ${next.at.thread}`);
    await startExplorer(d, next);
  }
}

/**
 * The thread's open change in its repository, in any state of the task: its pushed head. A closed one (`ended`) is not
 * open.
 */
function openChange(record: ThreadRecord, repo: string): MemberChange | undefined {
  return changesOf(record).find((entry) => sameRepo(entry.repo, repo) && entry.change !== undefined && entry.ended === undefined);
}

/**
 * The tree's target, prepared, the newest work first: the task's kept branch in the agents' clone (a paused, waiting or
 * stopped task's work: the helper reads its head, agentd's clone does not hold it); else the open change's pushed head;
 * else the base branch's head (also when the kept branch is gone).
 */
async function prepareTree(d: Deps, repo: RepoConfig, record: ThreadRecord): Promise<{ checkout: ExploreCheckout; ref: string; commit: string }> {
  const git = d.git.forRepo(repo.slug);
  const { repoDir } = accessFor(d, repo.slug);
  await ensureRepository(git, repoDir, repo.slug, d.log);
  await git.fetch(repoDir);
  const commitOf = async (ref: string): Promise<string | null> => {
    const found = await git.tryRun(["rev-parse", "-q", "--verify", `${ref}^{commit}`], { cwd: repoDir });
    return found.code === 0 ? found.stdout.trim() : null;
  };
  const change = openChange(record, repo.slug);
  const head = change ? await commitOf(`refs/remotes/origin/${change.branch}`) : null;
  const ref = change && head !== null ? `refs/remotes/origin/${change.branch}` : `refs/remotes/origin/${repo.base}`;
  const commit = head ?? (await commitOf(ref));
  if (commit === null) throw new Error(`the repository has no branch ${repo.base}`);
  const kept = record.kept?.find((entry) => sameRepo(entry.repo, repo.slug));
  const keptHead = await prepareExplore(d.workspace, { git, repoDir, repo: repo.slug, target: ref, ...(kept ? { kept: kept.branch } : {}) });
  if (kept && keptHead !== null) return { checkout: { kind: "kept", branch: kept.branch, commit: keptHead }, ref: `refs/heads/${kept.branch}`, commit: keptHead };
  const checkout: ExploreCheckout = change && head !== null
    ? { kind: "change", branch: change.branch, commit, ...(change.change ? { url: change.change } : {}) }
    : { kind: "base", branch: repo.base, commit };
  return { checkout, ref, commit };
}

/**
 * Starts the question's session: the tree prepared, a session of the role `explorer` on the task's harness
 * (`taskHarness`), its model the harness's `explorer` (the roles map's, else the default), the prompt sent. A
 * failure ends the question with one reply; a host's back-off leaves it queued.
 */
async function startExplorer(d: Deps, mine: Explorer): Promise<void> {
  const { at, record, entry } = mine;
  const repo = repoFor(d, entry.repo);
  if (repo === undefined) return await endExplorer(d, mine, { outcome: "failed", why: "its repository is not set up on this box" });
  const run = d.store.forThread(at.source, at.thread);
  const harness = taskHarness(d, at, repo);
  const models = harnessModels(d, harness);
  if (models === null) return await endExplorer(d, mine, { outcome: "failed", why: "no model is set up for it" });
  const model = modelString(models.explorer);
  const runtime = runtimeFor(d, harness === "" ? {} : { harness });
  const started = d.now();
  try {
    const { checkout, ref, commit } = await prepareTree(d, repo, record);
    const session = await runtime.create({ role: "explorer", directory: join(d.paths.workspaceRoot, exploreTree(repo.slug)), title: `abox explore ${at.thread}`, model });
    const instance = await runtime.health().then((health) => health.instance, () => undefined);
    const baseline = (await runtime.session({ id: session.id })).turns;
    entry.state = "running";
    entry.attempts += 1;
    entry.run = {
      run_id: d.ledger.newRunID(), harness, session_id: session.id, ...(instance !== undefined ? { instance } : {}),
      started_at: new Date(started).toISOString(), timeout_at: new Date(started + d.tuning.exploreMs).toISOString(),
      baseline, cost_usd: 0, model, target: { ref, commit }, activity_at: new Date(started).toISOString(),
    };
    d.state.save();
    const text = buildExplorePrompt({
      repo, checkout, question: entry.asked.map(({ by, at: when, text: words }) => ({ by, at: when, text: words })),
      issue: await threadContext(d, at),
      task: record.state === "idle" ? null : { state: record.state, phase: run?.phase ?? null, change: openChange(record, repo.slug)?.change ?? null },
      decisions: decisionLinesOf(d, at), handoff: readHandoff(d, at)?.fields ?? null, secrets: secrets(d),
    });
    await runtime.prompt({ id: session.id, text, first: true });
    d.ledger.appendEvent({
      run_id: entry.run.run_id, source: at.source, thread: at.thread, repo: repo.slug, stage: "explore_started",
      model, target: { ref, commit }, ...(harness !== "" ? { harness } : {}), session: session.id,
    });
    d.log({ level: "info", msg: "explorer started", repo: repo.slug, thread: at.thread, run_id: entry.run.run_id, session_id: session.id });
  } catch (error) {
    if (d.backoff.noteHostFailure("explorer start", error) && entry.run === undefined) return;
    await endExplorer(d, mine, { outcome: "failed", why: "it could not start", error: errorMessage(error) });
  }
}

/**
 * A stop on the thread drops its queued question, or interrupts its running explorer and releases its tree. True when
 * it held one.
 */
export async function stopExplorer(d: Deps, at: ThreadRef): Promise<boolean> {
  const record = recordOf(d, at);
  const entry = record?.explore;
  if (record === undefined || entry === undefined) return false;
  if (entry.state === "queued") {
    delete record.explore;
    d.state.save();
    return true;
  }
  await endExplorer(d, { at, record, entry }, { outcome: "stopped" });
  return true;
}
