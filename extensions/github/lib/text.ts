// Text helpers, copies of agentd's: the extension imports nothing from runner/src (runner/test/text-copies.test.ts
// holds them equal). The last two, `messageOf` and `isObject`, are the extension's own.

/** A HostError says what its cause said: the source's or the host's failure. */
export function errorMessage(error: unknown): string {
  if (error instanceof Error && error.name === "HostError" && error.cause !== undefined) return errorMessage(error.cause);
  if (error instanceof Error) {
    const name = error.name && error.name !== "Error" ? error.name : "";
    const message = error.message || "";
    if (message) return name && !message.startsWith(name) ? `${name}: ${message}` : message;
    return name || String(error);
  }
  if (error && typeof error === "object") {
    const tagged = error as { _tag?: unknown; message?: unknown };
    if (typeof tagged._tag === "string" && tagged._tag) return tagged._tag;
    if (typeof tagged.message === "string" && tagged.message) return tagged.message;
  }
  return String(error);
}

export function truncate(text: string, max: number): string {
  if (text.length <= max) return text;
  return `${text.slice(0, max)}\n\n[... truncated ${text.length - max} characters ...]`;
}

// Characters that hide or reorder text (control, format, private-use, variation selectors, blank fillers); tabs and newlines stay.
const FILLERS = [0x034f, 0x115f, 0x1160, 0x17b4, 0x17b5, 0x2800, 0x3164, 0xffa0].map((c) => String.fromCodePoint(c)).join("");
const UNSAFE_CHARS = new RegExp(
  `[\\p{Cc}\\p{Cf}\\p{Co}${FILLERS}${String.fromCodePoint(0xfe00)}-${String.fromCodePoint(0xfe0f)}${String.fromCodePoint(0xe0100)}-${String.fromCodePoint(0xe01ef)}]`,
  "gu",
);
const LINE_SEPARATORS = new RegExp(`\\r\\n|\\r|[${String.fromCodePoint(0x2028)}${String.fromCodePoint(0x2029)}]`, "g");

export function stripUnsafeChars(text: string): string {
  return text.replace(LINE_SEPARATORS, "\n").replace(UNSAFE_CHARS, (char) => (char === "\t" || char === "\n" ? char : ""));
}

/** The admin's mention prefix when none is configured, and what one must be (a slash word). */
export const DEFAULT_PREFIX = "/abox";
export const PREFIX_PATTERN = /^\/[a-z][a-z0-9_-]*$/;

export function isValidPrefix(prefix: string): boolean {
  return PREFIX_PATTERN.test(prefix);
}

/** An error's own message, without its name (`errorMessage` adds the name and reads a HostError's cause). */
export const messageOf = (error: unknown): string => (error instanceof Error ? error.message : String(error));

/** A JSON object: not null, not an array. */
export const isObject = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === "object" && !Array.isArray(value);
