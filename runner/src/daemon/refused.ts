/**
 * The repositories a provider refused for a while: a `refused` HostError with `retry_after` (an App: not
 * installed on it, suspended, a permission missing, …), each kept until then with the error's text, per provider
 * (`PROVIDER:slug`, the provider whose client built the error, else the repo host's). The repo host's refusal
 * leaves the repository alone for everything meanwhile (discovery, the workspaces' seeding, the queue, an admin's
 * retry); another source's leaves alone only that source's work on it. A retry waits with the text. Recorded where the
 * core knows the repository a failure was about; a refusal it missed is found at the next pass, whose first ask of the
 * repository (`prepare`) is refused again.
 */
import { isHostError } from "../contracts.js";
import { providerOf } from "../contracts-http.js";
import { errorMessage, redact } from "../util.js";
import { secrets } from "./context.js";
import type { Deps } from "./deps.js";

type Refusals = Pick<Deps, "refused" | "now" | "backoff">;

/** Records `error` against `slug`, for its provider, when it is a refusal for a while; true when it was. */
export function noteRefused(d: Refusals, slug: string, error: unknown): boolean {
  if (!isHostError(error) || error.kind !== "refused" || error.retry_after === undefined) return false;
  const provider = providerOf(error) ?? d.backoff.hostProvider();
  d.refused.set(`${provider}:${slug}`, { until: d.now() + Math.max(0, error.retry_after) * 1000, text: error.message });
  return true;
}

/** The log event of a workspace's seed that failed at start; a refusal for a while is recorded. */
export function seedFailed(d: Deps, slug: string, error: unknown): Record<string, unknown> {
  // a refusal for a while is the provider's to warn of, once: agentd says it at info
  const level = noteRefused(d, slug, error) ? "info" : "warn";
  const msg = "could not seed the workspace; the repository's next run prepares it";
  return { level, msg, repo: slug, error: redact(errorMessage(error), secrets(d)) };
}

/**
 * Why `slug` is refused now (the error's text), or null: the repo host's refusal, else, for `source`'s work, that
 * source's own. An entry whose time is over goes.
 */
export function refusedText(d: Refusals, slug: string, source?: string): string | null {
  const host = d.backoff.hostProvider();
  for (const provider of source !== undefined && source !== host ? [host, source] : [host]) {
    const key = `${provider}:${slug}`;
    const entry = d.refused.get(key);
    if (!entry) continue;
    if (entry.until > d.now()) return entry.text;
    d.refused.delete(key);
  }
  return null;
}
