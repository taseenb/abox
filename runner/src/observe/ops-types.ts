/** Results of the admin helper's operations (Settings, configuration); `types.ts` re-exports them. Types only, no import. */

/** A credential's last probe (`box.ProbeRecord`): what the probe said, never a value. */
export interface ProbeRecord {
  at: string;
  /** null: abox cannot test this credential (`verdict: "untestable"`). */
  ok: boolean | null;
  verdict: string;
  login?: string;
  expires?: string;
  expires_in_days?: number;
  app?: string;
  repos?: Array<{ slug: string; state: string }>;
  note?: string;
}

export interface OpCredential {
  name: string;
  label: string;
  sealed: boolean;
  file?: string;
  owner?: string;
  size?: number;
  provider?: string;
  unused?: boolean;
  /** An extension's credential its options leave unused: the options, "auth app". */
  not_used?: string;
  /** An extension's credential: the command that seals it. */
  seal?: string;
  /** The command that connects its extension, when the credential its options use is not sealed yet: a state, not a failure. */
  not_connected?: string;
  probe?: ProbeRecord;
}

/** repos.host: the box's connection to its repo host, as the repo host's own command shows it (cli/internal/repoflow/hostview.go). */
export interface OpHostView {
  host: string;
  title: string;
  connected: boolean;
  mode?: string;
  login?: string;
  /** state: sealed, missing or refused (why: the host's words). */
  credential?: { name: string; state: string; why?: string };
  /** One row per configured repository: level ok, warn or fail, text in the provider's words; slug "" for the rest. */
  repos: Array<{ slug: string; level: string; text: string }>;
  /** The command that connects the box, when it is not connected. */
  setup?: string;
}

export interface OpAuthStatus {
  credentials: OpCredential[];
  key_mode?: string;
}

export interface OpProvider {
  id: string;
  credential: string;
  sealed: boolean;
  /** No key is sealed and the harness runs the provider on its own sign-in: no key is missing. */
  sign_in?: boolean;
  users: string[];
  env_names: string[];
  legacy?: boolean;
  testable: boolean;
  probe?: ProbeRecord;
}

export interface OpProviders {
  providers: OpProvider[];
}

export interface OpLoggedIn {
  sealed: boolean;
  probe?: ProbeRecord;
  applied: boolean;
  restarted: string[];
}

export interface OpRemoved {
  removed: boolean;
}

/** `model.set` (`ModelSet`): `key_sealed` false means the model is set but cannot run until its provider has a key. */
export interface OpModelSet {
  target: "default" | "small" | "abox" | "role";
  role?: string;
  ref: string;
  found: boolean | null;
  price: string;
  key_sealed: boolean;
  applied: boolean;
  plan?: OpPlan;
}

interface OpProblem {
  path: string;
  message: string;
}

interface OpPlanLayerChange {
  op: "+" | "~" | "-";
  kind: string;
  name: string;
}

/** One prompt's change (`apply.PlanPrompt`): the text diff (≤ 60 lines, `more` the rest); `base_only`: only its default changed. */
interface OpPlanPrompt {
  op: "+" | "~" | "-";
  name: string;
  base_only?: boolean;
  diff: string[];
  more: number;
}

/** A plan's extension line (`ext.Change`): why says what changed. */
interface OpExtChange {
  id: string;
  action: "install" | "update" | "remove";
  version: string;
  why?: string;
  lines: string[];
}

/**
 * One core unit's action in a plan: restart, a restart owed to the runs in flight, reload, or nothing; `why`: the inputs
 * that changed. The CLI's line is `UnitAction.Line` (cli/internal/apply/coreunits.go).
 */
export interface OpPlanUnit {
  unit: string;
  action: "restart" | "reload" | "owed" | "none";
  why: string[];
  runs?: number;
}

/** A harness's section of the plan (apply.PlanHarness). */
export type OpPlanHarness = { id: string; state: "new" | "unchanged" | "changed" | "invalid" | ""; dir: string; lines: string[]; diff: string[]; more: number; problems: string[] };

export interface OpPlan {
  source: string;
  base_digest: string;
  digest?: string;
  valid: boolean;
  problems: OpProblem[];
  deployed?: string;
  state?: "new" | "identical" | "layout-only" | "changed";
  diff: string[];
  repos: { added: string[]; removed: string[] };
  projects: { added: string[]; removed: string[]; changed: string[] };
  visibility?: { public: string[]; private: string[] };
  admin?: { source: string; present: boolean; changes: OpPlanLayerChange[] };
  prompts?: { source: string; present: boolean; changes: OpPlanPrompt[]; warnings: string[] };
  /** The default harness's section: what its render would do to its config folder; id "" when it has none. */
  harness: OpPlanHarness;
  /** The other harnesses' sections, the configuration's beside its default (none: absent). */
  harnesses?: OpPlanHarness[];
  slots?: { from: number; to: number };
  /** What the apply does to each core unit (systemd/core.json), the units the runs use first (apply.UnitAction). */
  units: OpPlanUnit[];
  extensions: OpExtChange[];
  extension_errors?: string[];
}

