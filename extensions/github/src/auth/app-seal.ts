/** The GitHub App's sealed credential (`github_app_key`) read, its JWT, and the permissions abox asks of the App. */
import { createPrivateKey, sign, type KeyObject } from "node:crypto";
import permissions from "./permissions.json" with { type: "json" };
import type { AppUse } from "./app.ts";

/** The sealed credential (`github_app_key`): `app_id=N`, a line, then the App's private key (PEM). */
export interface AppCredential {
  appId: number;
  key: KeyObject;
}

const MAX_CREDENTIAL = 16 << 10;
const MIN_KEY_BITS = 2048;

const PREAMBLE = /^app_id=([1-9][0-9]{0,15})\r?\n[ \t\r\n]*$/;
const PEM_BLOCK = /^-----BEGIN ([A-Z ]+)-----\r?\n([\s\S]*?)\r?\n?-----END \1-----/;

/** The credential's App id and key, or why not (never quoting the key). */
export function parseAppCredential(text: string): AppCredential {
  if (Buffer.byteLength(text) > MAX_CREDENTIAL) throw new Error("the GitHub App credential is larger than any key");
  const start = text.indexOf("-----BEGIN ");
  const block = start < 0 ? null : PEM_BLOCK.exec(text.slice(start));
  if (start < 0 || !block) throw new Error("the GitHub App credential: no private key in it");
  if (text.slice(start + block[0].length).trim() !== "") throw new Error("the GitHub App credential: unexpected data after the private key");
  const type = block[1];
  if (type !== "RSA PRIVATE KEY" && type !== "PRIVATE KEY") {
    throw new Error(`the GitHub App credential: a PEM block of type ${JSON.stringify(type)} is not a private key this reads`);
  }
  if (/^[A-Za-z-]+:/m.test(block[2] ?? "")) {
    throw new Error("the GitHub App credential: the private key has PEM headers (an encrypted key?); give the key GitHub generated, unencrypted");
  }
  let key: KeyObject;
  try {
    key = createPrivateKey({ key: block[0], format: "pem" });
  } catch {
    throw new Error("the GitHub App credential: the private key does not parse");
  }
  if (key.asymmetricKeyType !== "rsa") throw new Error("the GitHub App credential: the private key is not an RSA key (a GitHub App key is RSA)");
  const id = PREAMBLE.exec(text.slice(0, start))?.[1];
  if (id === undefined) throw new Error("the GitHub App credential does not start with its app_id=N line");
  const appId = Number(id);
  if (!Number.isSafeInteger(appId)) throw new Error(`${JSON.stringify(id)} is not a GitHub App id (too large)`);
  const bits = key.asymmetricKeyDetails?.modulusLength ?? 0;
  if (bits < MIN_KEY_BITS) throw new Error(`the GitHub App key has ${bits} bits; at least ${MIN_KEY_BITS} are required`);
  return { appId, key };
}

const base64url = (data: string | Buffer): string => Buffer.from(data).toString("base64url");

/** The App's JWT at `nowMs`: issued a minute back (a clock a little ahead of GitHub's), valid nine minutes. */
export function appJwt(credential: AppCredential, nowMs: number): string {
  const now = Math.floor(nowMs / 1000);
  const signing = `${base64url('{"alg":"RS256","typ":"JWT"}')}.${base64url(JSON.stringify({ iat: now - 60, exp: now + 540, iss: credential.appId }))}`;
  return `${signing}.${base64url(sign("sha256", Buffer.from(signing), credential.key))}`;
}

const LEVELS: Readonly<Record<string, number>> = { read: 1, write: 2, admin: 3 };
export const level = (value: string | undefined): number => (value === undefined ? 0 : (LEVELS[value] ?? 0));

/** What abox needs of the App, and what it may have: permissions.json (the client's install reads it too). */
export const REQUIRED_PERMISSIONS: Readonly<Record<string, string>> = permissions.required;
export const OPTIONAL_PERMISSIONS: Readonly<Record<string, string>> = permissions.optional;

const byteOrder = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** The required permissions `granted` lacks, sorted. */
export function missingPermissions(granted: Readonly<Record<string, string>>): string[] {
  return Object.entries(REQUIRED_PERMISSIONS).filter(([name, want]) => level(granted[name]) < level(want)).map(([name]) => name).sort(byteOrder);
}

/** `name level` for each permission beyond what abox needs or may have, sorted. */
export function extraPermissions(granted: Readonly<Record<string, string>>): string[] {
  return Object.entries(granted)
    .filter(([name, have]) => {
      const want = REQUIRED_PERMISSIONS[name] ?? OPTIONAL_PERMISSIONS[name];
      return want === undefined || level(have) > level(want);
    })
    .map(([name, have]) => `${name} ${have}`)
    .sort(byteOrder);
}

/**
 * What a token of `use` asks for: `api` reads contents and writes issues and pull requests, `git` writes contents (and
 * workflows when accepted), `read` reads.
 */
export function permissionsFor(use: AppUse, installation: Readonly<Record<string, string>> | null = null): Record<string, string> {
  switch (use) {
    case "api":
      return { contents: "read", issues: "write", metadata: "read", pull_requests: "write" };
    case "git":
      return { contents: "write", metadata: "read", ...(level(installation?.workflows) >= level("write") ? { workflows: "write" } : {}) };
    default:
      return { contents: "read", metadata: "read" };
  }
}
