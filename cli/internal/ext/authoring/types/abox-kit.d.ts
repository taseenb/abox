// The types of abox's page kit (web/public/kit/abox.js, served at /kit/abox.js): the global `abox` an extension's page
// gets once it loads the kit. For a page's `// @ts-check`.

interface AboxError extends Error {
  name: "AboxError";
  /** "refused" (not declared, or not this page's), "fresh-login", "unauthorized", "rate-limited", "unreachable", "http", "unframed". */
  kind: string;
  status?: number;
}

/** A child `abox.ui` appends: a node or text; null and undefined are left out. */
type AboxChild = Node | string | null | undefined;

/** The markup the pages repeat, on the kit's classes (/kit/abox.css, /kit/icons.css). */
interface AboxUI {
  /** An element: `props` set on it (className, textContent, onclick...), then its children appended. */
  el<K extends keyof HTMLElementTagNameMap>(tag: K, props?: Record<string, unknown>, ...children: AboxChild[]): HTMLElementTagNameMap[K];
  el(tag: string, props?: Record<string, unknown>, ...children: AboxChild[]): HTMLElement;
  /** The kit's icon: `<span class="icon" data-icon="KIND">` (icons.css names the kinds). */
  icon(kind: string): HTMLSpanElement;
  /** A state: its tone's icon, then its words (`<span class="status TONE">`). */
  status(text: string, tone?: "ok" | "warn" | "error" | "info" | "running" | "paused" | ""): HTMLSpanElement;
  /** A row of a `<ul class="list">`: the label as its title (a node goes in as it is), then each cell (text: a `.value`). */
  row(label: string | Node, ...cells: AboxChild[]): HTMLLIElement;
  /** A section: its header (the kind's icon, the title as an h2 with this id, a line, the actions), then its body. */
  section(id: string, kind: string, title: string, line: (Node | string)[], actions: Node[], ...body: AboxChild[]): HTMLElement;
  /** A `type="button"` button that calls `onclick`; `size` is its class ("xs" unless given). */
  button(text: string, onclick: (event: MouseEvent) => unknown, size?: string): HTMLButtonElement;
  /** An error the page could not avoid: `<p class="alert error">`. */
  failed(text: string): HTMLParagraphElement;
  /**
   * A command to run on the box, in a box with a Copy button (`<div class="command">`): the button copies the text
   * shown (`abox.copy`) and says Copied; a copy that fails selects the text instead.
   */
  command(text: string): HTMLDivElement;
}

interface AboxKit {
  /** Asks for one of abox's reads the page's manifest declares (`web.ops`); resolves to its answer, typed. */
  op<K extends keyof AboxReads>(name: K, args?: Record<string, unknown>): Promise<AboxReads[K]>;
  /** A harness's page: plans one of the harness's writes (`step: "plan"`); resolves to the plan and its digest. */
  op<K extends keyof AboxPlannedWrites>(name: K, args: Record<string, unknown> & { step: "plan" }): Promise<AboxPlannedWrite>;
  /** A harness's page: applies a planned write (`step: "apply"` with the plan's `digest`); resolves to what it did. */
  op<K extends keyof AboxPlannedWrites>(name: K, args: Record<string, unknown> & { step: "apply"; digest: string }): Promise<AboxAppliedWrite>;
  /**
   * A harness's page: seals its own subscription provider's key (`id`: the provider its manifest's
   * `subscription.provider` names; the box refuses another). Sensitive: it needs a login of the last 10 minutes.
   */
  op<K extends keyof AboxSubscriptionWrites>(name: K, args: { id: string; key: string; test?: boolean }): Promise<AboxSubscriptionWrites[K]>;
  /** Asks the admin helper for an operation the page's manifest declares (`web.ops`); resolves to its result. */
  op<T = unknown>(name: string, args?: Record<string, unknown>): Promise<T>;
  /** The operation this page came back with from a hand-off (`?op=`), or null. */
  readonly returned: string | null;
  /** Waits for the operation `returned` names; resolves to its result. */
  poll<T = unknown>(id: string): Promise<T>;
  /** Begins a declared hand-off: the whole window goes to the other site, then back to this page with `?op=`. */
  handoff(name: string, args?: Record<string, unknown>): Promise<unknown>;
  /**
   * Asks the UI to open an https link (no user or password in it) in a new tab: a dialog names its host, and the UI
   * opens it on the admin's click (`noopener,noreferrer`). Resolves to whether it opened; one link at a time.
   */
  openLink(url: string): Promise<{ opened: boolean }>;
  /**
   * Asks the UI to copy one line of text to the clipboard (the page's frame cannot): only on the admin's click, never
   * more than one line, a control character or more than 1000 characters. Resolves to whether it copied.
   */
  copy(text: string): Promise<{ copied: boolean }>;
  /** The UI's theme. */
  theme(): "light" | "dark";
  /** Called with the theme whenever the UI's changes. */
  onTheme(listener: (theme: "light" | "dark") => void): void;
  /** The markup helpers. */
  readonly ui: AboxUI;
}

