/**
 * The core's grammar: what a command's text says, whatever its source. A source takes its channel's
 * prefix off (`/abox` by default) and knows no verb; here the first word is read against the verb table (a verb only when
 * it is the whole first word, trailing punctuation aside; a bare verb such as `stop` only when
 * it is the whole text, so `stop using redux` is a request; `go` once its options are off), the options on the
 * first line (`model=`, `variant=`, `harness=`, `budget=`; `go`'s `budget=` and `gates=`: whole tokens, a fixed character
 * set, each once), and the rest is the message.
 * A word that is not a verb is the message's start. The text is an outside person's: parsed strictly, a malformed
 * option never echoed. Pure.
 */

/** The verb table; each has its line in `VERB_LINES`. */
export const VERBS = ["plan", "stop", "retry", "pause", "resume", "go", "status", "help"] as const;

export type Verb = (typeof VERBS)[number];

/** Each verb's one line in `/abox help`'s reply, said with the source's word for a thread. */
export const VERB_LINES: Readonly<Record<Verb, (thread: string) => string>> = {
  plan: () => "plan the work, ask questions, and wait for approval",
  stop: (thread) => `stop the run on this ${thread}`,
  retry: () => "run a blocked or stopped task again; text after it goes to the agent",
  pause: () => "pause the task; it hands off first and keeps its work",
  resume: () => "continue a paused task; text after it is a new direction",
  go: () => "approve a plan, or accept the recommended answers to abox's questions",
  status: () => "show what abox is doing here",
  help: () => "list these commands",
};

/**
 * The verbs that take no text: one counts only when it is the whole text (trailing punctuation aside; `go ahead and fix
 * it` is a message; `go`'s own options aside). The others take the rest.
 */
const BARE: ReadonlySet<Verb> = new Set<Verb>(["stop", "pause", "go", "status", "help"]);

export interface CommandOptions {
  model?: string;
  variant?: string;
  harness?: string;
  /**
   * `budget=+N`: the USD a resume adds to the task's budget (1 to 100); `go`'s `budget=N`:
   * the approved plan's budget (1 to 500).
   */
  budget?: number;
  /** `go`'s `gates=phase`: the approved plan waits for approval after each phase. */
  gates?: "phase";
}

export interface Command {
  verb: Verb | null;
  /** The options of the first line, those well-formed (a malformed one is in `refused`). */
  options: CommandOptions;
  /**
   * The text after the verb (all of it when there is none). The option tokens stay in it: a queued request is read
   * again from its stored message (daemon/mentions.ts).
   */
  message: string;
  /** A malformed option's reply words (no value of the person's in them): `override` for `model=`/`variant=`. */
  refused?: { override?: string; harness?: string; budget?: string; gates?: string };
}

const FIRST_WORD = /^(\S+)(?:\s+|$)/;

/** The verb, the options and the message of a command's text. */
export function parseCommand(text: string): Command {
  const trimmed = text.trim();
  const first = FIRST_WORD.exec(trimmed);
  const word = (first?.[1] ?? "").toLowerCase().replace(/[.!?,;:]+$/, "");
  const known = (VERBS as readonly string[]).includes(word) ? (word as Verb) : null;
  const rest = known !== null && first ? trimmed.slice(first[0].length) : trimmed;
  // `go` stays bare with its own options on its line: `go budget=5 gates=phase`
  const bare = known === "go" ? withoutGoOptions(rest) : rest;
  const verb = known !== null && (!BARE.has(known) || bare === "") ? known : null;
  const message = verb !== null ? rest : trimmed;
  const override = parseOverride(message);
  const harness = parseHarness(message);
  const budget = verb === "go" ? parseGoBudget(message) : parseBudget(message);
  const gates = verb === "go" ? parseGates(message) : ({ kind: "none" } as const);
  const options: CommandOptions = {
    ...(override.kind === "set" && override.model !== undefined ? { model: override.model } : {}),
    ...(override.kind === "set" && override.variant !== undefined ? { variant: override.variant } : {}),
    ...(harness.kind === "set" ? { harness: harness.word } : {}),
    ...(budget.kind === "set" ? { budget: budget.usd } : {}),
    ...(gates.kind === "set" ? { gates: gates.value } : {}),
  };
  const refused = {
    ...(override.kind === "refused" ? { override: override.text } : {}),
    ...(harness.kind === "refused" ? { harness: harness.text } : {}),
    ...(budget.kind === "refused" ? { budget: budget.text } : {}),
    ...(gates.kind === "refused" ? { gates: gates.text } : {}),
  };
  return { verb, options, message, ...(Object.keys(refused).length > 0 ? { refused } : {}) };
}

// --- the options ---

type ParsedOverride =
  | { kind: "none" }
  | { kind: "set"; model?: string; variant?: string }
  /** `text`: the reply's words (no value of the author's in them). */
  | { kind: "refused"; text: string };

const MAX_REF = 200;
const NAME = "[A-Za-z0-9._:+-]";
const VARIANT = /^[A-Za-z0-9._-]{1,64}$/;
const MODEL = new RegExp(`^(${NAME}+)/(${NAME}[A-Za-z0-9._:+/-]*)(?:#([A-Za-z0-9._-]{1,64}))?$`);
const KEY = /^(model|variant)=(.*)$/;

