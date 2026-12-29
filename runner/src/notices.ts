import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";

/** Words next to costs abox cannot stand behind: the unpriced warning, and the installed extensions' notices. */

/**
 * One line led by the word in bold, `**Warning:**`, never a sign or an emoji (the rule for every warning on issues and
 * PRs, brand/voice.md's Mechanics). An unpriced session (a free or unpriced model, a subscription's run) counts as
 * unlimited: the cost limits count priced sessions only.
 */
export function unpricedWarning(models: readonly string[]): string {
  const names = models.length > 0 ? models.join(", ") : "a model";
  return `**Warning:** cost not reported by the harness for ${names}: shown as $0, not counted against the cost limits.`;
}

/** The extensions' summary beside the instance manifest (ABOX_INSTANCE), or ABOX_EXTENSIONS. */
export function extensionsPath(): string {
  if (process.env.ABOX_EXTENSIONS) return process.env.ABOX_EXTENSIONS;
  const instance = process.env.ABOX_INSTANCE;
  return instance ? join(dirname(instance), "extensions.json") : "/etc/abox/extensions.json";
}

/** The summary's extensions by id; none when it is missing or malformed. `T`: the fields the caller reads, each unchecked. */
export function summaryOf<T>(path: string): Record<string, T | null> {
  try {
    const extensions = (JSON.parse(readFileSync(path, "utf8")) as { extensions?: unknown } | null)?.extensions;
    return typeof extensions === "object" && extensions !== null && !Array.isArray(extensions) ? (extensions as Record<string, T | null>) : {};
  } catch {
    return {};
  }
}

const CACHE_MS = 5_000;
const cache = new Map<string, { at: number; notices: string[] }>();

/**
 * The listed extensions' notices (a cost abox cannot count), in order; no or a bad file means none. Re-read after a
 * few seconds: cost lines ask several times a tick.
 */
export function costNotices(path: string = extensionsPath()): string[] {
  const now = Date.now();
  const cached = cache.get(path);
  if (cached && now - cached.at < CACHE_MS) return cached.notices;
  const notices = Object.values(summaryOf<{ notice?: unknown }>(path))
    .map((entry) => entry?.notice)
    .filter((notice): notice is string => typeof notice === "string" && notice !== "");
  cache.set(path, { at: now, notices });
  return notices;
}

/** The cost line's tail: `. ` and the notices, or nothing. */
export function noticesTail(): string {
  const notices = costNotices();
  return notices.length > 0 ? `. ${notices.join(" ")}` : "";
}