interface OpRepoProbe {
  slug: string;
  base: string;
  probed: boolean;
  visibility?: string;
}

/** A repository a project edit takes from another project (`moves acme/api from tools to shop`). */
interface OpProjectMove { repo: string; from: string; to: string }

export interface OpPlanned {
  plan: OpPlan;
  digest: string;
  repo?: OpRepoProbe;
  consent?: OpConsent;
  deletes?: string[];
  moves?: OpProjectMove[]; // projects.set with move: the repositories it takes from other projects
  warnings?: string[]; // what the plan keeps that the box doubts: ext.add's model its harness's catalog lacks
  unchanged?: boolean; // the edit leaves the admin's file as it is: a proposal's Review offers no apply
}

export interface OpConfigApplied {
  plan: OpPlan;
  applied: boolean;
  restarted: string[];
  backup?: string;
  deployed_backup?: string;
  repo?: OpRepoProbe;
  deleted?: string[];
  moves?: OpProjectMove[];
  extensions_failed?: string[];
}

export interface OpConfigRead {
  doc: unknown;
  text: string;
  digest: string;
  file: string;
  mtime: string;
  limit_defaults: Array<{ key: string; default: number | string | boolean }>;
}

export interface OpConfigValid {
  valid: boolean;
  problems: OpProblem[];
  rendered: boolean;
}

export interface OpConfigBackup {
  stamp: string;
  bytes: number;
  digest: string;
}

export interface OpCandidates {
  repos: Array<{ slug: string; default_branch: string; private: boolean; managed: boolean }>;
  truncated: boolean;
  notes?: string[];
}

export interface OpInspected {
  slug: string;
  default_branch: string;
  visibility: string;
  empty?: boolean;
  proposal: { stacks: string[]; setup: string[]; test: string[]; needs: string[]; pins: boolean };
  /** The extension that would install its pinned runtimes, when none installed does. */
  preparer?: string;
}

/** One value of a repository (`secret.list`): never its value. */
export interface OpValue {
  repo: string;
  name: string;
  class: "secret" | "plain";
  hosts?: string[];
  created_at: string;
  updated_at: string;
}

export interface OpValues {
  values: OpValue[];
}

export interface OpValuesPut {
  repo: string;
  put: Array<{ name: string; class: string; hosts?: string[]; replaced: boolean; masked: boolean }>;
  skipped: Array<{ name: string; why: string }>;
  warnings: string[];
  proxy_restarted: boolean;
}

/** `config.deployed`: the configuration the box runs (state `new` when never applied) and the admin's file against it. */
export interface OpConfigDeployed {
  text: string;
  digest: string;
  file: string;
  mtime: string;
  state: "new" | "identical" | "layout-only" | "changed";
  diff: string[];
}

/** `secret.import`'s plan step: each variable's suggestion (never its value), unreadable lines, the apply's digest. */
export interface OpImportPlan {
  repo: string;
  entries: OpImportEntry[];
  problems: Array<{ line: number; name?: string; problem: string }>;
  digest: string;
}

export interface OpImportEntry {
  name: string;
  line: number;
  class: "secret" | "plain" | "skip";
  hosts?: string[];
  reason: string;
  hard: boolean;
  replaces: boolean;
}

export interface OpValuesRemoved {
  repo: string;
  removed: string[];
  proxy_restarted: boolean;
}

export interface OpExtOption {
  type: string;
  enum?: unknown[];
  default?: unknown;
  description: string;
  format?: string;
  properties?: Record<string, OpExtOption>;
  required?: string[];
  distinct?: boolean;
}

/** An extension's risk level (`ext.Risk`): the highest of its reasons; only elevated and root-equivalent ones are listed. */
export type OpRiskLevel = "low" | "elevated" | "root-equivalent";
export interface OpRisk {
  level: OpRiskLevel;
  reasons: Array<{ level: OpRiskLevel; text: string }>;
}

export interface OpExtSource {
  kind: "dir" | "zip" | "git";
  location: string;
  ref?: string;
  commit?: string;
  path?: string;
  digest: string;
  added_at: string;
  via?: "cli" | "web";
}

