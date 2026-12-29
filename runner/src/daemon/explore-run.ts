/**
 * The explorer's poll, bounds, post and recovery. Each tick a running question's session is read: a pending permission
 * request is rejected and ends it, its cost goes to the task's budget and the day's spend (only what grew since the
 * last read), and its idle posts its final text. Its bounds: the time (`exploreMs`), the cost (`exploreCapUSD`) and the
 * stall. A new harness instance or a lost session queues it again once, then fails it. A failure posts one reply and
 * never touches the task.
 */
import { accrueCost, pricedUSD, type RunCost } from "../budgets.js";
import type { Session } from "../contracts.js";
import { contextOf, finalText, HEADLESS_REJECTION, isComplete, WAKE_TEXT } from "../harness/neutral.js";
import { renderAnswer, type RenderContext } from "../run/comments.js";
import { MAX_EXPLORE_ATTEMPTS, type ExploreEntry } from "../state-explore.js";
import type { ThreadRecord } from "../state.js";
import { errorMessage, redact } from "../util.js";
import { releaseExplore } from "../workspace-explore.js";
import { repoFor, secrets } from "./context.js";
import type { Deps } from "./deps.js";
import { runtimeFor } from "./harnesses.js";
import { isNotFound, marksOf, wordsOf } from "./items.js";
import { publicScope } from "./links.js";
import { aimOf, post } from "./post.js";
import { noteActive, refOfKey, type ThreadRef } from "./threads.js";

/** The explorer's cost bound (USD), or the per-run cap when it is lower. */
const EXPLORE_MAX_USD = 0.5;
/** No activity for this long (or the time bound, when lower) ends the answer. */
const EXPLORE_STALL_MS = 5 * 60_000;

/** A thread's question: where it is asked, its record and its entry. */
export interface Explorer {
  at: ThreadRef;
  record: ThreadRecord;
  entry: ExploreEntry;
}

export const exploreCapUSD = (d: Pick<Deps, "config">): number => {
  const run = d.config.limits.max_cost_per_run_usd;
  return run > 0 ? Math.min(EXPLORE_MAX_USD, run) : EXPLORE_MAX_USD;
};

/** Every thread's question, queued or running. */
export function explorersOf(d: Deps): Explorer[] {
  return Object.entries(d.state.data.threads).flatMap(([key, record]) =>
    record.explore === undefined ? [] : [{ at: refOfKey(key), record, entry: record.explore }]);
}

/** How a question ended. `why` goes on the thread; `error`, a raw text (a provider's, git's), to the box's log only. */
type ExploreEnd = { outcome: "answered"; text: string } | { outcome: "failed"; why: string; error?: string } | { outcome: "stopped" };

const runtimeOf = (d: Deps, harness: string) => runtimeFor(d, harness === "" ? {} : { harness });

const usd = (value: number): string => `$${value.toFixed(2)}`;

/** The answer's comment: the answer (masked, public, cut); `post` adds the footer with its own cost. */
async function answerBody(d: Deps, mine: Explorer, text: string): Promise<string> {
  const marks = marksOf(d, mine.at.source);
  const ctx: RenderContext = {
    prefix: d.config.mentions.prefix, words: wordsOf(d, mine.at.source), ...(marks ? { marks } : {}),
    scope: await publicScope(d, mine.entry.repo, mine.record.project),
  };
  return renderAnswer(text, ctx);
}

/** Posts what the end says: the answer (once, by its marker), or the failure. False: the host is in its back-off. */
async function postEnd(d: Deps, mine: Explorer, end: ExploreEnd): Promise<boolean> {
  const newest = mine.entry.asked.at(-1)!;
  const place = { source: mine.at.source, repo: mine.entry.repo, thread: mine.at.thread, ...(newest.reply_to !== undefined ? { replyTo: newest.reply_to } : {}) };
  if (end.outcome === "stopped") return true;
  if (end.outcome === "failed") {
    const log = end.error !== undefined ? " (the box's log has the details)" : "";
    await post(d, place, `abox could not answer this: ${end.why}${log}. Ask again, or narrow the question.`, { kind: "reply", ...aimOf(place) });
    return true;
  }
  const run = mine.entry.run!;
  const marker = `<!-- abox-answer:${run.run_id} -->`;
  try {
    await post(d, place, await answerBody(d, mine, end.text), {
      kind: "answer", run: { run_id: run.run_id, cost_usd: run.cost_usd, own: true }, ...aimOf(place), once: marker, raise: true,
    });
    return true;
  } catch (error) {
    // the host waits: the next poll finds the session still done and posts it then (`once` keeps it one)
    if (d.backoff.noteHostFailure("explorer answer", error)) return false;
    // another failure: the entry kept (its session holds the answer) for one more try at the next poll
    const again = !retriedOf(d).has(run.run_id);
    retriedOf(d).add(run.run_id);
    d.log({ level: "warn", msg: again ? "could not post the explorer's answer; tried again at the next poll" : "could not post the explorer's answer", thread: mine.at.thread, error: errorMessage(error) });
    return !again;
  }
}