declare const abox: AboxKit;

/**
 * The answer of each of abox's reads a page may declare, by its name: `abox.op("ext.status")` resolves to an
 * AboxExtStatus. Copied from the web's own types (runner/src/observe/ops-types.ts, ops-ext.ts), `Op` named `Abox`;
 * web/kit/reads.check.ts holds them equal.
 */
interface AboxReads {
  "auth.status": AboxAuthStatus;
  "backup.status": AboxBackupStatus;
  "ext.list": AboxExtensions;
  "ext.status": AboxExtStatus;
  "harness.files_list": AboxPieces;
  "harness.files_read": AboxPieceText;
  "harness.signin": AboxHarnessSignin;
  "harness.status": AboxHarnessStatus;
  "model.show": AboxModels;
  "provider.list": AboxProviders;
  "repos.host": AboxHostView;
  "repos.list": AboxRepos;
}

/**
 * The two-step writes a harness's page may declare (its own harness's admin tree). Their answers are the config apply's
 * own plan and result (the web's OpPlanned, OpConfigApplied); the kit types the part a page reads, which
 * web/kit/reads.check.ts holds to be theirs.
 */
interface AboxPlannedWrites {
  "harness.files_remove": true;
  "harness.files_write": true;
}

/**
 * The one write a harness's page may ask for its own subscription provider only: sealing that provider's API key,
 * which wins over the harness's sign-in. The box refuses it from any other page, and for any other provider.
 */
interface AboxSubscriptionWrites {
  "provider.login": AboxLoggedIn;
}

/** provider.login: the key is sealed; `probe` is its test (when asked); `applied` and `restarted`: the units it restarted. */
interface AboxLoggedIn {
  sealed: boolean;
  probe?: AboxProbeRecord;
  applied: boolean;
  restarted: string[];
}

/** A planned write: its plan (valid, the problems, the lines it changes) and the digest its apply takes ("" when invalid). */
interface AboxPlannedWrite {
  digest: string;
  plan: { valid: boolean; problems: Array<{ path: string; message: string }>; diff: string[] };
}

/** An applied write: whether it applied, and the units it restarted. */
interface AboxAppliedWrite {
  applied: boolean;
  restarted: string[];
}

/**
 * harness.signin: an installed harness's own sign-in, as `abox WORD status` says it. `signin` false: it has no sign-in
 * of its own (it uses provider keys) and nothing ran. `output`: what its status printed, masked, at most 4 KiB
 * (`truncated` when cut); `exit`: its exit code; `sealed`: the subscription provider's sealed key (by its credential's
 * name), which wins over a sign-in.
 */
interface AboxHarnessSignin {
  id: string;
  name: string;
  signin: boolean;
  output: string;
  truncated?: boolean;
  exit: number;
  sealed?: string;
}

/** harness.status: each installed harness (`{id}`: that one), the default first; read from files and systemd only. */
interface AboxHarnessStatus {
  default: string;
  harnesses: AboxHarnessState[];
  checked?: boolean;
}

/**
 * A unit and its state: active, idle (starts on use), inactive, failed, or missing (no unit file); `memory_bytes`: an
 * active unit's memory as systemd counts it, its children's too (absent when not known).
 */
