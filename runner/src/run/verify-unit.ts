/**
 * The one delivery: every member of the run's unit exported, the origin
 * first; the changed ones validated before any push, every push credential before the first, then each push, then each
 * draft change. A lone repository is a flat unit of one member; what the layout decides is said where it does.
 */
import type { RepoConfig } from "../config.js";
import { isHostError } from "../contracts.js";
import type { Git } from "../git.js";
import { publicTitle, type PublicTextScope } from "../safetext.js";
import { errorMessage, nowIso, redact } from "../util.js";
import { renderPrBody, type CommandResult, type WorkspaceAccess } from "./build.js";
import { exportChanges, exportFailure, scan, transient, validateChanges, type ExportedChanges, type ValidationOutcome } from "./checks.js";
import { HOST_HINT, NO_CHANGES_REASON } from "./blockclass.js";
import { EXISTING_CHANGE_DIFF, type StoreDiff } from "./diff.js";
import { guardedDiff, HELD_GONE, keepHeld, pushRefused, readHeld, type HeldMember } from "./held.js";
import type { ThreadView } from "./prompts.js";
import type { Layout } from "../units.js";
import {
  alreadyPushed,
  commitAndPush,
  commitSubject,
  deliveredChange,
  DELIVERY_STEPS,
  keepDiff,
  pushCredential,
  Steps,
  type DeliveredChange,
  type DeliveredMember,
  type DeliveryResult,
  type DeliveryTarget,
  type StepEvent,
  type StepStop,
} from "./verify.js";

/** One member of the unit as its delivery reaches it: its repository, agentd's git and its folder in the slot. */
export interface MemberAccess {
  repo: RepoConfig;
  git: Git;
  access: WorkspaceAccess;
  env?: Record<string, string>;
  /** What its draft's body may say (its own repository's links); the target's when absent. */
  scope?: PublicTextScope;
  /** Only these paths' changes are exported (the planning run's plan folder). */
  only?: readonly string[];
  /** These paths leave the change (the last phase's plan folder with `keep_plan: false`). */
  drop?: readonly string[];
}

export interface DeliveryOptions {
  /** A new draft per changed member (a build; a nested correction with `recorded`), or the run's change (a flat correction). */
  target: DeliveryTarget;
  layout: Layout;
  /** The issue's own repository (the origin member). */
  origin: string;
  members: MemberAccess[];
  thread: ThreadView;
  branch: string;
  modelKeys: string[];
  summary: string;
  plain?: string[];
  stop?: StepStop;
  onStep?: (event: StepEvent) => void;
  storeDiff?: StoreDiff;
  protected?: readonly string[];
  /** The held change a person approved: these commits are pushed, with no export and no test run again. */
  approved?: readonly HeldMember[];
  log: (event: Record<string, unknown>) => void;
  /**
   * A correction's: the thread's recorded member changes. A member with an open one gets a fast-forward push to it
   * (its body untouched), a member without one a draft; a member whose change ended and changes again blocks it.
   */
  recorded?: ReadonlyArray<RecordedChange>;
  /**
   * Called once per draft as soon as the host answers its creation, so the thread records it even when a later
   * member blocks. Never for a change that was open already.
   */
  onOpened?: (slug: string, change: DeliveredChange) => void;
  /** Called for each member whose open change holds this run's push, now or by an earlier pass. */
  onPushed?: (slug: string) => void;
  /**
   * A planning run's delivery: no tests step (no code changed), and the origin's draft body read from the
   * pushed plan (`body`, after the push).
   */
  plan?: { body(member: MemberAccess, scope: PublicTextScope | undefined): Promise<string> };
  /** A phase's: the plan's draft link, said under a sibling's `Part of` line. */
  planLink?: string;
  /** A push's commit subject tail (`run/work-words.ts`); ` [correction]` when absent. */
  tail?: string;
}

/** A member's change as the thread recorded it, with its end once it ended. */
export interface RecordedChange {
  repo: string;
  change?: string;
  ended?: { state: "merged" | "closed" };
  /** This correction opened it on an earlier pass (a later member's draft failed): its result still says `opened`. */
  opened?: boolean;
}

