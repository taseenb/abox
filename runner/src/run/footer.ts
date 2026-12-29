/**
 * The one footer line every comment abox posts ends with:
 * `<sub>abox · KIND[ · detail][ · PR #N][ · $COST][ · run SHORT]</sub>`. Pure: `daemon/footer.ts` reads the record
 * (the task's changes, its spend so far) and calls it.
 */
import { formatUSD } from "../budgets.js";
import { NEUTRAL_WORDS, type Words } from "../words.js";

/** The footer's vocabulary: what the comment is (a noun as shown: `confirm` reads `confirmation`, never an order). */
export type FooterKind =
  | "hint" | "refused" | "help" | "questions" | "confirm" | "plan" | "delivered" | "correction"
  | `phase ${number} of ${number}` | "blocked" | "budget" | "answer" | "reply" | "status" | "started" | "approval";

/** What a comment's poster names: its kind, and a detail (`round 1 of 5`). */
export interface FooterSpec {
  kind: FooterKind;
  detail?: string;
}

interface FooterFacts extends FooterSpec {
  /** The task's changes as shown (`#102` for one of the thread's repository, `o/b#3` for another's). */
  changes?: readonly string[];
  /** The task's spend so far, on a run's comment. */
  costUSD?: number;
  /** The run's id, on a run's comment (shown short). */
  run?: string;
  w?: Pick<Words, "short">;
}

/** A run id's last 8 characters: `abox history` and the web accept it. */
export function shortRun(id: string): string {
  return id.slice(-8);
}

/** A change's id as the footer shows it: one of `repo` without the repository (`#102`), another's whole (`o/b#3`). */
export function changeLabel(change: string, repo: string | undefined): string {
  return repo !== undefined && repo !== "" && change.startsWith(repo) && !/^[\w./-]/u.test(change.slice(repo.length)) ? change.slice(repo.length) : change;
}

export function renderFooter(facts: FooterFacts): string {
  const w = facts.w ?? NEUTRAL_WORDS;
  const parts = ["abox", facts.kind === "confirm" ? "confirmation" : facts.kind];
  if (facts.detail) parts.push(facts.detail);
  if (facts.changes && facts.changes.length > 0) parts.push(`${w.short} ${facts.changes.join(", ")}`);
  if (facts.costUSD !== undefined) parts.push(formatUSD(facts.costUSD));
  if (facts.run) parts.push(`run ${shortRun(facts.run)}`);
  return `<sub>${parts.join(" · ")}</sub>`;
}