interface AboxHarnessUnit {
  unit: string;
  state: string;
  memory_bytes?: number;
}

/** A role's model; `key`: "sealed", "sign-in" or "missing" (none for one on the default). */
interface AboxHarnessRole {
  role: string;
  ref?: string;
  variant?: string;
  uses_default?: boolean;
  key?: string;
}

/** One installed harness; `credential` absent: no default model. */
interface AboxHarnessState {
  id: string;
  name: string;
  default: boolean;
  version: string;
  /** A package its manifest pins and the version installed ("": none); `pinned`: the installed one is the pin's. */
  pins: Array<{ name: string; version: string; installed: string; pinned: boolean }>;
  models: AboxHarnessRole[];
  /** mode: "sign-in", "api-key", "keys" (providers named) or "none". */
  credential?: { mode: string; providers?: string[] };
  /**
   * On a sign-in, its end from the harness's own file: state "until" (ends_at ahead), "ended" (ends_at past) or "none"
   * (no file: not signed in); absent when not read or the file cannot tell.
   */
  signin?: { state: string; ends_at?: string };
  missing_keys: string[];
  service: AboxHarnessUnit;
  /** The person's sessions' server. */
  server: AboxHarnessUnit;
  sessions: number;
  runs: { running: number; ended_today: number; spend_today_usd: number };
  plugins: string[];
  mcp_servers: string[];
  /** Installed extensions that give the harnesses something but nothing for this one. */
  unwired: string[];
  /** The doctor's rows about it that are not ok. */
  checks?: Array<{ status: "ok" | "warn" | "plan" | "fail"; name: string; detail: string; harness?: string }>;
}

