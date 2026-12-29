/**
 * The sources' and the repo host's `health` (no call to the code host), read at start, at a reload and before each
 * status line; a failed read keeps that provider's last answer; an unbound one is not asked.
 */
import type { HostHealth, SourceHealth } from "../contracts.js";
import { errorMessage } from "../util.js";
import type { Deps } from "./deps.js";
import { eventsOf } from "./items.js";

export async function readHealth(d: Deps): Promise<void> {
  const failed: string[] = [];
  const bound = d.bound();
  const sources: Record<string, SourceHealth> = {};
  for (const name of bound.sources) {
    try {
      sources[name] = checkedWords(d, `trigger@1 ${name}`, await eventsOf(d, name).health(), ["thread", "threads"]);
    } catch (error) {
      const last = d.health.sources[name];
      if (last) sources[name] = last;
      failed.push(`trigger@1 ${name}: ${errorMessage(error)}`);
    }
  }
  d.health.sources = sources;
  if (bound.host === null) d.health.host = null;
  else {
    try {
      d.health.host = checkedWords(d, `repo-host@1 ${bound.host}`, await d.host.health(), ["change", "changes", "short"]);
    } catch (error) {
      failed.push(`repo-host@1: ${errorMessage(error)}`);
    }
  }
  // said once per streak of failures
  if (failed.length > 0 && !d.health.failing) d.log({ level: "warn", msg: "could not read a provider's health; its last answer stands", error: failed.join("; ") });
  d.health.failing = failed.length > 0;
}

/** A provider's word: 1-32 printable characters, no Markdown metacharacter, no edge space (as the contracts' checks). */
const WORD = /^(?! )[^\x00-\x1f\x7f\\`*_{}[\]<>()#+!|~]{1,32}(?<! )$/;

/** `health` with its `words` only when all are good; else without them, warned once per provider and answer. */
export function checkedWords<H extends SourceHealth | HostHealth>(d: Pick<Deps, "health" | "log">, provider: string, health: H, names: string[]): H {
  const words = health.words as Record<string, unknown> | undefined;
  if (words === undefined) return health;
  const bad = names.find((name, i) => (i < 2 || words?.[name] !== undefined) && (typeof words?.[name] !== "string" || !WORD.test(words[name] as string)));
  if (bad === undefined && words !== null && typeof words === "object") return health;
  const { words: _dropped, ...rest } = health;
  const said = `${provider} ${JSON.stringify(words)}`;
  d.health.dropped ??= new Set();
  if (!d.health.dropped.has(said)) {
    d.health.dropped.add(said);
    d.log({ level: "warn", msg: "a provider's words are not words abox says; it says the neutral ones", provider, words: JSON.stringify(words) });
  }
  return rest as H;
}
