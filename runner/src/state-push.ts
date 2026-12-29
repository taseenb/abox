/**
 * A change that waits for a person's approval before its push (`daemon/pushwait.ts`): the commits that passed their
 * tests, kept in agentd's repository (`run/held.ts`), and what the ended run knew, so the approved push delivers it as
 * that run would have. Validated on load: a malformed one is dropped.
 */
import { createHash } from "node:crypto";

import type { RunCost } from "./budgets.js";
import type { RoleModels } from "./config.js";
import type { HeldMember } from "./run/held.js";
import type { ActiveRun } from "./state.js";

/** What the approved run takes from the held one: its identity, its target and its review. */
export type HeldRun = Pick<
  ActiveRun,
  | "run_id" | "repo" | "number" | "title" | "harness" | "models_unpriced" | "branch" | "base" | "change" | "change_number" | "change_url"
  | "correction" | "project" | "members" | "unit" | "opened" | "trigger" | "review" | "review_limit"
>;

export interface PendingPush {
  at: string;
  members: HeldMember[];
  /** Why the box's credential cannot push these files, when the code host said so. */
  note?: string;
  /** The lead's own summary of the change. */
  summary: string;
  cost: RunCost;
  duration_ms: number;
  models: RoleModels;
  run: HeldRun;
  /** The question (or a failed push's words) not on the thread yet, masked, and the run it is of: posted again until it is. */
  question?: { run_id: string; text: string };
}

/** A change's short name: another change, or the same with other security-sensitive files, has another one. */
export function changeId(push: Pick<PendingPush, "members">): string {
  return createHash("sha256").update(JSON.stringify(push.members.map(({ repo, base, tree, commit, guarded }) => [repo, base, tree, commit, guarded]))).digest("hex").slice(0, 10);
}

/** An approved push's run (`ActiveRun.push`): what it pushes, and who approved it. */
interface ApprovedPush extends PendingPush {
  approved_by: string;
}

declare module "./state.js" {
  interface ActiveRun {
    /** This run pushes a change that a person approved: no session, no slot, no tests again. */
    push?: ApprovedPush;
  }
  interface DeliveryRecord {
    /** The change's security-sensitive files (a project's name their repository), and who approved the push. */
    guarded?: string[];
    guarded_more?: number;
    approved_by?: string;
  }
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";
const isTexts = (value: unknown): value is string[] => Array.isArray(value) && value.every(isText);
const COMMIT = /^[0-9a-f]{40,64}$/;

const isMember = (value: unknown): value is HeldMember =>
  isObject(value) && isText(value.repo) && [value.base, value.commit, value.tree].every((id) => typeof id === "string" && COMMIT.test(id)) &&
  isTexts(value.guarded) && Array.isArray(value.validation) && value.validation.every((one) => isObject(one) && typeof one.command === "string" && typeof one.code === "number");

export function validPush(value: unknown): PendingPush | undefined {
  if (!isObject(value) || typeof value.at !== "string" || !Number.isFinite(Date.parse(value.at)) || typeof value.summary !== "string") return undefined;
  if (!Array.isArray(value.members) || value.members.length === 0 || !value.members.every(isMember)) return undefined;
  const { run, cost, models } = value;
  if (!isObject(run) || ![run.run_id, run.repo, run.branch, run.base].every(isText) || typeof run.title !== "string") return undefined;
  if (typeof run.correction !== "boolean" || !(run.change === null || isText(run.change))) return undefined;
  if (!isObject(cost) || typeof cost.totalUSD !== "number" || !Array.isArray(cost.sessions) || !isObject(models) || typeof value.duration_ms !== "number") return undefined;
  if (value.note !== undefined && !isText(value.note)) return undefined;
  if (value.question !== undefined && !(isObject(value.question) && isText(value.question.run_id) && isText(value.question.text))) return undefined;
  return value as unknown as PendingPush;
}
