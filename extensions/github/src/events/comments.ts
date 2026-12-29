import { stripUnsafeChars, truncate } from "../../lib/text.ts";

/** GitHub's source's reading of comments: a review thread's earlier comments. */

/** A review thread's comment as the host's `feedback` gives it (agentd's `ThreadComment`, runner/src/feedback.ts). */
export interface ThreadComment {
  author: string;
  createdAt: string;
  body: string;
}

export const MAX_THREAD_COMMENTS = 6;
export const MAX_THREAD_BODY = 2_000;

export interface ApiReviewComment {
  id: number;
  in_reply_to_id?: number | null;
  body?: string | null;
  user?: { login?: string | null } | null;
  created_at?: string | null;
}

/** Strips control, zero-width and bidirectional characters. */
function foreignText(text: string): string {
  return stripUnsafeChars(text).trim();
}

function foreignLine(text: string): string {
  return foreignText(text).replace(/\s*\n\s*/g, " ");
}

/**
 * The root and the latest replies before `commentId`, oldest first (`MAX_THREAD_COMMENTS` in all, each cut to
 * `MAX_THREAD_BODY`). Anyone can write these: data, never the mention.
 */
export function earlierInThread(items: readonly ApiReviewComment[], commentId: number): ThreadComment[] {
  const byId = new Map<number, ApiReviewComment>();
  for (const item of items) if (item && Number.isSafeInteger(item.id)) byId.set(item.id, item);
  if (!byId.has(commentId)) return [];

  const rootOf = (id: number): number => {
    const seen = new Set<number>();
    let current = id;
    for (;;) {
      seen.add(current);
      const parent = byId.get(current)?.in_reply_to_id;
      // a loop, or a parent we were not given, ends the walk
      if (typeof parent !== "number" || !byId.has(parent) || seen.has(parent)) return current;
      current = parent;
    }
  };

  const root = rootOf(commentId);
  const earlier: Array<ThreadComment & { id: number }> = [];
  for (const item of [...byId.values()].sort((a, b) => a.id - b.id)) {
    if (item.id >= commentId || rootOf(item.id) !== root) continue;
    const body = foreignText(item.body ?? "");
    if (!body) continue;
    earlier.push({
      id: item.id,
      author: foreignLine(item.user?.login ?? "") || "unknown",
      createdAt: foreignLine(item.created_at ?? ""),
      body: truncate(body, MAX_THREAD_BODY),
    });
  }
  const first = earlier[0];
  const kept =
    earlier.length > MAX_THREAD_COMMENTS && first && first.id === root
      ? [first, ...earlier.slice(-(MAX_THREAD_COMMENTS - 1))]
      : earlier.slice(-MAX_THREAD_COMMENTS);
  return kept.map(({ author, createdAt, body }) => ({ author, createdAt, body }));
}