export interface OpExtStatus {
  extensions: Array<{
    id: string;
    installed: boolean;
    version?: string;
    status?: string;
    units?: Array<{ name: string; user?: boolean; state: string; idle?: boolean }>; // idle: at rest, it starts on use
    health?: { check: string; ok: boolean; detail?: string; idle?: boolean };
    /** A removed extension's remnant (status "removed"): what a purge deletes (kinds data-dir, image, credential). */
    kept?: Array<{ kind: string; key: string }>;
    /** What stays on the box by decision, the journal's never entries (kinds dir, subids, folder). */
    left?: Array<{ kind: string; key: string }>;
    risk?: OpRisk;
    /** Each contract it provides and its socket, /run/abox-svc/SLUG/ID.sock. */
    provides?: Array<{ contract: string; socket: string }>;
    /** The tree the last update replaced, kept for ext.update with back (kept_at: RFC 3339). */
    previous?: { version: string; kept_at?: string };
    ok: boolean;
  }>;
  ok: boolean;
}

interface OpTextDiff {
  path: string;
  kind: string;
  change: "added" | "removed" | "changed";
  diff: string[];
  review?: string;
}

export interface OpConsentDiff {
  from_version: string;
  from_digest: string;
  manifest: string[];
  texts: OpTextDiff[];
  /** review: why a person cannot review the new file (over 256 KiB, a line of N characters), absent when they can. */
  files: Array<{ path: string; change: "added" | "removed" | "changed"; old_bytes: number; new_bytes: number; review?: string }>;
  service_network: { old: boolean; new: boolean };
  risk_from?: OpRiskLevel;
  /** The contracts the new tree provides that the installed one did not, and the reverse. */
  contracts: OpContractChange[];
  drops: string[];
}

interface OpContractChange {
  change: "added" | "removed";
  kind: "provides";
  contract: string;
}

/**
 * The consent material of a staged tree (`extflow.Consent`): a refusal is ok false with its problems; an update's
 * carries its diff, or unchanged. Every string from the source is untrusted: it is drawn as text, never as markup.
 */
export interface OpConsentOption {
  name: string;
  type: string;
  description: string;
  enum?: unknown[];
}

export interface OpConsent {
  ok: boolean;
  problems?: string[];
  id?: string;
  version?: string;
  name?: string;
  description?: string;
  source?: { kind: string; location: string; ref?: string; commit?: string; path?: string };
  digest?: string;
  staged?: string;
  files?: number;
  bytes?: number;
  /** The tree's level: a root-equivalent one's apply needs its id entered and `allow_root_equivalent`. */
  risk?: OpRisk;
  provides?: string[]; // each contract it provides, with its risk text: "trigger@1: can start agent runs"
  consumes?: string[]; // each core contract it consumes, with its risk text: "run-state@1: reads the box's runs: ..."
  as_root?: OpConsentAsRoot;
  agents?: OpConsentAgents;
  /** Its web page in Settings: the operations it may ask, and those asked of a fresh login only. */
  page?: { ops: string[]; sensitive: string[] };
  /** Its icon (`extflow.ConsentIcon`): the file, its size, and the image as a data URL (absent: none). */
  icon?: { path: string; bytes: number; data?: string };
  /** What it provides, uses and defines, the providers it adds, and the providers to choose. */
  texts?: OpConsentText[];
  others?: OpConsentFile[];
  /** What this box changes about the extension (a resolver on its loopback: no names for a networked one). */
  warnings?: string[];
  /** A stage's options still to fill (`extflow.ToFill`): the manifest's with no default; the stage dialog asks for them. */
  options?: OpConsentOption[];
  /** ext.update with back: "back to VERSION (the tree kept from before the update of DATE)". */
  back?: string;
  plan?: OpPlan;
  diff?: OpConsentDiff;
  unchanged?: boolean;
}

interface OpConsentAsRoot {
  packages: string[];
  units: Array<{ name: string; user: string }>;
  units_network: boolean;
  hooks: string[];
  files: string[];
  data: string[];
  credentials: string[];
}

interface OpConsentAgents {
  path: string[];
  env: string[];
  dirs: string[];
  prepare: string[];
  skills: string[];
  units: string[];
  /** The data hooks of folders in the agents' home (as_root.hooks: the others); absent when none. */
  hooks?: string[];
}

/** review: why a person cannot review the file; absent when they can. */
interface OpConsentText {
  path: string;
  kind: string;
  text: string;
  review?: string;
}

export interface OpConsentFile {
  path: string;
  bytes: number;
  text: boolean;
  review?: string;
}

interface OpPiece {
  kind: string;
  name: string;
  origin: string;
  state?: string;
}

export interface OpPieces {
  source: string;
  deployed: string;
  pieces: OpPiece[];
  problems: string[];
}

export interface OpPieceText {
  kind: string;
  name: string;
  path: string;
  exists: boolean;
  text: string;
  bytes: number;
}

export type * from "./ops-types-projects.js";
export type * from "./ops-types-prompts.js";
export type * from "./ops-types-sync.js";
export type * from "./ops-types-ext.js";
export type * from "./ops-types-harness.js";
export type * from "./ops-types-logs.js";
export type * from "./ops-ext.js";
