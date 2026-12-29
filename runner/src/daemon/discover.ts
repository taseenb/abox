/** Discovery: closed threads and new work items from each event source, round-robin after the last repository. */
import type { RepoConfig } from "../config.js";
import type { Verb } from "../grammar.js";
import { isHostError, type TriggerSource, type ItemsPage } from "../contracts.js";
import { errorMessage } from "../util.js";
import { admit, targetOf } from "./admit.js";
import { hostSource } from "./bound.js";
import { incomingOf, type Incoming, eventsOf, OPEN_CHUNK } from "./items.js";
import { dropThread, followedThreads, lastRepo, recordOf, setState, threadKey, type ThreadRef } from "./threads.js";
import { followOf } from "./engaged.js";
import { engagedIn, noteClosed } from "./closed.js";
import { takeMessage } from "./inbox.js";
import { hintNewThread } from "./hint.js";
import { editedSeen } from "./edited.js";
import { dueRepos, noteAsked } from "./polling.js";
import type { Deps } from "./deps.js";
import { cursorOf, sinceOf, storeCursor } from "./cursor.js";
import { reconcileTerminalPulls } from "./finish.js";
import { waitsForMembers } from "./finish-project.js";
import { noteRefused, refusedText } from "./refused.js";
import { markDone, type Owed, pruneProcessedMentions, refuseDisabled, refuseMention, refuseOwed, refuseUnconfigured, refuseUnknownProject, refuseUnlinked, seen } from "./mentions.js";
import { handleMention, startPending } from "./control-source.js";

export async function discover(d: Deps): Promise<void> {
  // no event source bound: nothing to discover (the runs in flight go on; `bound.ts`)
  const bound = d.bound();
  if (bound.sources.length === 0) return;
  if (d.backoff.rateLimitActive()) {
    d.backoff.discoveryDeferred();
    return;
  }
  const repos = orderedRepos(d);

  // Reconcile terminal PRs and closed issues before any mention, so merged work is never resurrected by a later
  // comment.
  for (const repo of repos) {
    d.watchdog.mark(`discovering in ${repo.slug}`);
    if (!(await prepare(d, repo, bound.sources, hostSource(bound)))) continue;
    if (d.backoff.rateLimitActive()) return;
    // the ended changes first (it reads only the changes updated since its mark): a merged one's task is `done`
    await reconcileTerminalPulls(d, repo);
    if (d.backoff.rateLimitActive()) return;
    await pruneClosedThreads(d, repo);
    if (d.backoff.rateLimitActive()) return;
  }

  // The queue first (older requests), then new comments, which may steer, queue or stop a run it started.
  await startPending(d);
  if (!d.backoff.rateLimitActive()) await discoverMentions(d, repos);
  d.backoff.hostAnswered();
}

/**
 * `repo`'s channel made ready in each available source; false when the repo host's own source refuses it (left alone
 * this pass). Another source's refusal leaves the repository to the others.
 */
async function prepare(d: Deps, repo: RepoConfig, sources: string[], host: string | null): Promise<boolean> {
  for (const name of sources) {
    if (d.backoff.sourceWaits(name) || refusedText(d, repo.slug, name) !== null) continue;
    try {
      await eventsOf(d, name).prepare({ repo: repo.slug });
    } catch (error) {
      // a refusal for a while is logged once by the host; one for good (a permission missing) is named here once
      if (isHostError(error) && error.kind === "refused") {
        if (!noteRefused(d, repo.slug, error) && d.discovery.refusedOnce.first(`${name}\n${repo.slug}\n${error.message}`)) {
          d.log({
            level: "warn",
            msg: "the repository's labels were refused; it is left alone until the refusal is fixed",
            repo: repo.slug,
            ...(name !== host ? { source: name } : {}),
            error: errorMessage(error),
            ...(error.hint !== undefined ? { hint: error.hint } : {}),
          });
        }
        if (name !== host) continue;
        return false;
      }
      if (d.backoff.noteHostFailure("source prepare", error)) continue;
      d.log({
        level: "warn",
        msg: "could not ensure labels",
        repo: repo.slug,
        ...(name !== host ? { source: name } : {}),
        error: errorMessage(error),
      });
    }
  }
  return true;
}

