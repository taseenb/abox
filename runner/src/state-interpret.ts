/**
 * What the thread interpreter keeps on a task's record (`daemon/interpret.ts`): the chatter it read (who, when, the
 * item; never the text), and when it last posted each of its throttled replies (once a thread an hour): the suggestion,
 * the "could not read" reply, the reply to a message that names abox and the reply on a closed change. When it last
 * said how a task kept paused or waiting on its budget goes on; that the thread was told its inbox is full (until it
 * has room again: kept across a restart); when it said that an edit was not read.
 */

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";
const isIsoTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));

/** The most chatter entries a record keeps: the newest. */
export const MAX_CHATTER = 20;

/** A message read as talk between people: who said it, when, its item. No text. */
interface ChatterEntry {
  by: string;
  at: string;
  item: string;
}

/** The interpreter's fields on a thread record. */
export interface InterpretFields {
  chatter?: ChatterEntry[];
  /** When the interpreter last posted "Did you mean …?" here (ISO). */
  suggested?: string;
  /** When it last posted "What should abox do?" here (ISO). */
  named?: string;
  /** When it last said that the change was closed and named the retry (ISO). */
  closedHint?: string;
  /** When it last said that a steer was kept on a paused or budget-waiting task, and how to go on (ISO). */
  keptHint?: string;
  /** The thread was told its inbox is full: no second reply until the inbox has room again. */
  inboxFull?: true;
  /** When it last said that an edit of a message read already was not read (ISO; `daemon/edited.ts`). */
  editedHint?: string;
}

/** The fields at a load: well-formed entries kept (the newest `MAX_CHATTER`), the rest dropped. */
export function validInterpret(value: Record<string, unknown>): InterpretFields {
  const chatter = Array.isArray(value.chatter)
    ? value.chatter.flatMap((entry): ChatterEntry[] =>
      isObject(entry) && isText(entry.by) && isIsoTime(entry.at) && isText(entry.item) ? [{ by: entry.by, at: entry.at, item: entry.item }] : [])
    : [];
  return {
    ...(chatter.length > 0 ? { chatter: chatter.slice(-MAX_CHATTER) } : {}),
    ...(isIsoTime(value.suggested) ? { suggested: value.suggested } : {}),
    ...(isIsoTime(value.named) ? { named: value.named } : {}),
    ...(isIsoTime(value.closedHint) ? { closedHint: value.closedHint } : {}),
    ...(isIsoTime(value.keptHint) ? { keptHint: value.keptHint } : {}),
    ...(value.inboxFull === true ? { inboxFull: true as const } : {}),
    ...(isIsoTime(value.editedHint) ? { editedHint: value.editedHint } : {}),
  };
}
