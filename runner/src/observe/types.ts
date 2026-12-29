/**
 * The shapes of the web API. Dependency-free on purpose: the SPA imports this file type-only, so nothing here may
 * import another module or exist at run time except types and plain constants.
 */

export type * from "./ops-types.js";
export type * from "./catalog-types.js";
export type * from "./ops-types-people.js";
export type * from "./ops-types-tasks.js";

/** The fields of `abox history --json` (the parity test compares them) plus what the web UI adds. */
interface RunSummary {
  run_id: string;
  started: string;
  /** The event source's name and its opaque thread. */
  source: string;
  thread: string;
  repo: string;
  /** A project run's project and every member it may change, the origin first; absent for a plain run. */
  project?: string;
  repos?: string[];
  kind: "run" | "correction";
  trigger: string | null;
  outcome: string;
  reason: string | null;
  change: string | null;
  duration_s: number;
  cost_usd: number | null;
  review_rounds: number | null;
  last_review_verdict: string | null;
  review_limit: string | null;
  models: string[];
  /** The harness the run started on (its `run_started` line's); absent when it names none. */
  harness?: string;
}

export interface RunRow extends RunSummary {
  /** The thread's link, as its source gave it when the run started (an https URL, else null). */
  thread_url: string | null;
  ended: string;
  day: string;
  title: string | null;
  tokens: { input: number; output: number } | null;
  block_class: string | null;
  retried: boolean;
  diff: { files: number | null; added: number | null; removed: number | null; stored: boolean } | null;
}

export interface RunsPage {
  runs: RunRow[];
  next: string | null;
}

export interface RunsQuery {
  repo?: string;
  /** A project's runs, its name compared without case. */
  project?: string;
  thread?: string;
  outcome?: string;
  kind?: "run" | "correction";
  from?: string;
  to?: string;
  q?: string;
  sort?: "started" | "-started" | "cost" | "-cost" | "duration" | "-duration";
  cursor?: string;
  limit?: number;
}

export type StageValue = string | number | boolean | null | StageValue[] | { [key: string]: StageValue };

export interface RunStage {
  ts: string;
  stage: string;
  fields: Record<string, StageValue>;
}

export interface RunSession {
  id: string;
  agent: string | null;
  /** A lead's session's number in its task, in a run that handed off (`numberLeads`). */
  session?: number;
  parent: string | null;
  model: string | null;
  variant: string | null;
  started_at: string | null;
  ended_at: string | null;
  cost_usd: number | null;
  tokens: SessionTokens | null;
  unpriced: boolean;
}

interface SessionTokens {
  input: number;
  output: number;
  reasoning: number;
  cache_read: number;
  cache_write: number;
}

export interface RunStep {
  step: string;
  started: string | null;
  ended: string | null;
  ms: number | null;
  outcome: string | null;
}

export interface TrailState {
  available: boolean;
  reason: "retention" | "missing" | null;
  records: number;
  bytes: number;
  truncated: boolean;
}

export interface DiffView {
  run_id: string;
  stored: boolean;
  truncated: boolean;
  /** Why there is no text: the delivery's (`existing change`, `failed`), or `pruned` (gone with the trail). */
  reason: string | null;
  files: number | null;
  added: number | null;
  removed: number | null;
  text: string;
}

/** A list of files as a ledger's line keeps it: the first ones, and how many more there are. */
export interface FileNames {
  list: string[];
  more: number;
}

export interface RunDetail {
  run: RunRow;
  stages: RunStage[];
  sessions: RunSession[];
  steps: RunStep[];
  paths: FileNames | null;
  /** The change's high-risk files, its security-sensitive ones (`guarded`), and who approved the push of these. */
  high_risk: FileNames | null;
  guarded: FileNames | null;
  approved_by: string | null;
  /** The run whose held change this one only pushes, once a person approved it: it has no session and no trail. */
  approves: string | null;
  tests: { status: string | null; validation: Array<{ command: string; code: number | null; ms: number | null }> } | null;
  change_url: string | null;
  review: { rounds: number | null; last_verdict: string | null; limit: string | null };
  caveat: string | null;
  trail: TrailState;
}

export interface TrailRecord {
  v: number;
  ts: string;
  run_id: string;
  thread: string;
  repo: string;
  session: string;
  parent: string | null;
  agent: string | null;
  n: number;
  kind: "session" | "user" | "synthetic" | "assistant" | "tool" | "shell" | "idle" | "truncated" | string;
  [field: string]: unknown;
}