// An item is recorded as processed (settled) only after its action took effect, and the source is told so only once
// the pass is over: what is not settled it gives again (its cursor holds), so a crash or a rate limit re-delivers
// rather than loses, and an id seen twice is dropped.

/** The margin: an edited item written this little before the source's read point is read as new. */
export const EDIT_MARGIN_MS = 10 * 60_000;

/**
 * When the core had read the source `name` to: its last acknowledgement, else a skip's kept `since`; NaN before its
 * first pass (nothing held).
 */
function readTo(d: Deps, name: string): number {
  const kept = d.state.data.sources?.[name];
  return Date.parse((kept?.cursor !== undefined ? kept.at : kept?.since) ?? "");
}

/**
 * Each bound source's pass, in provider-id order, skipping those in back-off and those a pump reads (pump.ts), each
 * asked for the repositories due (polling.ts; `all`: the discovery's cadence, every one). Whether a source was asked.
 */
export async function discoverMentions(d: Deps, repos: RepoConfig[], all = true): Promise<boolean> {
  let asked = false;
  // nothing is read during the repo host's back-off (the loop calls this beside a run's step too)
  for (const name of d.bound().sources) {
    if (d.backoff.rateLimitActive()) return asked;
    if (d.discovery.pumped.has(name)) continue;
    const due = dueRepos(d, name, repos, all);
    if (due === null) continue;
    if (d.backoff.rateLimitActive(name)) {
      d.backoff.sourceDeferred(name);
      continue;
    }
    d.watchdog.mark(`reading source ${name}`);
    const source = eventsOf(d, name);
    const page = await readItems(d, due, source, 0);
    asked = true;
    noteAsked(d, name, due.map((repo) => repo.slug), page);
    if (page !== null) await sourcePass(d, source, page);
  }
  return asked;
}

/** A source's items from the core's cursor, `wait` seconds at most for one to come; null when the read failed (logged). */
export async function readItems(d: Deps, repos: RepoConfig[], source: TriggerSource, wait: number): Promise<ItemsPage | null> {
  const name = source.name;
  const kept = cursorOf(d.state.data, name);
  // no cursor since a skip: the source starts from the skip's time, not from this ask
  const since = kept === undefined ? sinceOf(d.state.data, name) : undefined;
  const [follow, ...more] = followOf(d, name);
  // a repository this source refuses for a while is not asked (the repo host's refusals are out of `repos` already)
  const asked = { repos: repos.filter((repo) => refusedText(d, repo.slug, name) === null).map((repo) => repo.slug), prefix: d.config.mentions.prefix };
  try {
    const page = await source.items({
      ...(kept !== undefined ? { after: kept } : {}),
      ...(since !== undefined ? { since } : {}),
      wait,
      ...asked,
      // the engaged threads and their changes, whose plain messages the core wants
      ...(follow !== undefined ? { follow } : {}),
    });
    // past the first MAX_FOLLOW, the rest in asks of their own from the same cursor: their plain messages only
    // (`follow_only`: no command or new thread read again), the page's cursor kept; none with no cursor (from now)
    if (kept === undefined || more.length === 0) return page;
    const messages: ItemsPage["items"] = [];
    for (const chunk of more) {
      const part = await source.items({ after: kept, wait: 0, ...asked, follow: chunk, follow_only: true });
      messages.push(...part.items.filter((item) => item.kind === "message"));
    }
    return { ...page, items: [...page.items, ...messages] };
  } catch (error) {
    if (d.backoff.noteHostFailure("mention discovery", error)) return null;
    d.log({ level: "error", msg: "could not read the work items", source: name, error: errorMessage(error) });
    return null;
  }
}

/**
 * One pass over a page of a source's items: malformed settled, unlisted people's and unconfigured repositories' refused
 * (`refuseOwed`: after the first loop, newest first, none on a closed thread), listed people's routed oldest first;
 * then acknowledged with the unsettled to give again (a pass cut by a back-off acknowledges nothing and keeps its
 * cursor).
 */