/** Why a correction that changes a member whose change ended is blocked (a new issue for it). */
export function endedMemberReason(slug: string, change: string, state: "merged" | "closed" | undefined): string {
  const how = state ?? "merged or closed";
  return `${slug}: its change ${change} is ${how}, and this correction changes ${slug} again. Open a new issue for this work.`;
}

/** Why a correction does not take a member's open change that the thread did not record. */
export function unrecordedReason(slug: string, change: string, branch: string): string {
  return `${slug}: the change ${change} is open on \`${branch}\`, but this task did not record it. So this correction does not push to it.`;
}

interface Work {
  member: MemberAccess;
  changes: ExportedChanges | null;
  subject: { message: string; end: string };
  pushed: boolean;
  change?: DeliveredChange;
  /** A correction's member with an open recorded change: pushed to, never a draft. */
  existing?: DeliveredChange;
  validation: CommandResult[];
}

/** A sibling's commit subject ends `(OWNER/REPO#N)`: a bare `#N` would link the sibling's own number. */
export function memberSubject(thread: Pick<ThreadView, "title" | "number">, origin: string, slug: string, tail = ""): { message: string; end: string } {
  if (slug.toLowerCase() === origin.toLowerCase() || thread.number <= 0) return commitSubject(thread, tail);
  const title = publicTitle(thread.title);
  const end = `(${origin}#${thread.number})${tail}`;
  return { message: `agent: ${title} ${end}`, end };
}

/** The line every project PR carries: the task's other changed repositories on the same branch; null when none. */
export function alsoChanges(others: readonly string[], branch: string): string | undefined {
  if (others.length === 0) return undefined;
  const names = others.length === 1 ? others[0] : `${others.slice(0, -1).join(", ")} and ${others[others.length - 1]}`;
  return `This task also changes ${names} on the same branch, \`${branch}\`.`;
}

/** Each changed member's state once a push started: its change, pushed without one, or not pushed. */
function memberStates(work: ReadonlyArray<Pick<Work, "pushed" | "change"> & { member: { repo: { slug: string } } }>): string {
  return work
    .map(({ member, pushed, change }) => {
      const slug = member.repo.slug;
      if (change) return `- ${slug}: change ${change.url || change.id}`;
      return pushed ? `- ${slug}: pushed, no change yet` : `- ${slug}: not pushed`;
    })
    .join("\n");
}

function ordered(members: readonly MemberAccess[], origin: string): MemberAccess[] {
  const key = origin.toLowerCase();
  return [...members.filter((m) => m.repo.slug.toLowerCase() === key), ...members.filter((m) => m.repo.slug.toLowerCase() !== key)];
}

type Blocked = Extract<DeliveryResult, { status: "blocked" }>;

/**
 * Before the first push a refusal blocks and a transient failure stays pending, nothing pushed. A nested unit's, once a
 * push started (this pass's or an earlier one's: a branch already holding the change, a change open with the head), is
 * retryable and names each member's state; the caller blocks at the deadline. A refused draft blocks at once in
 * either layout.
 */