export interface TrailQuery {
  session?: string;
  kind?: string;
  q?: string;
  cursor?: string;
  limit?: number;
}

export interface TrailPage {
  records: TrailRecord[];
  next: string | null;
  trail: TrailState;
}

export interface SearchQuery {
  q: string;
  repo?: string;
  kind?: string;
  cursor?: string;
  limit?: number;
}

export interface SearchHit {
  run_id: string;
  ts: string;
  session: string;
  kind: string;
  name: string | null;
  n: number;
  snippet: string;
}

export interface SearchPage {
  hits: SearchHit[];
  next: string | null;
}

export type StepStage = "starting building" | "starting correcting" | "verifying" | "delivering";

export interface LiveView {
  runs: Array<{
    run_id: string;
    source: string;
    thread: string;
    repo: string;
    /** A project run's project; absent for a plain run. */
    project?: string;
    /** Every repository a project's run may change, its own first; absent for a plain run. */
    repos?: string[];
    /** The task's title, cut at 80 characters; null where agentd or the ledger has none. */
    title: string | null;
    /** The task's page at its source (an https URL), as the ledger has it. */
    thread_url: string | null;
    /** What the triager says the task is; null before its verdict. */
    type: "bug" | "feature" | "refactor" | "docs" | "chore" | null;
    phase: string | null;
    change: string | null;
    started_at: string | null;
    /** When its agents last did something (status.json's `last_activity_at`); null when it has none. */
    last_activity_at: string | null;
    cost_usd: number | null;
    step: StepStage | null;
    /** How many times the reviewer read the change; null where status.json does not say. */
    review_rounds: number | null;
    /** The lead session's number in its task; absent while the run has not handed off. */
    session?: number;
    /** Why a waiting run waits, in agentd's words; null for any other. */
    waiting: string | null;
    slot: number | null;
    agents: LiveAgent[];
    agents_more: number;
  }>;
  /** The runs the box takes at once (status.json's `capacity.slots`); null before agentd says it. */
  slots: number | null;
  /** What waits for its turn, the next one first, at most 16. */
  queue: Array<{ source: string; thread: string; repo: string; project?: string }>;
  /** What took a secret in the secrets proxy in the last minutes: its name, where it went and how often. Absent: the box has no proxy. */
  requests?: Array<{ secret: string; host: string; minute: string; count: number }>;
  /** The person's open sessions: that they are there, and nothing of them. */
  sessions?: Array<{ harness: string; repo?: string; project?: string; started_at: string }>;
  records: TrailRecord[];
  after: number;
  updated_at: string | null;
  /** Present only while abox owes a restart waiting for the runs in flight: the units, the server first; new runs wait. */
  restart_owed?: string[];
  /** Present only while agentd's last reload was refused: its words (`reload refused: …`); the values in force stay. */
  reload_refused?: string;
  /** The providers' words for `thread` and `change` (agentd's status); absent: the neutral ones. */
  words?: { sources: Record<string, { thread: string; threads: string }>; host?: { change: string; changes: string; short?: string } };
}

export interface LiveAgent {
  session: string;
  /** A lead's: its session's number in the task, once the run has handed off. */
  number?: number;
  agent: string | null;
  parent: string | null;
  model: string | null;
  state: "active" | "idle" | "done";
  started_at: string | null;
  cost_usd: number;
}

export interface UnitState {
  name: string;
  active_state: string;
  sub_state: string;
  since: string | null;
  /** A service at rest that its socket starts on use (a harness's): `inactive`, no problem ("idle (starts on use)"). */
  idle?: true;
}

export interface HealthView {
  generated_at: string;
  units: UnitState[];
  paused: boolean;
  /** On standby: when it began, the standby file's time (ISO); absent off standby. */
  standby_since?: string;
  agentd: {
    state: string;
    heartbeat: string | null;
    heartbeat_age_s: number | null;
    runs: Array<{ source: string; thread: string; repo: string; phase: string }>;
    error: string | null;
  };
  queue_len: number | null;
  rate_limit: { until: string; attempts: number; scope: string | null } | null;
  /** The default harness's server, the one agentd's runs connect to; `harness`: its id (absent: the box has none). */
  server: { url: string | null; version: string | null; pid: number | null; harness?: string };
  disk: { free_bytes: number | null; total_bytes: number | null };
  trails: { files: number; bytes: number; errors: number | null; max_bytes: number | null; oldest: string | null };
  models: Record<string, string> | null;
  /**
   * The models are the configuration's: agentd has not checked them, paused (its harness did not answer yet) or its
   * harness idle (it starts on use; agentd checks them at its first run).
   */
  models_unchecked?: boolean;
  model_problem: string | null;
  unpriced_models: string[];
  /** As `restart_owed` above. */
  restart_owed?: string[];
  reload_refused?: string;
  /** agentd's recent refusals of people not on the people list, newest first; present only when any. */
  refusals?: RefusalView[];
  warnings: string[];
}