/** The answers whose post failed once (by run id): one more try each, in this process. */
const retried = new WeakMap<object, Set<string>>();
const retriedOf = (d: Deps): Set<string> => {
  let set = retried.get(d.state);
  if (set === undefined) retried.set(d.state, (set = new Set()));
  return set;
};

/**
 * Ends the question: a running session interrupted (unless it answered), the post, the tree released, the ledger's
 * `explore_finished` (never the text), and the entry cleared, or the messages asked meanwhile queued next.
 */
export async function endExplorer(d: Deps, mine: Explorer, end: ExploreEnd): Promise<void> {
  const { at, record, entry } = mine;
  const run = entry.run;
  if (run !== undefined && end.outcome !== "answered") {
    await runtimeOf(d, run.harness).interrupt({ id: run.session_id }).catch(() => undefined);
  }
  if (!(await postEnd(d, mine, end))) return;
  noteActive(d, at);
  if (repoFor(d, entry.repo) !== undefined) {
    try {
      await releaseExplore(d.workspace, entry.repo);
    } catch (error) {
      d.log({ level: "warn", msg: "could not remove the explorer's tree", repo: entry.repo, error: errorMessage(error) });
    }
  }
  if (run !== undefined) {
    d.ledger.appendEvent({
      run_id: run.run_id, source: at.source, thread: at.thread, repo: entry.repo, stage: "explore_finished",
      outcome: end.outcome, model: run.model, cost_usd: run.cost_usd, ms: Math.max(0, d.now() - Date.parse(run.started_at)), target: run.target,
    });
  }
  d.log({ level: end.outcome === "failed" ? "warn" : "info", msg: `explorer ${end.outcome}`, repo: entry.repo, thread: at.thread, ...(run ? { run_id: run.run_id } : {}), ...(end.outcome === "failed" ? { why: end.why, ...(end.error !== undefined ? { error: redact(end.error, secrets(d)) } : {}) } : {}) });
  const next = end.outcome === "stopped" ? [] : (entry.next ?? []);
  if (next.length > 0) record.explore = { state: "queued", repo: entry.repo, asked: next, at: new Date(d.now()).toISOString(), attempts: 0 };
  else delete record.explore;
  d.state.save();
}

/** A new harness instance or a lost session: queued again (it keeps its place) once, then failed. */
async function requeueOrFail(d: Deps, mine: Explorer, why: string): Promise<void> {
  const { entry } = mine;
  if (entry.attempts >= MAX_EXPLORE_ATTEMPTS) return await endExplorer(d, mine, { outcome: "failed", why });
  const run = entry.run!;
  await runtimeOf(d, run.harness).interrupt({ id: run.session_id }).catch(() => undefined);
  d.ledger.appendEvent({
    run_id: run.run_id, source: mine.at.source, thread: mine.at.thread, repo: entry.repo, stage: "explore_finished",
    outcome: "requeued", model: run.model, cost_usd: run.cost_usd, ms: Math.max(0, d.now() - Date.parse(run.started_at)), target: run.target,
  });
  d.log({ level: "warn", msg: "explorer queued again", repo: entry.repo, thread: mine.at.thread, why });
  entry.state = "queued";
  delete entry.run;
  d.state.save();
}

/** The session's cost read: what grew since the last read goes to the task's budget and the day's spend. */
async function measure(d: Deps, mine: Explorer, session: Session): Promise<void> {
  const run = mine.entry.run!;
  let live: RunCost | null = null;
  try {
    live = await runtimeOf(d, run.harness).cost({ root: run.session_id });
  } catch {
    live = null;
  }
  const now = d.now();
  const book = { cost_usd: run.cost_usd };
  const added = accrueCost(d.state.data.spend, book, live ? pricedUSD(live) : session.cost, now);
  run.cost_usd = book.cost_usd;
  if (added > 0) {
    if (mine.record.budget) mine.record.budget.spent_usd += added;
    else mine.record.cost_usd = (mine.record.cost_usd ?? 0) + added;
  }
  const acted = Math.max(session.updated, ...Object.values(live?.activity ?? {}).filter((ms): ms is number => typeof ms === "number"));
  const last = Date.parse(run.activity_at ?? run.started_at);
  // what grew is activity now; else the session's own last act
  if (added > 0) run.activity_at = new Date(now).toISOString();
  else if (acted > last) run.activity_at = new Date(Math.min(now, acted)).toISOString();
  d.state.save();
}