export async function verifyAndDeliver(options: DeliveryOptions): Promise<DeliveryResult> {
  const { target, thread, branch, log } = options;
  const draft = target.kind === "draft" ? target : null;
  const correcting = !draft || options.recorded !== undefined;
  const secretValues = [...options.modelKeys, ...(options.plain ?? [])];
  const steps = new Steps(options.onStep);
  const work: Work[] = [];
  const started = (): boolean => work.some((entry) => entry.pushed || entry.change !== undefined);
  // the layout decides what a blocked delivery says: a flat unit's text is its one member's own, with its
  // validation, high-risk paths and paths; a nested unit's names the member, says `Nothing was pushed.` before the first
  // push and each member's state after it, and is retryable once a push started
  const nested = options.layout === "nested";
  const said = (slug: string, reason: string): string => (nested ? `${slug}: ${reason}` : reason);
  const nothing = (): string => (nested && !started() ? "Nothing was pushed.\n\n" : "");
  // `settled`: the failure is final even once a push started (a refused draft: asking again cannot help)
  const blocked = (reason: string, retryable: boolean, extra: Partial<Blocked> = {}, settled = false): Blocked => {
    const late = nested && started();
    const own = !nested && work[0] ? { validation: work[0].validation, highRisk: work[0].changes?.highRisk ?? [], paths: work[0].changes?.paths ?? [] } : {};
    return {
      status: "blocked",
      reason: redact(`${reason}${late ? `\n\n${memberStates(work)}` : ""}`, secretValues),
      validation: [],
      highRisk: [],
      paths: [],
      ...own,
      ...extra,
      ...(retryable || (late && !settled) ? { retryable: true } : {}),
    };
  };

  // an approved change's tests passed before it was held; the scan runs again (the box may know a new secret)
  const scanHeld = (held: HeldMember, changes: ExportedChanges): ValidationOutcome => {
    steps.skipBecause("tests", "they passed before the approval");
    return scan(changes, options.summary, options.modelKeys, held.validation.map((result) => ({ ...result, output: "", timedOut: false })), steps);
  };

  const ended: string[] = [];
  for (const member of ordered(options.members, options.origin)) {
    const slug = member.repo.slug;
    const recorded = options.recorded?.find((entry) => entry.repo === slug && entry.change !== undefined);
    // a draft this correction opened on an earlier pass keeps the subject it was pushed with (its retry finds the push)
    const tail = !draft || (recorded !== undefined && recorded.opened !== true) ? (options.tail ?? " [correction]") : "";
    const subject = memberSubject(thread, options.origin, slug, tail);
    // a build's retry takes a change already open with the head as it is (an earlier pass made it: a crash before the
    // state was cleared); a correction's recorded one is pushed to; a flat correction's change is the run's own
    const open = draft ? (await draft.host.changes({ slug, head: branch })).changes[0] : undefined;
    if (open && !recorded) {
      // a correction's start recorded every open member change: one it did not is not taken
      if (correcting) return blocked(`${nothing()}${unrecordedReason(slug, open.url || open.id, branch)}`, false);
      log({ level: "info", msg: "an open change already exists; finishing", repo: slug, change: open.id });
      work.push({ member, changes: null, subject, pushed: true, change: deliveredChange(open), validation: [] });
      options.onPushed?.(slug);
      continue;
    }
    if (options.stop?.requested()) return { status: "stopped", validation: [] };
    let changes: ExportedChanges | null;
    const held = options.approved?.find((entry) => entry.repo === slug);
    if (options.approved !== undefined && held === undefined) continue;
    try {
      if (held !== undefined) {
        changes = await readHeld(member.git, member.access.repoDir, held, options.protected);
        if (changes === null) return blocked(`${nothing()}${said(slug, HELD_GONE)}`, false);
      } else changes = (await steps.run("export", () => exportChanges(member.git, member.access, member.repo, branch, options.protected, member.only, member.drop))).changes;
    } catch (error) {
      return blocked(said(slug, exportFailure(error, secretValues)), transient(error));
    }
    if (!changes) continue;
    if (recorded?.change !== undefined && (recorded.ended !== undefined || !open)) {
      ended.push(endedMemberReason(slug, recorded.change, recorded.ended?.state));
      continue;
    }
    const pushed = await alreadyPushed(member.git, member.access, branch, changes, subject.end);
    if (pushed) {
      const msg = draft ? "recovering delivery from an already pushed branch" : "recovering correction delivery from an already pushed branch";
      log({ level: "info", msg, repo: slug, issue: thread.number, branch });
    }
    work.push({ member, changes, subject, pushed, validation: [], ...(recorded && open ? { existing: deliveredChange(open) } : {}) });
    if (pushed && (!draft || (recorded && open))) options.onPushed?.(slug);
  }
  // a member whose change ended changes again: nothing is pushed
  if (ended.length > 0) return blocked(`${nothing()}${ended.join("\n\n")}`, false);
  // A draft on another member names the task's origin in its branch, or no host could read it as this task's
  const unnamed = work.filter((entry) => !entry.change && !entry.existing && !sameSlug(entry.member.repo.slug, options.origin));
  if (unnamed.length > 0 && !namesOrigin(branch, options.origin)) {
    const slugs = unnamed.map((entry) => entry.member.repo.slug).join(", ");
    return blocked(
      `${nothing()}The branch \`${branch}\` does not name ${options.origin}, the task's origin. So no draft change is opened in ${slugs}.`,
      false,
    );
  }
  if (work.length === 0) {
    return correcting
      ? { status: "answered", validation: [], highRisk: [], paths: [] }
      : { status: "blocked", reason: NO_CHANGES_REASON, validation: [], highRisk: [], paths: [] };
  }
  // a step no member runs is reported skipped: every change already open skips them all, every
  // branch already holding its push skips the tests, the scan and the push
  if (options.approved !== undefined) steps.skipBecause("export", "a person approved the change that was held");
  if (work.every((entry) => entry.change !== undefined)) steps.skip(...DELIVERY_STEPS);
  else if (work.every((entry) => entry.pushed)) steps.skip("tests", "scan", "push");

  // (1) every push credential before the tests (a retry every tick would run them every tick), then every changed
  // member validated (its own setup, tests and timeout, in its folder; the scan) before any push
  const unready = await credentials(work, secretValues);
  if (unready) return blocked(said(unready.slug, unready.reason), unready.retryable);
  const refused: string[] = [];
  for (const entry of work) {
    if (entry.pushed || !entry.changes) continue;
    const { member, changes } = entry;
    const held = options.approved?.find((one) => one.repo === member.repo.slug);
    const outcome: ValidationOutcome = held !== undefined ? scanHeld(held, changes) : await validateChanges({
      access: member.access,
      repo: member.repo,
      changes,
      summary: options.summary,
      secretValues,
      credentials: options.modelKeys,
      issue: thread.number,
      ...(member.env ? { env: member.env } : {}),
      ...(options.stop?.signal ? { signal: options.stop.signal } : {}),
      ...(options.plan ? { skipTests: "a plan changes no code" } : {}),
      steps,
      log,
    }).catch((error: unknown) => ({ validation: [], reason: redact(errorMessage(error), secretValues), transient: transient(error) }));
    entry.validation = outcome.validation;
    if (options.stop?.requested()) return { status: "stopped", validation: outcome.validation };
    if (!outcome.reason) continue;
    if (outcome.transient) return blocked(said(member.repo.slug, outcome.reason), true, { validation: outcome.validation });
    refused.push(said(member.repo.slug, outcome.reason));
  }
  if (refused.length > 0) return blocked(`${nothing()}${refused.join("\n\n")}`, false, { validation: work.flatMap((entry) => entry.validation) });
  // A security-sensitive file that no person approved: nothing more is pushed, though another member's push may
  // stand from an earlier pass; each member's commit is kept
  const waits = work.some((entry) => !entry.pushed && entry.changes !== null && entry.changes.guarded.some((path) => !approvedPath(options.approved, entry.member.repo.slug, path)));
  const first = work[0]!;
  const store = options.storeDiff ? { storeDiff: options.storeDiff } : {};
  const kept = first.changes
    ? await keepDiff({ git: first.member.git, access: first.member.access, ...store, log }, first.changes, secretValues, waits ? await siblingsDiff(work.slice(1), secretValues) : "")
    : options.storeDiff
      ? { diff: EXISTING_CHANGE_DIFF }
      : {};

  if (waits) return { status: "held", ...(await hold(work, branch, options.origin, secretValues)), ...kept };

  // (2) every push credential again, before the first push: one may have gone away while the tests ran
  const gone = await credentials(work, secretValues);
  if (gone) return blocked(said(gone.slug, gone.reason), gone.retryable);
  if (work.some((entry) => !entry.pushed) && options.stop?.requested()) {
    return { status: "stopped", validation: work.flatMap((entry) => entry.validation) };
  }

  // (3) each member pushed, one commit each
  for (const entry of work) {
    if (entry.pushed || !entry.changes) continue;
    const { member, changes } = entry;
    const failed = await steps.run(
      "push",
      () =>
        commitAndPush({
          git: member.git,
          access: member.access,
          branch,
          changes,
          message: entry.subject.message,
          subjectEnd: entry.subject.end,
          secretValues,
        }),
      (error) => error !== null,
    );
    // a nested unit's push failure is retried (an earlier member's push may stand); a flat unit's blocks
    // An approved push that the host refused goes back to its person at once: they fix the cause, then go again
    const refusal = options.approved !== undefined && pushRefused(failed);
    if (failed) return blocked(said(member.repo.slug, failed), nested && !refusal, {}, refusal);
    entry.pushed = true;
    if (!draft || entry.existing) options.onPushed?.(member.repo.slug);
  }

  // (4) each draft change, the origin's first; a correction's first draft also names the members its task changed before
  const slugs = [...new Set([...work.map((entry) => entry.member.repo.slug), ...(options.recorded ?? []).filter((entry) => entry.change !== undefined).map((entry) => entry.repo)])];
  for (const entry of work) {
    if (entry.change) continue;
    if (!draft || entry.existing) {
      if (entry.existing) entry.change = entry.existing;
      log({ level: "info", msg: "correction pushed to the existing change's branch", repo: entry.member.repo.slug, issue: thread.number, branch, at: nowIso() });
      continue;
    }
    const slug = entry.member.repo.slug;
    const origin = sameSlug(slug, options.origin);
    const also = alsoChanges(slugs.filter((other) => other !== slug), branch);
    const scope = entry.member.scope ?? draft.scope;
    const body = options.plan ? await options.plan.body(entry.member, scope) : renderPrBody({
      issue: thread,
      runID: draft.runID,
      summary: options.summary,
      validation: entry.validation,
      highRisk: entry.changes?.highRisk ?? [],
      guarded: entry.changes?.guarded ?? [],
      ...(draft.approvedBy ? { approvedBy: draft.approvedBy } : {}),
      testsConfigured: entry.member.repo.test.length > 0,
      models: draft.models,
      cost: draft.cost,
      ...(draft.review ? { review: draft.review } : {}),
      ...(draft.reviewLimit ? { reviewLimit: draft.reviewLimit } : {}),
      durationMs: draft.durationMs,
      modelKeys: secretValues,
      scope,
      project: {
        ...(!origin && thread.number > 0 ? { partOf: `${options.origin}#${thread.number}`, ...(options.planLink !== undefined ? { plan: options.planLink } : {}) } : {}),
        ...(also !== undefined ? { also } : {}),
      },
    });
    try {
      entry.change = deliveredChange(
        await steps.run("change", () => draft.host.draft({ slug, head: branch, base: entry.member.repo.base, title: publicTitle(thread.title), body })),
      );
    } catch (error) {
      // a rate limit or a refused credential: the caller's back-off waits it out
      if (isHostError(error) && (error.kind === "rate" || error.kind === "auth")) throw error;
      const hint = isHostError(error) && error.hint ? `\n\n${HOST_HINT}${error.hint}` : "";
      const text = error instanceof Error ? error.message : String(error);
      // the repo host's refusal (a permission missing, no access): asking again cannot help, so the run blocks at once,
      // a nested unit's too (its member states named)
      const retryable = !(isHostError(error) && error.kind === "refused");
      return blocked(said(slug, `the branch was pushed but the draft change could not be created: ${text}${hint}`), retryable, {}, !retryable);
    }
    log({ level: "info", msg: "draft change created", repo: slug, issue: thread.number, change: entry.change.id, url: entry.change.url, at: nowIso() });
    options.onOpened?.(slug, entry.change);
  }

  // a draft this correction opened on an earlier pass is its own still, though it is open now
  const ownDraft = (slug: string): boolean => options.recorded?.some((entry) => entry.repo === slug && entry.opened === true) === true;
  const members: DeliveredMember[] = work.map((entry) => ({
    repo: entry.member.repo.slug,
    change: entry.change as DeliveredChange,
    ...(correcting && (!entry.existing || ownDraft(entry.member.repo.slug)) ? { opened: true } : {}),
    validation: entry.validation,
    highRisk: entry.changes?.highRisk ?? [],
    guarded: entry.changes?.guarded ?? [],
    paths: entry.changes?.paths ?? [],
  }));
  const { change, validation, highRisk, guarded, paths } = members[0]!;
  // the result names its members for a nested unit only: a flat unit's one member is the result itself
  return { status: "delivered", ...(change ? { change } : {}), validation, highRisk, guarded, paths, ...kept, ...(nested ? { members } : {}) };
}