/** A refusal: when, who (`source:id` as the source gave it), the name, and the source's thread id (text, never a link). */
export interface RefusalView {
  at: string;
  person: string;
  name: string;
  thread: string;
  repo?: string;
}

export interface OverviewDay {
  day: string;
  runs: number;
  delivered: number;
  blocked: number;
  cost_usd: number;
  input_tokens: number;
  output_tokens: number;
  /** The explorer's and the interpreter's spend that day (no run's: not in `cost_usd`; the index's `side_spend`). */
  side_cost_usd: number;
}

export interface OverviewView {
  days: number;
  from: string;
  to: string;
  series: OverviewDay[];
  totals: { runs: number; delivered: number; blocked: number; cost_usd: number; input_tokens: number; output_tokens: number };
  duration_s: { p50: number | null; p90: number | null };
  cost_by_model: Array<{ model: string; cost_usd: number; sessions: number }>;
  blocked_classes: Array<{ class: string; count: number }>;
  retried: number;
  /** Today's (UTC) spend against `limits.max_cost_per_day_usd`; a budget of 0 means no cap. */
  today: { day: string; spend_usd: number; budget_usd: number | null };
  /** agentd's `status.json` words: the contract it waits for (it starts no work), and what it says of its bindings. */
  waiting?: string;
  warnings?: string[];
}

export type StatsBy = "model" | "provider" | "role";

export interface StatsRow {
  key: string;
  runs: number;
  sessions: number;
  cost_usd: number;
  tokens: SessionTokens;
  unpriced: number;
  /** The median session's span in seconds (null when no session has one). */
  median_session_s: number | null;
}

export interface StepStats {
  step: string;
  count: number;
  failed: number;
  median_ms: number | null;
  p90_ms: number | null;
}

export interface StatsView {
  by: StatsBy;
  from: string;
  to: string;
  repo: string | null;
  rows: StatsRow[];
  /** The cost no session accounts for: runs that list no sessions and the sessions past a line's cap. */
  unitemised: { runs: number; cost_usd: number };
  steps: StepStats[];
}

export interface BoxIdentity {
  hostname: string;
  install_id: string | null;
}

export interface MetaView {
  version: string;
  port: number;
  box: BoxIdentity;
  retention: { trail_retention_days: number | null; trail_max_mb: number | null };
  index: { version: number; runs: number; trail_records: number; rebuilt: boolean };
  /** The installed extensions' web pages, the Settings tabs before the core's own. */
  pages: PageView[];
}

/** An extension's page (`/x/<id>/`): its title and the operations the UI's broker may ask for it. */
export interface PageView {
  id: string;
  title: string;
  ops: string[];
  /** The admin tree's harness's page (the summary's page.harness): it may write the box's harness's admin tree. */
  harness?: boolean;
  /** A release harness's page (the summary's page.own_harness): it may read its own harness's sign-in. */
  own_harness?: boolean;
  /** A harness's subscription provider (the summary's page.subscription): the one provider whose key its page may seal. */
  subscription?: string;
}

export interface SessionView {
  authenticated: boolean;
  expires_at: string | null;
  login_at: string | null;
  fresh_until: string | null;
}

/**
 * `POST /api/ops/<op>`: the result (200), a refusal (400, 403, 409, 502; stale login `error: "fresh_login"`), or
 * `202 {id, state: "running"}`, then poll `GET /api/ops/<id>` until `done`.
 */
export interface OpAnswer {
  id?: string;
  ok?: true;
  result?: unknown;
  error?: string;
  kind?: string;
  detail?: string;
  /** A refusal's next step in the web UI's words, when the box gives one. */
  hint?: string;
}

export interface OpSwitched {
  standby: boolean;
  file: string;
  /** When the standby began, the file's time (RFC 3339, UTC): standby.on's (a file already there is kept), or the one standby.off ended; absent when the box was not on standby. */
  since?: string;
}

export interface OpPoll {
  id: string;
  state: "running" | "done";
  timeout_s?: number;
  status?: number;
  answer?: OpAnswer;
}
