/**
 * Each event source's place in state.json (`sources`, daemon/cursor.ts): its opaque cursor, passed back as its `after`,
 * and its acknowledgement's time; after a skip, no cursor but the skip's time (`since`) until the source's first
 * acknowledgement.
 */

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isIsoTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));

export interface SourceCursor {
  cursor?: string;
  at?: string;
  since?: string;
}

/** A source whose cursor is not text is left out: the core then has none for it (the source starts from now); a bad `at` too. */
export function validateSources(raw: unknown): Record<string, SourceCursor> {
  const sources: Record<string, SourceCursor> = {};
  if (!isObject(raw)) return sources;
  for (const [name, entry] of Object.entries(raw)) {
    if (!isObject(entry)) continue;
    if (typeof entry.cursor === "string") sources[name] = { cursor: entry.cursor, ...(isIsoTime(entry.at) ? { at: entry.at } : {}) };
    else if (isIsoTime(entry.since)) sources[name] = { since: entry.since };
  }
  return sources;
}