async function pollExplorer(d: Deps, mine: Explorer): Promise<void> {
  const run = mine.entry.run!;
  const runtime = runtimeOf(d, run.harness);
  if (run.instance !== undefined) {
    const instance = await runtime.health().then((health) => health.instance, () => undefined);
    if (instance !== undefined && instance !== run.instance) return await requeueOrFail(d, mine, "the agent harness restarted");
  }
  let session: Session;
  try {
    session = await runtime.session({ id: run.session_id });
  } catch (error) {
    if (isNotFound(error)) return await requeueOrFail(d, mine, "its session was lost");
    d.log({ level: "warn", msg: "could not read the explorer's session", thread: mine.at.thread, error: errorMessage(error) });
    return;
  }
  try {
    const pending = (await runtime.permissions({ id: run.session_id })).permissions;
    if (pending.length > 0) {
      await runtime.permissions({ id: run.session_id, reject: HEADLESS_REJECTION }).catch(() => undefined);
      return await endExplorer(d, mine, { outcome: "failed", why: "it asked for a permission, and abox runs headless" });
    }
  } catch (error) {
    d.log({ level: "warn", msg: "could not inspect the explorer's permissions", thread: mine.at.thread, error: errorMessage(error) });
  }
  await measure(d, mine, session);
  if (isComplete(session, run.baseline)) {
    let text: string;
    try {
      text = finalText(await contextOf(runtime, run.session_id));
    } catch (error) {
      return await endExplorer(d, mine, { outcome: "failed", why: "its answer could not be read", error: errorMessage(error) });
    }
    if (text === "") return await endExplorer(d, mine, session.error ? { outcome: "failed", why: "the model failed", error: session.error } : { outcome: "failed", why: "it gave no answer" });
    return await endExplorer(d, mine, { outcome: "answered", text });
  }
  const now = d.now();
  if (now >= Date.parse(run.timeout_at)) {
    return await endExplorer(d, mine, { outcome: "failed", why: `it took longer than ${Math.max(1, Math.round(d.tuning.exploreMs / 60_000))} minutes` });
  }
  const cap = exploreCapUSD(d);
  if (run.cost_usd >= cap) return await endExplorer(d, mine, { outcome: "failed", why: `it reached its cost bound of ${usd(cap)}` });
  const stall = Math.min(EXPLORE_STALL_MS, d.tuning.exploreMs);
  if (now - Date.parse(run.activity_at ?? run.started_at) >= stall) return await endExplorer(d, mine, { outcome: "failed", why: "it stopped making progress" });
}

/** Each running question's session, read once (the loop's tick, and beside a one-slot run's step). */
export async function pollExplorers(d: Deps): Promise<void> {
  for (const mine of explorersOf(d).filter(({ entry }) => entry.state === "running")) {
    d.watchdog.mark(`polling the explorer on ${mine.at.thread}`);
    // a stop or an earlier end in this pass may have cleared it
    if (mine.record.explore !== mine.entry) continue;
    await pollExplorer(d, mine);
  }
}

/**
 * At agentd's start: a running question whose session the harness still has keeps polling (one wake after a new
 * instance, as the runs get); a lost one is queued again once. A repository's tree with none running is removed.
 */
export async function recoverExplorers(d: Deps): Promise<void> {
  for (const mine of explorersOf(d).filter(({ entry }) => entry.state === "running")) {
    const run = mine.entry.run!;
    const runtime = runtimeOf(d, run.harness);
    try {
      await runtime.session({ id: run.session_id });
    } catch (error) {
      if (isNotFound(error)) {
        await requeueOrFail(d, mine, "its session was lost");
        continue;
      }
    }
    const instance = await runtime.health().then((health) => health.instance, () => undefined);
    if (instance === undefined || run.instance === undefined || instance === run.instance) continue;
    try {
      await runtime.prompt({ id: run.session_id, text: WAKE_TEXT, first: false, wake: true });
      run.instance = instance;
      d.state.save();
    } catch {
      await requeueOrFail(d, mine, "the agent harness restarted");
    }
  }
  const all = explorersOf(d);
  const running = new Set(all.filter(({ entry }) => entry.state === "running").map(({ entry }) => entry.repo.toLowerCase()));
  const idle = new Map(all.filter(({ entry }) => !running.has(entry.repo.toLowerCase())).map(({ entry }) => [entry.repo.toLowerCase(), entry.repo]));
  for (const repo of idle.values()) {
    if (repoFor(d, repo) === undefined) continue;
    try {
      await releaseExplore(d.workspace, repo);
    } catch (error) {
      d.log({ level: "warn", msg: "could not remove the explorer's tree", repo, error: errorMessage(error) });
    }
  }
}