/** Whether a person approved this file of the member's held change. */
const approvedPath = (approved: readonly HeldMember[] | undefined, slug: string, path: string): boolean =>
  approved?.some((entry) => entry.repo === slug && entry.guarded.includes(path)) === true;

/** The held result: every changed member's commit kept (they are pushed together), and the files' diff to show. */
async function hold(work: readonly Work[], branch: string, origin: string, secretValues: string[]): Promise<Omit<Extract<DeliveryResult, { status: "held" }>, "status">> {
  const members: HeldMember[] = [];
  let shown = "";
  for (const { member, changes, validation } of work) {
    if (changes === null) continue;
    const { base, commit, tree, guarded } = changes;
    await keepHeld(member.git, member.access.repoDir, branch, commit);
    members.push({ repo: member.repo.slug, base, commit, tree, guarded, validation: validation.map(({ command, code, ms }) => ({ command, code, ...(ms !== undefined ? { ms } : {}) })) });
    // another member's repository may be private: its files are named, never shown on the task's thread
    if (guarded.length > 0 && sameSlug(member.repo.slug, origin)) shown = await guardedDiff(member.git, member.access.repoDir, changes, secretValues);
  }
  const all = <T>(of: (entry: Work) => readonly T[]): T[] => work.flatMap((entry) => [...of(entry)]);
  const pushed = work.filter((entry) => entry.pushed).map((entry) => entry.member.repo.slug);
  return { members, shown, ...(pushed.length > 0 ? { pushed } : {}), validation: all((entry) => entry.validation), highRisk: all((entry) => entry.changes?.highRisk ?? []), paths: all((entry) => entry.changes?.paths ?? []) };
}

