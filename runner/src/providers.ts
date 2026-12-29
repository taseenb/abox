/**
 * The providers' sockets, `/run/abox-svc/SLUG/ID.sock` (SLUG the contract's, `trigger-1`; ID the extension's). A unit
 * sees the folder read-only and reaches a socket through its group (`abox-SLUG`). `ABOX_SVC_DIR` overrides (tests).
 */
import { readdirSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { join } from "node:path";

import { harnessOf } from "./config.js";
import { socketSlug } from "./contract-facts.js";

const PROVIDERS_DIR = "/run/abox-svc";
/** agentd's event sources (`contracts/trigger@1/`, a multi contract: each provider its own socket); slugs from each contract.json's group. */
const TRIGGER_SLUG = socketSlug("trigger@1");
/** agentd's repo host (`contracts/repo-host@1/`: one provider). */
const REPO_HOST_SLUG = socketSlug("repo-host@1");
/** agentd's harness (`contracts/agent-harness@1/`: one provider, the active harness: ID.sock, its extension's id). */
const HARNESS_SLUG = socketSlug("agent-harness@1");

interface Provider {
  provider: string;
  socket: string;
}

export function providersDir(): string {
  return process.env.ABOX_SVC_DIR || PROVIDERS_DIR;
}

/** Every provider of the contract whose slug is `slug`, in id order; none when its folder is missing or unreadable. */
export function providersOf(slug: string, dir: string = providersDir()): Provider[] {
  let entries: string[];
  try {
    entries = readdirSync(join(dir, slug));
  } catch {
    return [];
  }
  return entries
    .filter((entry) => entry.endsWith(".sock") && entry.length > ".sock".length)
    .sort((a, b) => (a < b ? -1 : a > b ? 1 : 0))
    .map((entry) => ({ provider: entry.slice(0, -".sock".length), socket: join(dir, slug, entry) }));
}

/** What agentd reaches: the repo host (abox allows one: several are none, as the CLI refuses them) and every event source. */
export interface AgentdProviders {
  host: Provider | null;
  sources: Provider[];
  /** The repo hosts' ids when several have a socket (agentd binds none of them); absent otherwise. */
  several?: string[];
}

export function agentdProviders(dir: string = providersDir()): AgentdProviders {
  const hosts = providersOf(REPO_HOST_SLUG, dir);
  const sources = providersOf(TRIGGER_SLUG, dir);
  return hosts.length > 1 ? { host: null, sources, several: hosts.map((h) => h.provider) } : { host: hosts[0] ?? null, sources };
}

/**
 * The default harness's socket now (`id`'s: ABOX_HARNESS, the box's default, rendered by the apply; a box may hold
 * another harness beside it, whose socket is never this one), or null while it is not found. With no id named, the
 * first in id order.
 */
export function harnessSocket(dir: string = providersDir(), id: string = defaultHarness()): string | null {
  const all = providersOf(HARNESS_SLUG, dir);
  return (id === "" ? all[0] : all.find((p) => p.provider === id))?.socket ?? null;
}

/** The default harness, a new run's: ABOX_HARNESS when it is an extension id, else "". */
export function defaultHarness(): string {
  return harnessOf(process.env);
}

/** The harness's address as agentd's status shows it (`server.url`): `unix:` its socket, "" while none is found. */
export function harnessUrl(dir: string = providersDir(), id: string = defaultHarness()): string {
  const socket = harnessSocket(dir, id);
  return socket === null ? "" : `unix:${socket}`;
}

/** Where a person adds a provider agentd needs (the web's page, or the CLI). */
export const ADD_ONE = "Add one in Configuration > Extensions or with sudo abox ext add ID";

/** What agentd says while no harness is found (status.json's `warnings`, and its log once): the role, and where to add one. */
export const NO_HARNESS = `no harness is installed (agent-harness@1), so agentd starts no work. ${ADD_ONE}`;

/** With no harness found agentd waits for one, `waiting` each tick; a stop ends the wait: false. */
export async function awaitHarness(stopped: () => boolean, waiting: () => void, log: (event: Record<string, unknown>) => void, tickMs: number): Promise<boolean> {
  if (harnessSocket() !== null) return true;
  log({ level: "warn", msg: NO_HARNESS });
  while (!stopped() && harnessSocket() === null) {
    waiting();
    await sleep(tickMs);
  }
  if (stopped()) return false;
  log({ level: "info", msg: "the harness is found", socket: harnessSocket() });
  return true;
}
