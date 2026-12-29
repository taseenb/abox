/**
 * agentd's seams: `HarnessClient` (agent-harness@1), `TriggerSource` and `RepoHost` (trigger@1, repo-host@1, reached on
 * their providers' sockets: contracts-http.ts; types re-exported from `contracts/NAME/types.ts`) and the ledger
 * vocabulary. Types only, apart from the stage list, its guard and the contracts' tables.
 */
import { AGENT_HARNESS_OPERATIONS } from "../../contracts/agent-harness@1/types.js";
import type { AgentHarness } from "../../contracts/agent-harness@1/types.js";
import { TRIGGER_SOURCE_OPERATIONS } from "../../contracts/trigger@1/types.js";
import { REPO_HOST_OPERATIONS } from "../../contracts/repo-host@1/types.js";

/** agent-harness@1's client, one method per operation (agentd's: contracts-http.ts `httpHarness`). */
export type HarnessClient = AgentHarness;
/** agentd's name for its harness client. */
export type AgentRuntime = HarnessClient;

export type {
  AskAnswer,
  AskRequest,
  Catalog,
  ContentPart,
  ErrorInfo,
  HarnessErrorBody,
  HarnessErrorKind,
  HarnessHealth,
  Message,
  MessageKind,
  MessagePage,
  ModelProblem as HarnessModelProblem,
  Permission,
  Role as HarnessRole,
  Session,
  SessionState,
  Tokens,
  ToolCall,
} from "../../contracts/agent-harness@1/types.js";
export { HARNESS_ERROR_STATUS, HarnessError, isHarnessError } from "../../contracts/agent-harness@1/types.js";
export { AGENT_HARNESS_OPERATIONS };

// --- trigger@1 and repo-host@1: the contracts' own types, re-exported ---------------------------------------------

export type {
  ContextComment,
  TriggerSource,
  Health,
  HostErrorBody,
  HostErrorKind,
  ItemsPage,
  ItemsQuery,
  Ok,
  OperationRow,
  OperationTable,
  Posted,
  SourceHealth,
  ThreadContext,
  ThreadMarks,
  TaskState,
  ThreadWords,
  Signal,
  SignalKind,
} from "../../contracts/trigger@1/types.js";
export { HostError, isHostError } from "../../contracts/trigger@1/types.js";
export { TRIGGER_SOURCE_OPERATIONS, REPO_HOST_OPERATIONS };
export type {
  AccessVerdict,
  Change,
  ChangeState,
  ChangeWords,
  ChangesQuery,
  CommitAuthor,
  Credential,
  CredentialUse,
  HostHealth,
  RepoAccess,
  RepoHost,
  RepoState,
  RepoSummary,
} from "../../contracts/repo-host@1/types.js";

/** The contracts agentd uses on their providers' sockets, by name, with their tables. */
export const CONTRACT_TABLES = {
  "trigger@1": TRIGGER_SOURCE_OPERATIONS,
  "repo-host@1": REPO_HOST_OPERATIONS,
} as const;

export const LEDGER_STAGES = [
  "run_started",
  "triage_started",
  "triage_verdict",
  "scheduled",
  "build_waiting",
  "build_started",
  "build_resumed",
  "steer",
  "tests",
  "delivery",
  "delivery_pending",
  "review_limit",
  "stalled",
  "correction_started",
  "correction_start_failed",
  "correction_delivery",
  "blocked",
  "cancelled",
  "claim_released",
  "change_ended",
  "thread_closed",
  "run_finished",
  "control",
  "step",
  "rotated",
  "paused",
  "explore_started",
  "explore_finished",
  "interpret",
] as const;

export type LedgerStage = (typeof LEDGER_STAGES)[number];

/**
 * One line of `runs.jsonl`; readers narrow untrusted lines with `isLedgerStage`. A run is named by its event source and
 * thread, with its repository; its change is the repo host's id.
 */
export interface LedgerEvent {
  run_id: string;
  source: string;
  thread: string;
  repo: string;
  stage: LedgerStage;
  ts?: string;
  [key: string]: unknown;
}
