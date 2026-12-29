/**
 * What agentd reads again on reload (SIGHUP; `daemon/reload.ts`): config, capacity, provider env file, providers'
 * sockets. The digest of the bytes read tells abox what agentd read (Go computes the same; shared vectors:
 * `cli/testdata/reload-digest-vectors.json`).
 */
import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { missingCapacity, parseCapacity, type CapacityInfo } from "./capacity.js";
import { parseConfig, parseProviderEnv, type AgentdConfig } from "./config.js";
import { agentdProviders, providersDir, type AgentdProviders } from "./providers.js";
import { errorMessage } from "./util.js";

export const RELOAD_INPUTS = ["config", "capacity", "provider-env", "providers"] as const;
export type ReloadInput = (typeof RELOAD_INPUTS)[number];

/** Where agentd reads each input (the env overrides of its start). */
export interface ReloadPaths {
  config: string;
  capacity: string;
  providerEnv: string;
  providers?: string;
}

/** The providers input: `SLUG/ID.sock` per socket, sorted, one a line ended by "\n"; null when none. */
function providerSockets(dir: string): Buffer | null {
  const lines: string[] = [];
  let folders: string[];
  try {
    folders = readdirSync(dir);
  } catch {
    return null;
  }
  for (const folder of folders) {
    let entries: string[];
    try {
      entries = readdirSync(join(dir, folder));
    } catch {
      continue;
    }
    for (const entry of entries) if (entry.endsWith(".sock")) lines.push(`${folder}/${entry}`);
  }
  if (lines.length === 0) return null;
  lines.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
  return Buffer.from(lines.map((l) => `${l}\n`).join(""));
}

/** Each input's bytes; null: the file does not exist. */
type ReloadFiles = Record<ReloadInput, Buffer | null>;

/**
 * For each input in order: its name and "\n", then its byte length in decimal, "\n", its bytes and "\n", or "-\n" for a
 * missing file. The digest is "sha256:" and the lowercase hex of the SHA-256 of all of it.
 */
export function reloadDigest(files: ReloadFiles): string {
  const hash = createHash("sha256");
  for (const name of RELOAD_INPUTS) {
    hash.update(`${name}\n`);
    const bytes = files[name];
    if (bytes === null) {
      hash.update("-\n");
      continue;
    }
    hash.update(`${bytes.length}\n`);
    hash.update(bytes);
    hash.update("\n");
  }
  return `sha256:${hash.digest("hex")}`;
}

interface ReloadValues {
  config: AgentdConfig;
  capacity: CapacityInfo;
  providerEnv: string[];
  providers: AgentdProviders;
}

type ReloadRead = { digest: string; values: ReloadValues } | { digest: string; error: string };

/**
 * Reads every input once and parses those bytes. A bad config, a present but unparseable capacity.json, or an unreadable
 * file refuses the reload; a missing capacity.json is one slot, a missing env file or socket is none.
 */
export function readReload(paths: ReloadPaths): ReloadRead {
  const unreadable: string[] = [];
  const read = (path: string | undefined): Buffer | null => {
    if (!path) return null;
    try {
      return readFileSync(path);
    } catch (error) {
      const code = (error as NodeJS.ErrnoException).code;
      if (code !== "ENOENT" && code !== "ENOTDIR") unreadable.push(`${path}: ${errorMessage(error)}`);
      return null;
    }
  };
  const files: ReloadFiles = {
    config: read(paths.config),
    capacity: read(paths.capacity),
    "provider-env": read(paths.providerEnv),
    providers: providerSockets(paths.providers ?? providersDir()),
  };
  const digest = reloadDigest(files);
  if (unreadable.length > 0) return { digest, error: unreadable.join("; ") };
  try {
    return { digest, values: parseFiles(paths, files) };
  } catch (error) {
    return { digest, error: errorMessage(error) };
  }
}

function parseFiles(paths: ReloadPaths, files: ReloadFiles): ReloadValues {
  const config = files.config;
  if (config === null) throw new Error(`${paths.config} does not exist`);
  let parsed: AgentdConfig;
  try {
    parsed = parseConfig(JSON.parse(config.toString("utf8")));
  } catch (error) {
    throw new Error(`${paths.config}: ${errorMessage(error)}`);
  }
  const capacity = files.capacity === null ? missingCapacity(paths.capacity) : parseCapacity(files.capacity.toString("utf8"), paths.capacity);
  if (files.capacity !== null && capacity.problem) throw new Error(capacity.problem);
  const providerEnv = files["provider-env"] === null ? [] : parseProviderEnv(files["provider-env"].toString("utf8"));
  return { config: parsed, capacity, providerEnv, providers: agentdProviders(paths.providers ?? providersDir()) };
}
