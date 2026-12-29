/** Delivery's steps and git primitives: the export's commit, its push, a recovered push, the kept diff (`verify-unit.ts` delivers). */
import type { RunCost } from "../budgets.js";
import { deliveredDiff, type DiffRecord, type StoreDiff } from "./diff.js";
import type { CommandResult, ReviewLimitView, WorkspaceAccess } from "./build.js";
import type { ExportedChanges } from "./checks.js";
import type { HeldMember } from "./held.js";
import type { ThreadView } from "./prompts.js";
import type { ReviewState } from "./reviews.js";
import type { RoleModels } from "../config.js";
import { isHostError, type Change, type RepoHost } from "../contracts.js";
import type { Git } from "../git.js";
import { publicTitle, type PublicTextScope } from "../safetext.js";
import { errorMessage, redact } from "../util.js";

export const DELIVERY_STEPS = ["export", "tests", "scan", "push", "change"] as const;
export type DeliveryStep = (typeof DELIVERY_STEPS)[number];

export type StepEvent =
  | { step: DeliveryStep; phase: "start" }
  | { step: DeliveryStep; phase: "end"; ms?: number; outcome: "ok" | "failed" | "skipped"; why?: string };

export class Steps {
  private readonly onStep?: (event: StepEvent) => void;
  private readonly started = new Map<DeliveryStep, number>();
  constructor(onStep?: (event: StepEvent) => void) {
    this.onStep = onStep;
  }

  start(step: DeliveryStep): void {
    this.started.set(step, performance.now());
    this.onStep?.({ step, phase: "start" });
  }

  end(step: DeliveryStep, outcome: "ok" | "failed" | "skipped", why?: string): void {
    const began = this.started.get(step);
    this.started.delete(step);
    this.onStep?.({ step, phase: "end", ...(began !== undefined ? { ms: Math.round(performance.now() - began) } : {}), outcome, ...(why !== undefined ? { why } : {}) });
  }

  skip(...steps: DeliveryStep[]): void {
    for (const step of steps) this.end(step, "skipped");
  }

  /** One step skipped, and why (its ledger line says so). */
  skipBecause(step: DeliveryStep, why: string): void {
    this.end(step, "skipped", why);
  }

  async run<T>(step: DeliveryStep, fn: () => Promise<T>, failed: (value: T) => boolean = () => false): Promise<T> {
    this.start(step);
    let value: T;
    try {
      value = await fn();
    } catch (error) {
      this.end(step, "failed");
      throw error;
    }
    this.end(step, failed(value) ? "failed" : "ok");
    return value;
  }
}

export type DeliveredChange = Pick<Change, "id" | "url" | "number">;

/** A project's delivered member: its change and its own validation. */
export interface DeliveredMember {
  repo: string;
  change: DeliveredChange;
  /** A correction's member whose draft this pass opened. */
  opened?: boolean;
  validation: CommandResult[];
  highRisk: string[];
  guarded: string[];
  paths: string[];
}

/** A new draft change (a build) or the existing change (a correction: additive, fast-forward, body untouched). */
export type DeliveryTarget =
  | {
      kind: "draft";
      host: Pick<RepoHost, "changes" | "draft">;
      runID: string;
      models: RoleModels;
      cost: RunCost;
      review?: ReviewState;
      reviewLimit?: ReviewLimitView;
      durationMs: number;
      scope?: PublicTextScope;
      /** Who approved the push of its security-sensitive files, as the change's text names them. */
      approvedBy?: string;
    }
  | { kind: "existing" };

/** `requested` is read at step boundaries, `signal` aborts the helper's commands in flight. */
export interface StepStop {
  requested(): boolean;
  signal?: AbortSignal;
}

interface StoppedResult {
  status: "stopped";
  validation: CommandResult[];
}

/** `change`: the draft a draft target opened (or found open); an existing target's change is the run's. */
export type DeliveryResult =
  | {
      status: "delivered";
      change?: DeliveredChange;
      validation: CommandResult[];
      highRisk: string[];
      /** Its security-sensitive files, which a person approved. */
      guarded: string[];
      paths: string[];
      diff?: DiffRecord;
      /** A project's: every changed member, the origin first; the fields above are the first's. */
      members?: DeliveredMember[];
    }
  | {
      /**
       * The change passed its tests and its scan, and touches a security-sensitive file: nothing more is pushed, and
       * each member's commit is kept for a person's approval. `shown`: those files' diff in the task's own repository.
       */
      status: "held";
      members: HeldMember[];
      validation: CommandResult[];
      highRisk: string[];
      paths: string[];
      diff?: DiffRecord;
      shown: string;
      /** The members whose part an earlier pass pushed, before another member changed such a file. */
      pushed?: string[];
    }
  | {
      /** An existing target's: the lead changed no code. */
      status: "answered";
      validation: CommandResult[];
      highRisk: string[];
      paths: string[];
    }
  | {
      status: "blocked";
      reason: string;
      validation: CommandResult[];
      highRisk: string[];
      paths: string[];
      retryable?: boolean;
    }
  | StoppedResult;