const MODEL_RULE = "`model=` takes provider/model or provider/model#variant (letters, digits and `._:+-`)";
const VARIANT_RULE = "`variant=` takes a variant's name (letters, digits and `._-`, at most 64)";

const firstLine = (message: string): string => message.split(/\r\n|\r|\n/, 1)[0] ?? "";

/** Only the command's own line counts: the text below it is the request's, and code or quotes there never set a model. */
export function parseOverride(message: string): ParsedOverride {
  const found: { model?: string; variant?: string } = {};
  for (const token of firstLine(message).split(/\s+/)) {
    const match = KEY.exec(token);
    if (!match) continue;
    const key = match[1] as "model" | "variant";
    const value = match[2] ?? "";
    if (found[key] !== undefined) return { kind: "refused", text: `Give \`${key}=\` once.` };
    if (key === "model" && (value.length > MAX_REF || !MODEL.test(value))) return { kind: "refused", text: `${MODEL_RULE}.` };
    if (key === "variant" && !VARIANT.test(value)) return { kind: "refused", text: `${VARIANT_RULE}.` };
    found[key] = value;
  }
  if (found.model === undefined && found.variant === undefined) return { kind: "none" };
  if (found.model?.includes("#") && found.variant !== undefined) {
    return { kind: "refused", text: "Give the variant once: in `model=provider/model#variant` or as `variant=`." };
  }
  return { kind: "set", ...found };
}

type ParsedOption<T> = { kind: "none" } | { kind: "set"; value: T } | { kind: "refused"; text: string };

/** `key=VALUE` on the command's own line, once: `read` gives the value of one well formed, else undefined; `rule` says its form. */
function parseOption<T>(message: string, key: string, read: (text: string) => T | undefined, rule: string): ParsedOption<T> {
  let found: ParsedOption<T> = { kind: "none" };
  for (const token of firstLine(message).split(/\s+/)) {
    if (!token.startsWith(`${key}=`)) continue;
    if (found.kind === "set") return { kind: "refused", text: `Give \`${key}=\` once.` };
    const value = read(token.slice(key.length + 1));
    if (value === undefined) return { kind: "refused", text: rule };
    found = { kind: "set", value };
  }
  return found;
}

const HARNESS = /^[a-z0-9]+(-[a-z0-9]+)*$/;

/**
 * `harness=ID` (an installed harness's id or alias): the harness the run starts on. Only its form is checked here;
 * which harness it names, daemon/runharness.ts.
 */
export function parseHarness(message: string): { kind: "none" } | { kind: "set"; word: string } | { kind: "refused"; text: string } {
  const parsed = parseOption(message, "harness", (text) => (text.length <= 64 && HARNESS.test(text) ? text : undefined), "`harness=` takes a harness's id or its alias (lowercase letters, digits and `-`, at most 64).");
  return parsed.kind === "set" ? { kind: "set", word: parsed.value } : parsed;
}

type ParsedBudget = { kind: "none" } | { kind: "set"; usd: number } | { kind: "refused"; text: string };

/** `budget=` and `sign`, then whole dollars from 1 to `max`. */
function budgetOption(message: string, sign: string, max: number, rule: string): ParsedBudget {
  const read = (text: string): number | undefined => {
    const digits = text.startsWith(sign) ? text.slice(sign.length) : "";
    return /^[1-9][0-9]{0,2}$/.test(digits) && Number(digits) <= max ? Number(digits) : undefined;
  };
  const parsed = parseOption(message, "budget", read, rule);
  return parsed.kind === "set" ? { kind: "set", usd: parsed.value } : parsed;
}

/** `budget=+N`: N whole dollars from 1 to 100. Only its form is checked. */
export function parseBudget(message: string): ParsedBudget {
  return budgetOption(message, "+", 100, "`budget=` takes `+N`, N whole dollars from 1 to 100.");
}

/** `go`'s `budget=N`: the approved plan's budget, N whole dollars from 1 to 500 (no `+`). */
function parseGoBudget(message: string): ParsedBudget {
  return budgetOption(message, "", 500, "`budget=` takes N, whole dollars from 1 to 500.");
}

/** `go`'s `gates=phase`: `phase` is the one value. */
function parseGates(message: string): ParsedOption<"phase"> {
  return parseOption(message, "gates", (text) => (text === "phase" ? text : undefined), "`gates=` takes `phase`.");
}

const GO_OPTION = /^(budget|gates)=/;

/** `go`'s text without its own options (`budget=`, `gates=`) on the first line: empty when `go` is bare. */
function withoutGoOptions(rest: string): string {
  const [first = "", ...below] = rest.split(/\r\n|\r|\n/);
  const line = first.split(/\s+/).filter((token) => token !== "" && !GO_OPTION.test(token)).join(" ");
  return [line, ...below].join("\n").trim();
}

const OPTION = /^(model|variant|harness|budget|gates)=/;

/** The text without the options the grammar parses off its first line (`model=`, `variant=`, `harness=`, `budget=`, `go`'s `gates=`). */
export function withoutOptions(message: string): string {
  const [first = "", ...rest] = message.split(/\r\n|\r|\n/);
  const line = first.split(/\s+/).filter((token) => !OPTION.test(token)).join(" ");
  return [line, ...rest].join("\n").trim();
}
