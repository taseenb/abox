/**
 * A thread's inbox: a listed person's plain messages on an engaged thread, held until their batch goes on
 * (`daemon/inbox.ts`). In the record, so it survives a restart; each text masked and cut when it came.
 */

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";
const isIsoTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));

/** The most messages a batch holds, their text in all (bytes), and one's text (characters, as a steer's). */
export const MAX_INBOX = 10;
export const MAX_INBOX_BYTES = 16 * 1024;
export const MAX_INBOX_TEXT = 4_000;
/**
 * What an inbox holds while its thread's batch is read (a batch given back is never cut): four batches, in messages and
 * in bytes. A message beyond it is not kept, and abox says so on the thread (`daemon/inbox.ts`).
 */
const INBOX_HELD_BATCHES = 4;
export const MAX_INBOX_HELD = INBOX_HELD_BATCHES * MAX_INBOX;
export const MAX_INBOX_HELD_BYTES = INBOX_HELD_BATCHES * MAX_INBOX_BYTES;

/** The text's bytes in all. */
export const inboxBytes = (messages: readonly InboxMessage[]): number => messages.reduce((sum, entry) => sum + Buffer.byteLength(entry.text), 0);

export interface InboxMessage {
  /** The source's person id; the signal's time; its text (masked, cut); its id (the 👀 goes on it); where it was said. */
  by: string;
  /** The person's account, when the source gave it (trigger@1): a changed people list is asked again with it. */
  account?: string;
  at: string;
  text: string;
  item: string;
  ref?: string;
  location?: { path: string; line?: number };
  reply_to: string;
  /** When agentd took it: the debounce's clock. */
  got: string;
  /**
   * A round's reply the parser could not place (`round`), read by the interpreter for its answers at once; `command`:
   * it was an `/abox TEXT` (the ledger's `via`).
   */
  command?: true;
  round?: true;
  /** Said on the task's own change, not its thread: a correction it asks is answered there. */
  on_change?: true;
}

/** The account of an item's person, as a waiting request keeps it. */
export const accountOf = (item: { person: { account?: string } }): { account?: string } =>
  item.person.account !== undefined ? { account: item.person.account } : {};

function validMessage(value: unknown): InboxMessage | null {
  if (!isObject(value) || !isText(value.by) || !isIsoTime(value.at) || typeof value.text !== "string" || !isText(value.item)) return null;
  if (!isText(value.reply_to) || !isIsoTime(value.got)) return null;
  const location = isObject(value.location) && isText(value.location.path) ? value.location : undefined;
  const line = typeof location?.line === "number" && Number.isSafeInteger(location.line) && location.line > 0 ? location.line : undefined;
  return {
    by: value.by, ...(isText(value.account) ? { account: value.account } : {}), at: value.at, text: value.text.slice(0, MAX_INBOX_TEXT), item: value.item,
    ...(isText(value.ref) ? { ref: value.ref } : {}),
    ...(location !== undefined ? { location: { path: location.path as string, ...(line !== undefined ? { line } : {}) } } : {}),
    reply_to: value.reply_to, got: value.got,
    ...(value.command === true ? { command: true as const } : {}), ...(value.round === true ? { round: true as const } : {}),
    ...(value.on_change === true ? { on_change: true as const } : {}),
  };
}

/** The record's inbox at a load: its well-formed messages, the first within `MAX_INBOX_HELD` and its bytes; none: the field goes. */
export function validInbox(value: unknown): InboxMessage[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const messages: InboxMessage[] = [];
  for (const entry of value.map(validMessage)) {
    if (entry === null) continue;
    if (messages.length >= MAX_INBOX_HELD || inboxBytes([...messages, entry]) > MAX_INBOX_HELD_BYTES) break;
    messages.push(entry);
  }
  return messages.length > 0 ? messages : undefined;
}
