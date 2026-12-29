/**
 * Results of the ops about the harness (cli/internal/ops/harness.go, ask.go, model.go's model.show), its models and
 * the skills it reads, split from `ops-types.ts`.
 * Dependency-free like `types.ts`: only types.
 */

/**
 * `harness.show` (`HarnessShow`): the configuration's default harness ("": none) and the release's harnesses; `model`: an
 * installed one's default model (absent: none, so it runs nothing and is not made the default).
 */
export interface OpHarnessShow {
  default: string;
  harnesses: Array<{ id: string; name: string; installed: boolean; default: boolean; model?: string }>;
}

/**
 * `harness.signin` (`ops.HarnessSignin`): an installed harness's own sign-in, as `abox WORD status` says it. `signin`
 * false: it has no sign-in of its own (it uses provider keys) and nothing ran. `output`: what its status printed, masked,
 * at most 4 KiB (`truncated` when cut); `exit`: its exit code; `sealed`: the subscription provider's sealed key (by its
 * credential's name), which wins over a sign-in.
 */
export interface OpHarnessSignin {
  id: string;
  name: string;
  signin: boolean;
  output: string;
  truncated?: boolean;
  exit: number;
  sealed?: string;
}

/**
 * `harness.status` (`diag.HarnessStatus`): each installed harness, the default first; `checked`: the doctor's rows were
 * asked (`checks`), each harness's `checks` are its rows that are not ok. Read from the box's files and systemd: an
 * idle harness stays idle.
 */
export interface OpHarnessStatus {
  default: string;
  harnesses: OpHarnessState[];
  checked?: boolean;
}

/**
 * A unit and its state: active, idle (starts on use), inactive, failed, or missing (no unit file); `memory_bytes`: an
 * active unit's memory as systemd counts it, its children's too (absent when not known).
 */
export interface OpHarnessUnit {
  unit: string;
  state: string;
  memory_bytes?: number;
}

/** A role's model (`diag.StatusRole`); `key`: "sealed", "sign-in" or "missing" (none for one on the default). */
interface OpHarnessRole {
  role: string;
  ref?: string;
  variant?: string;
  uses_default?: boolean;
  key?: string;
}

/** One installed harness (`diag.HarnessState`); `credential` absent: no default model. */
export interface OpHarnessState {
  id: string;
  name: string;
  default: boolean;
  version: string;
  /** A package its manifest pins and the version installed ("": none); `pinned`: the installed one is the pin's. */
  pins: Array<{ name: string; version: string; installed: string; pinned: boolean }>;
  models: OpHarnessRole[];
  /** mode: "sign-in", "api-key", "keys" (providers named) or "none". */
  credential?: { mode: string; providers?: string[] };
  /**
   * On a sign-in, its end from the harness's own file (`diag.SigninEnd`): state "until" (ends_at ahead), "ended"
   * (ends_at past) or "none" (no file: not signed in); absent when not read or the file cannot tell.
   */
  signin?: { state: string; ends_at?: string };
  missing_keys: string[];
  service: OpHarnessUnit;
  /** The person's sessions' server. */
  server: OpHarnessUnit;
  sessions: number;
  runs: { running: number; ended_today: number; spend_today_usd: number };
  plugins: string[];
  mcp_servers: string[];
  /** Installed extensions that give the harnesses something but nothing for this one. */
  unwired: string[];
  /** The doctor's rows about it that are not ok (`DoctorCheck`'s shape: this file imports nothing). */
  checks?: Array<{ status: "ok" | "warn" | "plan" | "fail"; name: string; detail: string; harness?: string }>;
}

export interface OpModel {
  kind: string;
  ref: string;
  key_sealed: boolean;
  /** No key is sealed and the harness runs the provider on its own sign-in (status's "sign-in"). */
  sign_in?: boolean;
  found: boolean | null;
  price: string;
  input?: number;
  output?: number;
  notes?: string[];
  variants?: string[];
  context?: number;
}

export interface OpModels {
  models: OpModel[];
  has_default: boolean;
  has_small: boolean;
  /** The harness, by its extension's display name (the Models page's header). */
  harness?: string;
  /** The harness whose models these are, by its id (none on a box with no harness). */
  harness_id?: string;
  /** That harness is the box's default. */
  default?: boolean;
  /** One sentence for each installed extension with a model: what it spends is not counted. */
  cost_notice?: string;
}

/**
 * abox.ask_stream's answer, the harness's: its Markdown text, the model that answered, its cost or that it is unpriced; `masked`:
 * the values that looked like a key masked in the question on the box (none: 0).
 */
export interface OpAskAnswer {
  text: string;
  model: string;
  costUSD: number;
  unpriced: boolean;
  masked?: number;
  /** The changes the answer proposes (`ops.Proposal`): at most three, none when absent. */
  proposals?: OpProposal[];
}

/**
 * An answer's proposal (`ops.Proposal`): `op` and `args` are what its Review plans, then applies after a yes (never
 * with a step or a digest); `command` and `summary` are the model's words read by abox, untrusted: drawn as text only.
 */
export interface OpProposal {
  kind: "extension" | "model" | "harness" | "repository" | "skill";
  command: string;
  op: string;
  args: Record<string, unknown>;
  summary: string;
}

/** skills.write's plan step (`ops.SkillsPlanned`): what each skill becomes, and the digest its apply needs. */
export interface OpSkillsPlanned {
  digest: string;
  skills: OpSkillPlanned[];
  /** Every skill is the one the box holds and none is removed: a proposal's Review offers no save. */
  unchanged?: boolean;
}

/** A skill's plan: an added one's files whole, a replaced one's files and its unified diff, a removed one's name. */
interface OpSkillPlanned {
  name: string;
  action: "add" | "replace" | "remove";
  files?: OpSkillFileText[];
  diff?: string[];
}

/** A file of a skill: its text, or that it is not text and its size. */
interface OpSkillFileText {
  path: string;
  text?: string;
  binary?: boolean;
  bytes?: number;
}

/** skills.state: the box's skills store. owner: "admin" or "ext:ID"; in_sync: the disk holds what abox wrote. */
export interface OpSkill {
  name: string;
  owner: string;
  source: string;
  description: string;
  files: Record<string, string>;
  in_sync: boolean;
}

export interface OpSkillsState {
  dir: string;
  digest: string;
  skills: OpSkill[];
}