export async function pushCredential(git: Git, secretValues: string[]): Promise<{ reason: string; retryable: boolean } | null> {
  try {
    await git.credential();
    return null;
  } catch (error) {
    if (isHostError(error) && (error.kind === "auth" || error.kind === "rate")) throw error;
    if (isHostError(error) && error.kind === "refused") return { reason: error.message, retryable: false };
    return { reason: redact(`the push credential is not available yet: ${errorMessage(error)}`, secretValues), retryable: true };
  }
}

/**
 * agentd's commit subject's end, `(#N)` then the work's tail (`run/work-words.ts`: ` [correction]`, ` [plan]`,
 * ` [phase N]`, none for a build); a thread with no number gets none, never `#0`.
 */
export function commitSubject(issue: Pick<ThreadView, "title" | "number">, tail = ""): { message: string; end: string } {
  const title = publicTitle(issue.title);
  if (issue.number > 0) return { message: `agent: ${title} (#${issue.number})${tail}`, end: `(#${issue.number})${tail}` };
  const message = `agent: ${title}${tail}`;
  return { message, end: message };
}

/** Pushed without force: the tree pushed is the tree scanned. Returns a redacted failure reason, or null. */
export async function commitAndPush(options: {
  git: Git;
  access: WorkspaceAccess;
  branch: string;
  changes: ExportedChanges;
  message: string;
  subjectEnd: string;
  secretValues: string[];
}): Promise<string | null> {
  const { git, access, branch, changes, message, secretValues } = options;
  const cwd = access.repoDir;
  // agentd's own commit already on the branch (a push whose PR failed) but a tree the agents changed since: the new
  // commit goes on top of it, so the push is a fast-forward
  const parent = (await ownPushedCommit(git, access, branch, changes.base, options.subjectEnd)) ?? changes.base;
  try {
    const commit = (
      await git.run(
        [
          "-c",
          `user.name=${git.author.name}`,
          "-c",
          `user.email=${git.author.email}`,
          "-c",
          "commit.gpgSign=false",
          "commit-tree",
          "--no-gpg-sign",
          changes.tree,
          "-p",
          parent,
          "-m",
          message,
        ],
        { cwd },
      )
    ).trim();
    await git.run(["update-ref", `refs/heads/${branch}`, commit], { cwd });
  } catch (error) {
    return redact(
      `commit failed: ${error instanceof Error ? error.message : String(error)}`,
      secretValues,
    );
  }

  try {
    await git.push(cwd, branch);
  } catch (error) {
    return redact(
      `push failed: ${error instanceof Error ? error.message : String(error)}`,
      secretValues,
    );
  }
  return null;
}

/** The branch's pushed commit when it is agentd's own, one commit on `base`; else null. */
async function ownPushedCommit(git: Git, access: WorkspaceAccess, branch: string, base: string, subjectEnd: string): Promise<string | null> {
  const cwd = access.repoDir;
  const tip = await git.tryRun(["rev-parse", "-q", "--verify", `refs/remotes/origin/${branch}^{commit}`], { cwd });
  if (tip.code !== 0) return null;
  const id = tip.stdout.trim();
  const parents = await git.tryRun(["rev-list", "--parents", "-n", "1", id], { cwd });
  if (parents.code !== 0 || parents.stdout.trim() !== `${id} ${base}`) return null;
  const subject = await git.tryRun(["log", "-1", "--format=%s", id], { cwd });
  return subject.code === 0 && subject.stdout.trim().endsWith(subjectEnd) ? id : null;
}

/** True when `origin/<branch>` is already this change: recovers a delivery that pushed, then crashed before the PR. */
export async function alreadyPushed(
  git: Git,
  access: WorkspaceAccess,
  branch: string,
  changes: ExportedChanges,
  subjectEnd: string,
): Promise<boolean> {
  const id = await ownPushedCommit(git, access, branch, changes.base, subjectEnd);
  if (id === null) return false;
  const tree = await git.tryRun(["rev-parse", `${id}^{tree}`], { cwd: access.repoDir });
  return tree.code === 0 && tree.stdout.trim() === changes.tree;
}

export async function keepDiff(
  options: { git: Git; access: WorkspaceAccess; storeDiff?: StoreDiff; log: (event: Record<string, unknown>) => void },
  changes: ExportedChanges,
  secrets: string[],
  before = "",
): Promise<{ diff?: DiffRecord }> {
  if (!options.storeDiff) return {};
  const { git, access, storeDiff, log } = options;
  return { diff: await deliveredDiff({ git, cwd: access.repoDir, base: changes.base, commit: changes.commit, secrets, store: storeDiff, log, before }) };
}

export function deliveredChange(change: Change): DeliveredChange {
  return { id: change.id, url: change.url, ...(change.number !== undefined ? { number: change.number } : {}) };
}
