/**
 * A repository's values, written by `abox secret set` (the Go CLI): placeholders for secrets, values for plain ones.
 */
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

import {
  harnessEnvKeysOf, harnessEnvPrefixesOf, harnessEnvReserved, isReservedEnv, repoHostEnvPrefixesOf, repoHostEnvReserved,
} from "./config.js";

const NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;
const RESERVED_PREFIX = /^(GIT_|GH_|GITHUB_|SSH_|DBUS_)/;
const RESERVED_SHELL = new Set(["BASH_ENV", "ENV", "PROMPT_COMMAND", "DOCKER_HOST"]);
/** The proxy's and the certificates' variables, refused in any case: tools read both spellings. */
const PROXY_VARIABLES = new Set([
  "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY", "NODE_EXTRA_CA_CERTS", "NODE_USE_ENV_PROXY", "SSL_CERT_FILE",
  "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "GIT_SSL_CAINFO", "PIP_CERT",
]);

/**
 * Mirrors `RepoValueNameProblem` (cli/internal/box/reposecrets.go);
 * cli/testdata/env-name-vectors.json keeps the two in step.
 */
export function repoValueNameRefused(
  name: string,
  prefixes: string[] = harnessEnvPrefixesOf(process.env),
  keys: string[] = harnessEnvKeysOf(process.env),
  hostPrefixes: string[] = repoHostEnvPrefixesOf(process.env),
): boolean {
  if (!NAME.test(name)) return true;
  if (PROXY_VARIABLES.has(name.toUpperCase())) return true;
  if (name === "NODE_AUTH_TOKEN") return false;
  return isReservedEnv(name) || RESERVED_PREFIX.test(name) || RESERVED_SHELL.has(name) ||
    repoHostEnvReserved(name, hostPrefixes) || harnessEnvReserved(name, "", prefixes, keys);
}

const PLACEHOLDER = /ABOXPH[0-9A-Za-z]{32}$/;
/** The shortest plain value agentd masks: shorter ones would mask ordinary words (util.ts redact). */
const MIN_MASKED = 8;
const MAX_ENV_VALUE = 8192;

export function parseEnvFile(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (line === "" || line.startsWith("#")) continue;
    const at = line.indexOf("=");
    if (at <= 0) continue;
    const name = line.slice(0, at);
    if (NAME.test(name)) out[name] = line.slice(at + 1);
  }
  return out;
}

export function repoEnvFile(dir: string, slug: string): string {
  return join(dir, `${slug.replace("/", "__")}.env`);
}

function readEnv(file: string): Record<string, string> {
  try {
    return parseEnvFile(readFileSync(file, "utf8"));
  } catch {
    return {};
  }
}

export function repoCommandEnv(dir: string, proxyEnvFile: string, slug: string): Record<string, string> {
  const values = readEnv(repoEnvFile(dir, slug));
  for (const name of Object.keys(values)) if (repoValueNameRefused(name)) delete values[name];
  return { ...values, ...readEnv(proxyEnvFile) };
}

export function commandEnvRefused(name: string, value: string): boolean {
  if (value.length > MAX_ENV_VALUE || /[\u0000\n\r]/.test(value)) return true;
  return repoValueNameRefused(name) && !PROXY_VARIABLES.has(name.toUpperCase());
}

const SETTLE_MS = 2_000;

/** Plain values of 8+ characters for exact-value redaction, re-read when the directory changes (no restart needed). */
export class RepoValues {
  private readonly dir: string;
  private readonly now: () => number;
  private stamp = -1;
  private cached: string[] = [];

  constructor(
    dir: string,
    now: () => number = Date.now,
  ) {
    this.dir = dir;
    this.now = now;
  }

  plain(): string[] {
    let stamp: number;
    try {
      stamp = statSync(this.dir).mtimeMs;
    } catch {
      this.stamp = -1;
      this.cached = [];
      return this.cached;
    }
    // two changes within one tick of the file system's clock leave the same time: a recent one is read again each call
    if (stamp === this.stamp && this.now() - stamp > SETTLE_MS) return this.cached;
    const found = new Set<string>();
    let names: string[] = [];
    try {
      names = readdirSync(this.dir).filter((name) => name.endsWith(".env"));
    } catch {
      names = [];
    }
    for (const name of names) {
      for (const value of Object.values(readEnv(join(this.dir, name)))) {
        if (value.length >= MIN_MASKED && !PLACEHOLDER.test(value)) found.add(value);
      }
    }
    this.stamp = stamp;
    this.cached = [...found];
    return this.cached;
  }
}
