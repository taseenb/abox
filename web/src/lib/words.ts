import type { LiveView } from "@api/types";

import { useMemo } from "react";

import { useLive } from "./live";

/** The pages' words for a thread and a change, as agentd's status says them (`LiveView.words`); a provider that gave
 * none is said in the neutral `thread` and `change`. */
export interface Words {
  thread: string;
  threads: string;
  change: string;
  changes: string;
  short: string;
}

export const NEUTRAL_WORDS: Words = { thread: "thread", threads: "threads", change: "change", changes: "changes", short: "change" };

/** The words of `source` (undefined: the first source that gave any) and of the repo host, from a live view's. */
export function wordsIn(said: LiveView["words"] | undefined, source?: string): Words {
  const sources = said?.sources ?? {};
  const thread = source !== undefined ? sources[source] : Object.values(sources)[0];
  const host = said?.host;
  return {
    thread: thread?.thread ?? NEUTRAL_WORDS.thread,
    threads: thread?.threads ?? NEUTRAL_WORDS.threads,
    change: host?.change ?? NEUTRAL_WORDS.change,
    changes: host?.changes ?? NEUTRAL_WORDS.changes,
    short: host?.short ?? host?.change ?? NEUTRAL_WORDS.short,
  };
}

export function useWords(source?: string): Words {
  // the same words are one object, though each answer of the box is another
  const said = useLive().data?.words;
  return useMemo(() => wordsIn(said, source), [said, source]);
}

export const capital = (word: string): string => word.charAt(0).toUpperCase() + word.slice(1);

/**
 * A harness's name as people read it: its extension's `name` from `harness.show` (`names`, id to name); a harness that
 * list does not name (not read yet, or not installed), its id.
 */
export const harnessName = (id: string, names: ReadonlyMap<string, string>): string => {
  const name = names.get(id);
  return name !== undefined && name !== "" ? name : id;
};
