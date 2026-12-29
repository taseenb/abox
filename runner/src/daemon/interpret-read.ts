/**
 * The interpreter's answer read: untrusted text checked field by field. One entry a message (`messages`, by its index
 * in the batch), `answers` and `revise` for the batch. A failure names the check that failed (`why`, never the text).
 * Lenient where it is safe: the first JSON object inside prose is taken, an unknown `suggest` is dropped, an `answer`
 * with no mapped answer and a `revise` of nothing logged are steers, a message with no entry is a steer.
 */
const INTENTS = ["steer", "answer", "revise", "correct", "question", "chatter"] as const;
export type Intent = (typeof INTENTS)[number];
const SUGGESTS = ["stop", "pause", "resume", "retry", "go", "status"] as const;
export type Suggest = (typeof SUGGESTS)[number];

/** One message's reading: its index in the batch, its intent, a verb it asks for in words. */
export interface MessageRead {
  i: number;
  intent: Intent;
  suggest?: Suggest;
}

/** An entry for each message of the batch, in order. `answers` and `revise` only when an entry uses them. */
export interface Interpreted {
  messages: MessageRead[];
  answers?: Array<{ n: number; text: string }>;
  revise?: Array<{ n: number; was: string; now: string }>;
}

/** The check that failed. */
type Why = "not json" | "size" | "messages" | "intent" | "answers" | "revise";
type Reading = { read: Interpreted } | { why: Why };

/** The largest answer read (bytes); a `was`, `now` or entry text's most characters; an answer's. */
const ANSWER_MAX_BYTES = 4096;
const ENTRY_MAX_CHARS = 200;
const ANSWER_TEXT_MAX_CHARS = 2000;

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isN = (value: unknown, known: ReadonlySet<number>): value is number => typeof value === "number" && Number.isSafeInteger(value) && known.has(value);
const fits = (value: unknown, most: number): value is string => typeof value === "string" && value.trim() !== "" && [...value].length <= most;

const escape = (word: string): string => word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** The messages name abox (the word `abox` or the prefix's bare word, case-insensitive, word-bounded). */
export function namesAbox(prefix: string, batch: readonly { text: string }[]): boolean {
  const words = new Set(["abox", prefix.replace(/^\W+/, "").toLowerCase()].filter((word) => word !== ""));
  const pattern = new RegExp(`(?<![\\w-])(?:${[...words].map(escape).join("|")})(?![\\w-])`, "i");
  return batch.some((message) => pattern.test(message.text));
}

/** The JSON object in the text: all of it, one code fence's, else the first balanced object inside prose that parses. */
function objectIn(text: string): unknown {
  const fenced = /^\s*```[a-zA-Z]*\s*\n([\s\S]*?)\n\s*```\s*$/.exec(text);
  try {
    return JSON.parse(fenced ? fenced[1]! : text);
  } catch {
    // prose around it: each top-level `{…}` in turn (strings read as strings), the first that parses
  }
  let depth = 0;
  let start = -1;
  let quoted = false;
  for (let at = 0; at < text.length; at++) {
    const c = text[at];
    if (quoted) {
      if (c === "\\") at += 1;
      else if (c === '"') quoted = false;
    } else if (c === '"' && depth > 0) quoted = true;
    else if (c === "{") {
      if (depth === 0) start = at;
      depth += 1;
    } else if (c === "}" && depth > 0 && --depth === 0) {
      try {
        return JSON.parse(text.slice(start, at + 1));
      } catch {
        // not JSON: the next object
      }
    }
  }
  return undefined;
}

/**
 * The answer checked against a batch of `count` messages and the log's numbers (`known`): one JSON object at most
 * 4 KiB; `messages` a list of entries `{i, intent, suggest?}`, `i` a message's index (each once), `intent` one of six,
 * `suggest` one of six (else dropped; `null` is absent); `answers` read when an entry is `answer`, `revise` when one is
 * `revise`, an entry whose `n` is not in the log dropped (none left: those entries are steers); a text past its cap
 * fails it.
 */
export function readInterpreted(text: string, known: ReadonlySet<number>, count: number): Reading {
  const value = objectIn(text);
  if (!isObject(value)) return { why: "not json" };
  if (Buffer.byteLength(JSON.stringify(value), "utf8") > ANSWER_MAX_BYTES) return { why: "size" };
  if (!Array.isArray(value.messages)) return { why: "messages" };
  const given = new Map<number, MessageRead>();
  for (const entry of value.messages) {
    if (!isObject(entry) || typeof entry.i !== "number" || !Number.isSafeInteger(entry.i) || entry.i < 0 || entry.i >= count || given.has(entry.i)) {
      return { why: "messages" };
    }
    if (!INTENTS.includes(entry.intent as Intent)) return { why: "intent" };
    const suggest = SUGGESTS.includes(entry.suggest as Suggest) ? { suggest: entry.suggest as Suggest } : {};
    given.set(entry.i, { i: entry.i, intent: entry.intent as Intent, ...suggest });
  }
  const messages = Array.from({ length: count }, (_, i): MessageRead => given.get(i) ?? { i, intent: "steer" });
  const out: Interpreted = { messages };
  const uses = (intent: Intent): boolean => messages.some((entry) => entry.intent === intent);
  if (uses("answer")) {
    const answers: Array<{ n: number; text: string }> = [];
    if (value.answers !== undefined && value.answers !== null && !Array.isArray(value.answers)) return { why: "answers" };
    for (const entry of Array.isArray(value.answers) ? value.answers : []) {
      if (!isObject(entry)) return { why: "answers" };
      if (!isN(entry.n, known)) continue;
      if (!fits(entry.text, ANSWER_TEXT_MAX_CHARS)) return { why: "answers" };
      answers.push({ n: entry.n, text: entry.text.trim() });
    }
    if (answers.length > 0) out.answers = answers;
  }
  if (uses("revise")) {
    const revise: Array<{ n: number; was: string; now: string }> = [];
    if (value.revise !== undefined && value.revise !== null && !Array.isArray(value.revise)) return { why: "revise" };
    for (const entry of Array.isArray(value.revise) ? value.revise : []) {
      if (!isObject(entry)) return { why: "revise" };
      if (!isN(entry.n, known)) continue;
      if (!fits(entry.was, ENTRY_MAX_CHARS) || !fits(entry.now, ENTRY_MAX_CHARS)) return { why: "revise" };
      revise.push({ n: entry.n, was: entry.was.trim(), now: entry.now.trim() });
    }
    if (revise.length > 0) out.revise = revise;
  }
  // an `answer` with no mapped answer, a `revise` that names no logged decision: a steer
  for (const entry of messages) {
    if ((entry.intent === "answer" && out.answers === undefined) || (entry.intent === "revise" && out.revise === undefined)) entry.intent = "steer";
  }
  return { read: out };
}