/** repos.host: the box's connection to its repo host, as the repo host's own command shows it. */
interface AboxHostView {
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

/** A credential's last probe (`box.ProbeRecord`): what the probe said, never a value. */
interface AboxProbeRecord {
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

interface AboxCredential {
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
  probe?: AboxProbeRecord;
}

interface AboxAuthStatus {
  credentials: AboxCredential[];
  key_mode?: string;
}

interface AboxProvider {
  id: string;
  credential: string;
  sealed: boolean;
  /** No key is sealed and the harness runs the provider on its own sign-in: no key is missing. */
  sign_in?: boolean;
  users: string[];
  env_names: string[];
  legacy?: boolean;
  testable: boolean;
  probe?: AboxProbeRecord;
}

interface AboxProviders {
  providers: AboxProvider[];
}

interface AboxModel {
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

interface AboxModels {
  models: AboxModel[];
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

interface AboxRepo {
  slug: string;
  entry: {
    slug: string;
    base?: string;
    setup?: string[];
    test?: string[];
    timeout_min?: number;
    enabled?: boolean;
    max_parallel_runs?: number;
    /** The harness its runs start on, absent when it names none (its project's, else the default). */
    harness?: string;
    /** agentd's keys, each absent when not set (agentd's default): a hint on a new issue (on), */
    new_thread_hint?: boolean;
    /** a bare command plans first (off; a project's value wins), the plan kept at delivery (on), */
    plan_first?: boolean;
    keep_plan?: boolean;
    /** the plan's folder (`plans`), the lead's context at which it hands off (300,000; a project's value wins). */
    plan_folder?: string;
    handoff_tokens?: number;
  };
  values: number;
  deployed: boolean;
  visibility?: string;
  /** The project the repository is in (projects[]), absent when none. */
  project?: string;
}

interface AboxRepos {
  file: string;
  repos: AboxRepo[];
}

interface AboxExtOption {
  type: string;
  enum?: unknown[];
  default?: unknown;
  description: string;
  format?: string;
  properties?: Record<string, AboxExtOption>;
  required?: string[];
  distinct?: boolean;
}

/** An extension's risk level (`ext.Risk`): the highest of its reasons; only elevated and root-equivalent ones are listed. */
type AboxRiskLevel = "low" | "elevated" | "root-equivalent";
interface AboxRisk {
  level: AboxRiskLevel;
  reasons: Array<{ level: AboxRiskLevel; text: string }>;
}

interface AboxExtSource {
  kind: "dir" | "zip" | "git";
  location: string;
  ref?: string;
  commit?: string;
  path?: string;
  digest: string;
  added_at: string;
  via?: "cli" | "web";
}

interface AboxExtStatus {
  extensions: Array<{
    id: string;
    installed: boolean;
    version?: string;
    status?: string;
    /** idle: a harness's service at rest, inactive while its socket listens (it starts on use). */
    units?: Array<{ name: string; user?: boolean; state: string; idle?: boolean }>;
    /** idle: not asked, its provider at rest (asking would start it). */
    health?: { check: string; ok: boolean; detail?: string; idle?: boolean };
    /** A removed extension's remnant (status "removed"): what a purge deletes (kinds data-dir, image, credential). */
    kept?: Array<{ kind: string; key: string }>;
    /** What stays on the box by decision, the journal's never entries (kinds dir, subids, folder). */
    left?: Array<{ kind: string; key: string }>;
    risk?: AboxRisk;
    /** Each contract it provides and its socket, /run/abox-svc/SLUG/ID.sock. */
    provides?: Array<{ contract: string; socket: string }>;
    /** The tree the last update replaced, kept for ext.update with back (kept_at: RFC 3339). */
    previous?: { version: string; kept_at?: string };
    ok: boolean;
  }>;
  ok: boolean;
}

/** `ext.list`: the catalog's extensions and the admin's file they are configured in. */
interface AboxExtensions {
  file: string;
  extensions: AboxExtension[];
}

interface AboxExtension {
  id: string;
  name: string;
  description: string;
  version: string;
  requires?: string[];
  installed?: string;
  status?: string;
  configured: boolean | null;
  origin: "abox" | "outside";
  source?: AboxExtSource;
  problem?: string;
  latest?: string;
  /** Its manifest has a data hook (data.backup or data.restore): ext.backup and ext.restore work on it. */
  data?: boolean;
  /** Its manifest's level (absent: a broken one whose manifest does not load). */
  risk?: AboxRisk;
  /** The contracts its manifest provides, sorted (absent: none). */
  provides?: string[];
  options: Record<string, AboxExtOption>;
  config?: Record<string, unknown>;
  /** Its icon, a 256 × 256 PNG as a data URL (`data:image/png;base64,…`); absent: none (the kind's icon instead). */
  icon?: string;
  /** An installed extension's ops a person may run (its callbacks left out); absent: none. */
  ops?: AboxExtOp[];
}

/** An op's argument as its manifest declares it (`ext.OpArg`); a secret is sent only in the op's arguments, never shown. */
interface AboxExtOpArg {
  type: "string" | "number" | "boolean" | "secret";
  description: string;
  enum?: string[];
  /** A regular expression the value matches (the box checks it again). */
  pattern?: string;
  /** The value's longest length, in bytes. */
  max_len?: number;
}

/** One op an admin may ask (`POST /api/ops` with its name, ID.NAME). */
interface AboxExtOp {
  name: string;
  summary: string;
  /** It changes the box: the web asks to confirm it. */
  write: boolean;
  /** It needs a fresh login (the server answers `fresh-login` otherwise). */
  sensitive: boolean;
  /** It begins a browser hand-off: asked with `return_path`, it answers the flow `/handoff/new?flow=` continues. */
  handoff: boolean;
  args: Record<string, AboxExtOpArg>;
}

interface AboxPiece {
  kind: string;
  name: string;
  origin: string;
  state?: string;
}

interface AboxPieces {
  source: string;
  deployed: string;
  pieces: AboxPiece[];
  problems: string[];
}

interface AboxPieceText {
  kind: string;
  name: string;
  path: string;
  exists: boolean;
  text: string;
  bytes: number;
}

/** `backup.status`: the newest whole-box archive in `dir` (null: none yet) and whether the nightly backup is on. */
interface AboxBackupStatus {
  scheduled: boolean;
  dir: string;
  last: {
    name: string;
    /** The archive's mtime; `age_h` its age in whole hours, as the doctor reads it. */
    at: string;
    age_h: number;
    bytes: number;
    parts: string[];
    /** Why its manifest could not be read (`parts` is then empty). */
    problem?: string;
  } | null;
}
