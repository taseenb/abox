// The types of an abox extension's entry (main.ts), printed by `abox ext types`. Import them with
// `import type { Ops } from "abox:ext"`: Node erases the import, so the box needs nothing of this file. The page kit's
// global `abox` (a page's script) follows this module.
//
// abox's runner imports main.ts and calls the export a declaration with no command names, as the extension's own
// account, in its sandbox: ops.NAME for ops.NAME, services.NAME for services.NAME, checks.NAME for a check's name,
// backup and restore for data.backup and data.restore set to true.
declare module "abox:ext" {
  /** The box's facts an op gets, set when it is called from the box's web (a hand-off's op), else absent. */
  export interface BoxFacts {
    /** The web's origin the admin opened, https://HOST:PORT. */
    web_origin?: string;
    /** Where the browser returns after a hand-off: web_origin + /api/handoff/callback. */
    callback_url?: string;
  }

  /** What every export gets (Options: the extension's options, typed by the author; by default each value unknown). */
  export interface Ctx<Options = Record<string, unknown>> {
    /** Writes one line to stderr (an op's: the admin's terminal; a service's: its journal). */
    log(line: string): void;
    /** The extension's options: an op's from its request, every other kind's from ABOX_EXT_OPTIONS; {} when none. */
    options: Options;
    /** A copy of the process's environment: what abox gives the kind (a hook's and a check's ABOX_EXT_ID, ABOX_HOOK…). */
    env: Record<string, string | undefined>;
    /** The box's facts: an op's from its request (BoxFacts), {} for every other kind. */
    box: BoxFacts;
  }

  /** An op's request: its arguments (checked against its args), the extension's options, the box's facts. */
  export interface OpRequest<Args = Record<string, unknown>, Options = Record<string, unknown>> {
    args: Args;
    options: Options;
    box: BoxFacts;
  }

  /** An op's whole answer: result, and the effects abox checks against the op's seals and sets (seal, set), or a
   * browser form (handoff). */
  export interface OpAnswer {
    result?: unknown;
    seal?: Record<string, string>;
    set?: Record<string, unknown>;
    handoff?: { action: string; fields: Record<string, string>; keep?: unknown };
  }

  /**
   * The result of the op named `test`, which checks the extension's credentials: one TestPart for each credential, by a
   * name of its own. The install runs it on a credential that `--credential` gives, before it seals it.
   */
  export interface TestResult {
    /** false: the test failed. */
    ok?: boolean;
    /** Why the test failed as a whole. */
    error?: string;
    /** As a part's, for a test of one credential that names no part. */
    rejected?: boolean;
    [part: string]: TestPart | boolean | string | undefined;
  }
  export interface TestPart {
    ok?: boolean;
    /** What the credential is ("classic token"), printed when the test passes. */
    kind?: string;
    /** Why this part failed. */
    error?: string;
    /** What the admin should look at, though the test passes. */
    warning?: string;
    /** The service refuses the credential itself, or it cannot be read: the install does not seal it. Never for no
     * network, a rate limit or a missing permission. */
    rejected?: boolean;
    /** Why the op did not test this credential ("not used"). When every part has one, the install seals without a test. */
    status?: string;
  }

  export interface OpCtx<Options = Record<string, unknown>> extends Ctx<Options> {
    /** The answer as given (seal, set, handoff): return ctx.answer({...}); anything else returned is the result. */
    answer(whole: OpAnswer): unknown;
  }

  /** An op: returns its result (or ctx.answer(...)) or throws: the message is the admin's, the op fails. */
  export type Op<Args = Record<string, unknown>, Options = Record<string, unknown>> =
    (request: OpRequest<Args, Options>, ctx: OpCtx<Options>) => unknown;

  /** The result of a read a setup's show step names (setup.choices[].steps[].show), printed by the CLI. */
  export interface SetupShow {
    /** The lines printed, in order. */
    lines: string[];
    /** A link printed after the lines, its label first. */
    link?: { label: string; url: string };
    /** The line that asks for Enter before the next step ("Press Enter once the App is installed"). */
    wait?: string;
  }

  export interface ServiceCtx<Options = Record<string, unknown>> extends Ctx<Options> {
    /** Aborted when systemd stops the service (SIGTERM): finish and return. */
    signal: AbortSignal;
  }

  /** A service: runs until it returns (a oneshot's work) or its signal aborts. */
  export type Service<Options = Record<string, unknown>> = (ctx: ServiceCtx<Options>) => unknown;

  /** A check: true passes; a string is the failure and {warn} a warning, each shown by abox doctor. */
  export type Check<Options = Record<string, unknown>> = (ctx: Ctx<Options>) => CheckVerdict | Promise<CheckVerdict>;
  export type CheckVerdict = true | string | { warn: string };

  export interface HookCtx<Options = Record<string, unknown>> extends Ctx<Options> {
    /** The hook's arguments: the directory a backup writes into, or a restore reads from. */
    args: string[];
  }

  /** A data hook (backup, restore): returns when done, throws on a failure. Its env has ABOX_HOOK (backup, restore). */
  export type Hook<Options = Record<string, unknown>> = (ctx: HookCtx<Options>) => unknown;

  /**
   * A release harness's export (an agent-harness@1 provider's render, smoke, catalog and models): a function of the
   * entry that abox's core calls by its name through the runner (`extmain.ts export NAME`), its request a JSON object,
   * its answer the result. Only a harness abox releases has them: an agent-harness@1 provider is abox's own, an outside
   * one is refused. An extension of your own exports ops, services, checks and its data hooks (Entry); abox calls
   * nothing else of it.
   */
  export type HarnessExport<Request extends object = Record<string, unknown>, Answer = unknown> =
    (request: Request, ctx: Ctx) => Answer | Promise<Answer>;

  // The extension's own types: `abox ext types --for DIR` adds its options' keys to Options and its exports by name to
  // Ops, Services and Checks (each NAME: Op<NAMEArgs, Options>...). Without them an export is any op, service or check,
  // so a scaffold typechecks either way; the index signatures keep a typed table an Entry's.
  /** The extension's options (ctx.options), as its manifest declares them. */
  export interface Options {}
  /** The entry's ops by name (`export const ops: Ops = {...}`). */
  export interface Ops { [name: string]: Op<any, any> }
  /** The entry's services by name. */
  export interface Services { [name: string]: Service<any> }
  /** The entry's checks by name. */
  export interface Checks { [name: string]: Check<any> }

  /** The shape of an entry's exports, each optional; each export may type its own arguments and options. */
  export interface Entry {
    // any: an op typed Op<{name?: string}, Options> is an entry's op too (a function type's parameters are checked
    // against the table's, so Record<string, Op> would refuse it)
    ops?: Record<string, Op<any, any>>;
    services?: Record<string, Service<any>>;
    checks?: Record<string, Check<any>>;
    backup?: Hook<any>;
    restore?: Hook<any>;
  }
}
