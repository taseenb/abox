// The box's limits (config.json's `limits`): each key's check and default (the CLI's twin: cli/internal/box/limits.go
// and config.go's `limits`, pinned by cli/testdata/config-vectors.json).

const DEFAULT_TRAIL_RETENTION_DAYS = 30;
const DEFAULT_TRAIL_MAX_MB = 1024;

export interface Limits {
  max_fix_loops: number;
  max_cost_per_run_usd: number;
  max_cost_per_day_usd: number;
  trail_retention_days: number;
  trail_max_mb: number;
  /** "auto" (capacity.json, which also carries the override) or a whole number from 1 to MAX_PARALLEL_RUNS. */
  max_parallel_runs: number | "auto";
  max_builders_per_run: number;
  /** Minutes an agent turn may stay silent before its run is stalled (0: never); fractions allowed. */
  stall_min: number;
  /** A stalled turn is interrupted and nudged once before the run is blocked. */
  stall_nudge: boolean;
  /** 0: no limit. */
  max_run_min: number;
  /** The most sessions a task may use before it pauses. */
  max_sessions: number;
  /** The question rounds a task may ask, triage and the lead together (0: none). */
  max_question_rounds: number;
}

export const MAX_PARALLEL_RUNS = 16;
const MAX_BUILDERS_PER_RUN = 6;
const DEFAULT_STALL_MIN = 10;
const DEFAULT_MAX_SESSIONS = 50;
/** The bound is the contract's MAX_QUESTION_ROUNDS. */
export const DEFAULT_MAX_QUESTION_ROUNDS = 5;
const MAX_QUESTION_ROUNDS_LIMIT = 10;
/** The bounds of a repository's or a project's `handoff_tokens` (the CLI's MinHandoffTokens, MaxHandoffTokens). */
const MIN_HANDOFF_TOKENS = 20_000;
const MAX_HANDOFF_TOKENS = 2_000_000;

/** A repository's or a project's `handoff_tokens`: absent when unset. */
export function handoffTokensOf(value: unknown, field: string): { handoff_tokens?: number } {
  if (value === undefined) return {};
  if (typeof value !== "number" || !Number.isInteger(value) || value < MIN_HANDOFF_TOKENS || value > MAX_HANDOFF_TOKENS) {
    throw new Error(`${field} must be a whole number from ${MIN_HANDOFF_TOKENS} to ${MAX_HANDOFF_TOKENS}`);
  }
  return { handoff_tokens: value };
}

function sessionsLimit(value: unknown): number {
  if (value === undefined) return DEFAULT_MAX_SESSIONS;
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1) throw new Error("limits.max_sessions must be a whole number >= 1");
  return value;
}

function roundsLimit(value: unknown): number {
  if (value === undefined) return DEFAULT_MAX_QUESTION_ROUNDS;
  if (typeof value !== "number" || !Number.isInteger(value) || value < 0 || value > MAX_QUESTION_ROUNDS_LIMIT) {
    throw new Error(`limits.max_question_rounds must be a whole number from 0 to ${MAX_QUESTION_ROUNDS_LIMIT} (0: no questions)`);
  }
  return value;
}

function costLimit(value: unknown, field: string, fallback: number, hint = "0 disables the limit"): number {
  if (value === undefined) return fallback;
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) {
    throw new Error(`${field} must be a number >= 0 (${hint})`);
  }
  return value;
}

function parallelLimit(value: unknown): number | "auto" {
  if (value === undefined || value === "auto") return "auto";
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1 || value > MAX_PARALLEL_RUNS) {
    throw new Error(`limits.max_parallel_runs must be "auto" or a whole number from 1 to ${MAX_PARALLEL_RUNS}`);
  }
  return value;
}

function buildersLimit(value: unknown): number {
  if (value === undefined) return 1;
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1 || value > MAX_BUILDERS_PER_RUN) {
    throw new Error(`limits.max_builders_per_run must be a whole number from 1 to ${MAX_BUILDERS_PER_RUN} (1: one builder at a time)`);
  }
  return value;
}

function flag(value: unknown, field: string, fallback: boolean): boolean {
  if (value === undefined) return fallback;
  if (typeof value !== "boolean") throw new Error(`${field} must be true or false`);
  return value;
}

function reviewLimit(value: unknown, field: string, fallback: number, hint = "0 disables the review limit"): number {
  if (value === undefined) return fallback;
  if (typeof value !== "number" || !Number.isInteger(value) || value < 0) {
    throw new Error(`${field} must be a whole number >= 0 (${hint})`);
  }
  return value;
}

export function limitsFrom(raw: unknown): Limits {
  const limits = (raw ?? {}) as Record<string, unknown>;
  if (typeof limits !== "object" || Array.isArray(limits)) throw new Error("limits must be an object");
  return {
    max_fix_loops: reviewLimit(limits.max_fix_loops, "limits.max_fix_loops", 2),
    max_cost_per_run_usd: costLimit(limits.max_cost_per_run_usd, "limits.max_cost_per_run_usd", 2),
    max_cost_per_day_usd: costLimit(limits.max_cost_per_day_usd, "limits.max_cost_per_day_usd", 15),
    trail_retention_days: reviewLimit(limits.trail_retention_days, "limits.trail_retention_days", DEFAULT_TRAIL_RETENTION_DAYS, "0 keeps trails forever"),
    trail_max_mb: costLimit(limits.trail_max_mb, "limits.trail_max_mb", DEFAULT_TRAIL_MAX_MB, "0 disables the size cap"),
    max_parallel_runs: parallelLimit(limits.max_parallel_runs),
    max_builders_per_run: buildersLimit(limits.max_builders_per_run),
    stall_min: costLimit(limits.stall_min, "limits.stall_min", DEFAULT_STALL_MIN, "0 turns the stalled-run check off"),
    stall_nudge: flag(limits.stall_nudge, "limits.stall_nudge", true),
    max_run_min: costLimit(limits.max_run_min, "limits.max_run_min", 0, "0 turns the limit off"),
    max_sessions: sessionsLimit(limits.max_sessions),
    max_question_rounds: roundsLimit(limits.max_question_rounds),
  };
}
