/**
 * status.json, the document agentd writes (`daemon/status.ts`) and the CLI's `abox status` and doctor read (Go:
 * `cli/internal/box/statusdoc.go`, strict by key). `test/status-doc.test.ts` writes a full one to
 * `cli/testdata/status-doc.json`, which the Go side decodes: a field added on one side fails the other's test.
 */
import type { AgentState } from "./budgets.js";
import type { Role } from "./config.js";
import type { ChangeWords, ThreadWords } from "./contracts.js";
import type { StepStage } from "./observe/types.js";
import type { RunPhase } from "./state.js";
import type { Refusal } from "./state-refusals.js";
import type { TaskType } from "./task-type.js";

/** One event source: its state (`ok`, `error` with the hint, `rate-limited`), who it acts as, and for the repo host's own source its auth and unservable repositories. */
export interface SourceStatus {
  state: "ok" | "error" | "rate-limited";
  error?: string | null;
  auth?: string;
  login?: string;
  repos?: Record<string, string>;
  words?: ThreadWords;
}

interface RepoHostStatus {
  name: string;
  auth: string;
  state: "ok" | "error" | "rate-limited";
  words?: ChangeWords;
}

interface QueueEntry {
  source: string;
  thread: string;
  repo: string;
  queued_at: string;
  /** The project the thread's task is; absent outside a project. */
  project?: string;
}

export interface CapacityStatus {
  slots: number;
  computed: number | null;
  limited_by: string | null;
  override: number | null;
  problem?: string;
  headroom_refusal: { reason: "memory" | "disk"; at: string } | null;
}

export interface StatusServer {
  url: string;
  version: string;
  pid: number;
}

export interface RunStatus {
  run_id: string;
  source: string;
  thread: string;
  repo: string;
  /** A project run's project; absent for a plain run. */
  project?: string;
  /** Every repository a project's run may change, its own first; absent for a plain run. */
  repos?: string[];
  title: string;
  /** What the triager says the task is; absent before its verdict, or without one. */
  type?: TaskType;
  phase: RunPhase;
  /** The run writes a plan: no builder and no reviewer follow. Its phase no longer says so once it delivers. */
  plan?: true;
  slot: number | null;
  waiting?: { reason: string; since: string; blocker: number | null };
  session_id: string | null;
  /** The lead session's number in its task; absent while the run has not handed off. */
  session?: number;
  /** The harness the run is on (agent-harness@1's provider id); absent while the default is unnamed. */
  harness?: string;
  change: string | null;
  started_at: string;
  last_progress_at: string;
  /** When its agents last did something: a message, a tool call or result, a running call up to its bound. */
  last_activity_at: string;
  cost_usd: number;
  cost_unpriced: boolean;
  review_rounds: number;
  last_review_verdict: string | null;
  step: StepStage | null;
  agents: AgentStatus[];
  agents_more?: number;
}

export interface AgentStatus {
  session: string;
  /** A lead's: its session's number in the task, once the run has handed off. */
  number?: number;
  agent: string | null;
  parent: string | null;
  model: string | null;
  state: AgentState;
  started_at: string | null;
  cost_usd: number;
}

export interface LastOutcome {
  run_id: string;
  source: string;
  thread: string;
  repo: string;
  outcome: string;
  at: string;
  reason?: string;
  /** A project run's project; absent for a plain run. */
  project?: string;
}

/** agentd's last reload: when, the digest read, and on a refusal why (the values in force stay). Absent before any. */
export interface ReloadStatus {
  at: string;
  digest: string;
  error?: string;
}

export interface StatusDoc {
  pid?: number;
  updated_at?: string;
  state: string;
  heartbeat: string;
  last_poll_at?: string | null;
  server: StatusServer;
  runs?: RunStatus[];
  queue?: QueueEntry[];
  queue_len?: number;
  capacity?: CapacityStatus;
  last_outcome?: LastOutcome | null;
  models?: Record<Role, string>;
  model_problem?: string | null;
  /** The models are not checked yet: the default harness was idle (it starts on use); its first run checks them. */
  models_unchecked?: boolean;
  /** `limits.max_cost_per_run_usd`; 0: no cap. */
  budget_run_usd?: number;
  spend_today_usd?: number;
  /** The UTC day `spend_today_usd` is for (`YYYY-MM-DD`); a reader on a later day ignores a stale figure. */
  spend_day?: string;
  /** `limits.max_cost_per_day_usd`; 0: no cap. */
  budget_day_usd?: number;
  /** What the runs in flight may still spend up to their caps: held back from the day's cap for them. */
  reserved_usd?: number;
  unpriced_models?: string[];
  error?: string | null;
  /** Present only while agentd waits at its start for a repo host that is away (its silence, its rate limit): `error` says why. */
  host_away?: true;
  rate_limited_until?: string | null;
  /** The event sources by name (see `SourceStatus`) and the repo host; present while agentd has them to say. */
  sources?: Record<string, SourceStatus>;
  repo_host?: RepoHostStatus;
  rate_limit_attempts?: number;
  rate_limit_scope?: string | null;
  trail_errors?: number;
  /** Present only while abox owes a restart that waits for the runs in flight: the units, as abox names them. */
  restart_owed?: string[];
  reload?: ReloadStatus;
  /** Present only while agentd waits for a contract no provider is found for (`repo-host@1`, `agent-harness@1`); `state` is `waiting`. */
  waiting?: string;
  /** Present only while agentd's providers need saying: no repo host, or no event source. */
  warnings?: string[];
  /** The refusals sent to people not on the people list, newest first, the last 20; present when any. */
  refusals?: Refusal[];
}
