/**
 * The words agentd's texts say for a thread and a change (`daemon/items.ts` `wordsOf` reads the providers'), the
 * neutral ones, `thread` and `change`, when a provider gave none. Imports nothing: any module may import it.
 */

export interface Words {
  thread: string;
  threads: string;
  change: string;
  changes: string;
  /** The change's short word (`MR`); the change word when the host gave none. */
  short: string;
}

export const NEUTRAL_WORDS: Words = { thread: "thread", threads: "threads", change: "change", changes: "changes", short: "change" };

/** `word` with its first letter in capitals (a sentence's start). */
export function capital(word: string): string {
  return word.charAt(0).toUpperCase() + word.slice(1);
}