export async function sourcePass(d: Deps, source: TriggerSource, page: ItemsPage): Promise<void> {
  const name = source.name;
  d.steer.steerBatch = [];
  const owed: Owed[] = [];
  const owe = (item: Owed["item"], refuse: Owed["refuse"]): void => {
    owed.push({ item, n: owed.length, refuse });
  };
  const work: Array<{ repo: RepoConfig; incoming: Incoming }> = [];
  const taken = new Set<string>();
  // an item's source is its provider's id, never the item's own word
  const items = page.items.map((item) => ({ ...item, source: name }));
  // the page's command threads: a new thread with its command in the same page gets no hint
  const commanded = new Set(items.filter((item) => item.kind === "command").map((item) => threadKey(item)));
  const before = readTo(d, name) - EDIT_MARGIN_MS;
  for (const item of items) {
    // the same id twice (the source gives again what was not acknowledged) is acted on once
    if (taken.has(item.id)) continue;
    taken.add(item.id);
    // one read already: not read again; an edit of it is said on a thread the core follows (edited.ts)
    if (seen(d, item)) {
      await editedSeen(d, item);
      continue;
    }
    // an edit of a message written before the source was read to: its settled id was pruned, or a skip dropped it
    // unread. An old command never acts again: settled, not read. One written since is read as new.
    if (item.edited === true && Date.parse(item.at) < before) {
      markDone(d, { item });
      d.log({ level: "info", msg: "an edit of an older message was not read", source: name, item: item.id });
      continue;
    }
    // a new thread with no command: a listed person's gets the hint (hint.ts); not settled when its reply failed
    if (item.kind === "opened") {
      if (commanded.has(threadKey(item))) markDone(d, { item });
      else await hintNewThread(d, item);
      continue;
    }
    // a plain message on an engaged thread: a listed person's waits in its inbox (inbox.ts)
    if (item.kind !== "command") {
      await takeMessage(d, item);
      continue;
    }
    // the target: its repository, its project's home, its channel's binding, else none (admit.ts)
    const target = targetOf(d.config, item);
    if (target === null || "project" in target) {
      // no repository: the box's people list applies, then the thread is told how it gets one
      if (admit(d.config, item) !== "route") owe(item, (budget) => refuseMention(d, item, budget));
      else if (target === null) owe(item, (budget) => refuseUnlinked(d, item, budget));
      else owe(item, (budget) => refuseUnknownProject(d, item, target.project, budget));
      continue;
    }
    const incoming = incomingOf({ ...item, repo: target.repo }) as Incoming;
    // a repository this source refuses for a while (one without repositories gives its items all the same): given again
    if (refusedText(d, incoming.comment.repo, name) !== null) continue;
    // the people gate: the list that applies to the item's repository
    if (admit(d.config, incoming.item) !== "route") {
      owe(incoming.item, (budget) => refuseMention(d, incoming.item, budget));
      continue;
    }
    const listed = d.config.repos.find((entry) => entry.slug === incoming.item.repo);
    const repo = listed?.enabled ? listed : undefined;
    if (!repo) {
      // a listed but disabled repository is told so, not that it is not the box's
      owe(incoming.item, (budget) => (listed ? refuseDisabled(d, incoming, budget) : refuseUnconfigured(d, incoming, budget)));
      continue;
    }
    work.push({ repo, incoming });
  }
  // the refusals: none on a closed thread, the rest newest first within the pass's budget
  await refuseOwed(d, owed);

  let limited = false;
  // the commands still to handle, by thread: `post`'s check reads the later ones (stale.ts)
  const held = new Map<string, Array<Verb | null>>();
  for (const { incoming } of work) held.set(threadKey(incoming.item), [...(held.get(threadKey(incoming.item)) ?? []), incoming.reserved]);
  d.discovery.held = held;
  for (const { repo, incoming } of work) {
    held.get(threadKey(incoming.item))?.shift();
    // not settled: given again (not acknowledged below)
    if (refusedText(d, repo.slug, name) !== null) continue;
    try {
      // a verb goes at once: the thread's plain messages are read after it, against the state it left; an `/abox TEXT`
      // on an engaged task has its own interpreter call, behind the batch said before it (`interpret.ts`)
      await handleMention(d, repo, incoming);
    } catch (error) {
      // a refusal for good (no retry_after: a permission missing) is named once, not on every pass that gives it again
      const forGood = isHostError(error) && error.kind === "refused" && !noteRefused(d, repo.slug, error) ? error : null;
      if (forGood !== null && !d.discovery.refusedOnce.first(`mention\n${repo.slug}\n${forGood.message}`)) continue;
      if (!d.backoff.noteHostFailure("mention handling", error)) {
        d.log({
          level: "warn",
          msg: "could not handle a mention; it will be retried",
          repo: repo.slug,
          comment: incoming.comment.ref,
          error: errorMessage(error),
          ...(forGood?.hint !== undefined ? { hint: forGood.hint } : {}),
        });
      }
    }
    if (d.backoff.sourceWaits(name)) {
      limited = true;
      break;
    }
  }
  await d.steer.flushSteers();
  d.discovery.held = undefined;

  if (!limited) {
    const retry = [...new Set(items.filter((item) => !seen(d, item)).map((item) => item.id))];
    // the configured repositories: the source keeps only theirs (one configured again later starts from now)
    const configured = d.config.repos.filter((repo) => repo.enabled).map((repo) => repo.slug);
    try {
      const acknowledged = await source.items({ after: page.cursor, ...(retry.length > 0 ? { retry } : {}), limit: 0, repos: configured });
      storeCursor(d.state.data, name, acknowledged.cursor, new Date(d.now()).toISOString());
    } catch (error) {
      if (!d.backoff.noteHostFailure("mention discovery", error)) {
        d.log({ level: "warn", msg: "could not acknowledge the work items; they come again", source: name, error: errorMessage(error) });
      }
    }
  }
  pruneProcessedMentions(d);
  d.state.save();
}