/** The other members' security-sensitive files, for the run's page: each path starts with its repository. */
async function siblingsDiff(work: readonly Work[], secretValues: string[]): Promise<string> {
  const diffs: string[] = [];
  for (const { member, changes } of work) {
    if (changes === null || changes.guarded.length === 0) continue;
    const text = await guardedDiff(member.git, member.access.repoDir, changes, secretValues, { under: member.repo.slug });
    if (text !== "") diffs.push(`${text}\n`);
  }
  return diffs.join("");
}

/** Each member's push credential that a push still needs; the first one not ready, with its member. */
async function credentials(work: readonly Work[], secretValues: string[]): Promise<{ slug: string; reason: string; retryable: boolean } | null> {
  for (const entry of work) {
    if (entry.pushed) continue;
    const unready = await pushCredential(entry.member.git, secretValues);
    if (unready) return { slug: entry.member.repo.slug, ...unready };
  }
  return null;
}

const sameSlug = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();

/**
 * A project task's branch names its origin: `agent/PREFIX-…` with the origin's short name or its
 * `OWNER__REPO` (any case) as PREFIX.
 */
function namesOrigin(branch: string, origin: string): boolean {
  const [owner = "", name = ""] = origin.split("/");
  const lower = branch.toLowerCase();
  return [name, `${owner}__${name}`].some((prefix) => prefix !== "" && lower.startsWith(`agent/${prefix.toLowerCase()}-`));
}
