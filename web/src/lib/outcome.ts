import { NEUTRAL_WORDS, type Words } from "./words";

/** A run's outcomes (their tones: lib/tones.ts). */
export const OUTCOMES = ["delivered", "blocked", "running", "answered", "needs-info", "needs-info-exhausted", "corrected", "released", "change-merged", "change-closed", "thread-closed"] as const;

/** The ledger's words for the repo host's things (outcome, delivery step, stage) in the source's and host's words
 * (`Words`); the web's one map (Go's is box.OutcomeWords); an unknown word is shown as it is. */
const shown = (w: Words): Record<string, string> => ({
  "thread-closed": `${w.thread} closed`,
  "change-merged": `${w.change} merged`,
  "change-closed": `${w.change} closed`,
  change: w.change,
  thread_closed: `${w.thread} closed`,
  change_ended: `${w.change} ended`,
  rotated: "handed off",
});

export const shownWord = (word: string, w: Words = NEUTRAL_WORDS): string => {
  const map = shown(w);
  return Object.hasOwn(map, word) ? (map[word] as string) : word;
};

/** The ledger's reason of a run whose change waits for a person's approval, and its words. */
const PUSH_REASON = "push";
export const PUSH_WORDS = "waits for approval to push";
export const waitsForPush = (run: { outcome: string; reason: string | null }): boolean => run.outcome === "paused" && run.reason === PUSH_REASON;

/** A run's reason as a person reads it: agentd's own words, but for a hold's. */
export const runReason = (run: { outcome: string; reason: string | null }): string | null => (waitsForPush(run) ? PUSH_WORDS : run.reason);

const BLOCK_CLASS_LABEL: Record<string, string> = {
  stopped: "stopped by a person",
  "review-limit": "review limit",
  "budget-run": "run budget",
  "budget-day": "daily budget",
  "provider-auth": "provider login",
  "provider-quota": "provider quota",
  "provider-rate-limit": "provider rate limit",
  "provider-unavailable": "provider unavailable",
  tests: "tests failed",
  setup: "setup failed",
  timeout: "timed out",
  stalled: "stalled",
  permission: "permission rejected",
  "no-changes": "no changes",
  secret: "secret in the diff",
  push: "push or commit failed",
  workspace: "workspace",
  questions: "open questions",
  other: "other",
};

export const blockClassLabel = (blockClass: string): string => (Object.hasOwn(BLOCK_CLASS_LABEL, blockClass) ? (BLOCK_CLASS_LABEL[blockClass] as string) : blockClass);