/**
 * Followed and engaged threads in `repo` that closed (no run on them) are dropped (`closed.ts`); sources in back-off
 * are not asked.
 */
export async function pruneClosedThreads(d: Deps, repo: RepoConfig): Promise<void> {
  const bound = d.sources();
  const asked = new Map<string, ThreadRef[]>();
  // the followed threads, and the engaged ones (a `done` task's, kept until its thread closes)
  const seen = new Set<string>();
  for (const thread of [...followedThreads(d, repo.slug), ...engagedIn(d, repo.slug)]) {
    if (seen.has(`${thread.source}:${thread.thread}`)) continue;
    seen.add(`${thread.source}:${thread.thread}`);
    // a run in flight sees its own thread close (its poll stops it)
    if (d.store.forThread(thread.source, thread.thread)) continue;
    if (!bound.has(thread.source) || d.backoff.rateLimitActive(thread.source)) continue;
    asked.set(thread.source, [...(asked.get(thread.source) ?? []), thread]);
  }

  let changed = false;
  for (const [source, threads] of asked) {
    if (d.backoff.rateLimitActive(source)) continue;
    const closed = new Set<string>();
    try {
      for (let at = 0; at < threads.length; at += OPEN_CHUNK) {
        const chunk = threads.slice(at, at + OPEN_CHUNK).map((thread) => thread.thread);
        for (const thread of (await eventsOf(d, source).open({ threads: chunk })).closed) closed.add(thread);
      }
    } catch (error) {
      if (d.backoff.noteHostFailure("closed-thread cleanup", error)) {
        if (!d.backoff.rateLimitActive()) continue;
        break;
      }
      d.log({
        level: "warn",
        msg: "could not check the threads for idle-close cleanup",
        repo: repo.slug,
        source,
        threads: threads.length,
        error: errorMessage(error),
      });
      continue;
    }
    for (const thread of threads) {
      if (!closed.has(thread.thread)) continue;
      // the origin's merge closed a project's issue: the task waits for its other changes, in review
      if (waitsForMembers(d, thread)) continue;
      changed = true;
      // its explorer stopped
      await noteClosed(d, thread);
      // done, from the state it held, so that no blocked or review mark stays on the closed thread; the core holds
      // nothing for it any more
      await setState(d, thread, "done", "done", { from: recordOf(d, thread)?.state ?? "working" });
      dropThread(d, thread, { verdict: true });
      d.log({
        level: "info",
        msg: "pruned state for a closed thread",
        repo: repo.slug,
        thread: thread.thread,
      });
    }
  }
  if (changed) d.state.save();
}

export function orderedRepos(d: Deps): RepoConfig[] {
  const repos = d.config.repos.filter((repo) => repo.enabled && refusedText(d, repo.slug) === null);
  const last = lastRepo(d);
  if (!last) return repos;
  const index = repos.findIndex((repo) => repo.slug === last);
  if (index === -1) return repos;
  return [...repos.slice(index + 1), ...repos.slice(0, index + 1)];
}
