// Memory's stack for compose.ts and main.ts: identities, Docker calls, database helpers. The containers', user's and
// database's names, the data folder and compose.yaml's project are Memory's identities: changing one loses the data or
// strands the running stack.
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { closeSync, mkdtempSync, openSync, readFileSync, readSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

export const api = "abox-hindsight";
export const container = "abox-hindsight-db";
export const user = "hindsight";
export const database = "hindsight";
export const dataDir = "/var/lib/hindsight";
const magic = "PGDMP";

export type Env = Record<string, string | undefined>;

// Io: what a hook or the service program reaches outside itself, injectable for the tests. env is every docker call's
// environment: its PATH finds docker, and its DOCKER_CONFIG is a private folder (/root is hidden in the sandbox).
export interface Io {
  env: Env;
  sleep(ms: number): void;
  now(): number;
  say(msg: string): void;
  warn(msg: string): void;
}

export class Failure extends Error {}

export function fail(msg: string): never {
  throw new Failure(msg);
}

export function sleep(ms: number): void {
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);
}

// dockerConfig: a fresh folder for the Docker CLI's own files, under the private /tmp.
export function dockerConfig(): string {
  return mkdtempSync(join(tmpdir(), "abox-docker-"));
}

// hostIo: the real one over env, its DOCKER_CONFIG made for this run.
export function hostIo(env: Env, log: (line: string) => void): Io {
  return {
    env: { ...env, DOCKER_CONFIG: dockerConfig() },
    sleep,
    now: Date.now,
    say: (msg) => log(`hindsight: ${msg}`),
    warn: (msg) => log(`hindsight: ${msg}`),
  };
}

// withIo runs work with a real Io and removes its DOCKER_CONFIG after; a Failure is thrown on with Memory's prefix.
export async function withIo<T>(env: Env, log: (line: string) => void, work: (io: Io) => T): Promise<T> {
  const io = hostIo(env, log);
  try {
    return work(io);
  } catch (e) {
    throw e instanceof Failure ? new Failure(`hindsight: ${e.message}`) : e;
  } finally {
    rmSync(io.env.DOCKER_CONFIG ?? "", { recursive: true, force: true });
  }
}

type Stdio = (number | "ignore" | "inherit" | "pipe")[];

export function docker(io: Io, args: string[], stdio: Stdio = ["ignore", "ignore", "inherit"]): boolean {
  return spawnSync("docker", args, { env: io.env, stdio }).status === 0;
}

export function dockerOut(io: Io, args: string[]): string {
  const r = spawnSync("docker", args, { env: io.env, encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
  return r.status === 0 ? r.stdout.trim() : "";
}

export function hasImage(io: Io, ref: string): boolean {
  return docker(io, ["image", "inspect", ref], ["ignore", "ignore", "ignore"]);
}

export function running(io: Io, name = container): boolean {
  return dockerOut(io, ["container", "inspect", "--format", "{{.State.Running}}", name]) === "true";
}

export function isReady(io: Io): boolean {
  return docker(io, ["exec", container, "pg_isready", "-U", user, "-d", database], ["ignore", "ignore", "ignore"]);
}

// ready waits up to two minutes for PostgreSQL to accept connections.
export function ready(io: Io): boolean {
  for (let tried = 0; tried < 60; tried++) {
    if (isReady(io)) {
      return true;
    }
    io.sleep(2000);
  }
  return false;
}

// pgvector: the vector extension's version in Memory's database, "" when it has none or does not answer.
export function pgvector(io: Io): string {
  return dockerOut(io, ["exec", container, "psql", "-U", user, "-d", database, "-tAc",
    "SELECT extversion FROM pg_extension WHERE extname='vector'"]).replace(/\s+/g, "");
}

// sql runs each statement on its own (CREATE DATABASE takes no transaction), from the server's own database: Memory's
// can be renamed. Its notices (a database that is not there to drop) stay out. False: one failed, and none after it ran.
export function sql(io: Io, ...statements: string[]): boolean {
  return docker(io, ["exec", "-e", "PGOPTIONS=-c client_min_messages=warning", container, "psql", "-U", user, "-d", "postgres",
    "-qv", "ON_ERROR_STOP=1", ...statements.flatMap((s) => ["-c", s])]);
}

// images: the release's pinned images (ABOX_EXT_IMAGES, NAME to REPO:TAG@sha256:HEX), Memory's two required.
export function images(env: Env): Record<string, string> {
  let parsed: unknown;
  try {
    parsed = JSON.parse(env.ABOX_EXT_IMAGES ?? "");
  } catch {
    fail("ABOX_EXT_IMAGES is not set to the extension's images (JSON)");
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    fail("ABOX_EXT_IMAGES is not a JSON object");
  }
  const out: Record<string, string> = {};
  for (const [name, ref] of Object.entries(parsed)) {
    if (typeof ref !== "string" || !/^[a-z0-9][^\s@]*@sha256:[0-9a-f]{64}$/.test(ref)) {
      fail(`ABOX_EXT_IMAGES.${name} is not an image pinned by its digest`);
    }
    out[name] = ref;
  }
  for (const name of ["hindsight", "db"]) {
    if (!out[name]) {
      fail(`ABOX_EXT_IMAGES has no image ${name}`);
    }
  }
  return out;
}

export function sha256(path: string): string {
  const hash = createHash("sha256");
  const fd = openSync(path, "r");
  const buf = Buffer.alloc(1 << 20);
  try {
    for (let n = readSync(fd, buf); n > 0; n = readSync(fd, buf)) {
      hash.update(buf.subarray(0, n));
    }
  } finally {
    closeSync(fd);
  }
  return hash.digest("hex");
}

export function isDump(path: string): boolean {
  const fd = openSync(path, "r");
  const head = Buffer.alloc(magic.length);
  try {
    readSync(fd, head, 0, head.length, 0);
  } finally {
    closeSync(fd);
  }
  return head.toString("latin1") === magic;
}

// newestDump: the newest hindsight-YYYYmmdd-HHMMSS.dump in dir (the names sort by time), "" when none.
export function newestDump(dir: string): string {
  const names = readdirSync(dir).filter((n) => /^hindsight-\d{8}-\d{6}\.dump$/.test(n)).sort();
  return names.length > 0 ? `${dir}/${names[names.length - 1]}` : "";
}

// checksum: "ok", "none" (no .sha256 beside it) or "bad" (one that does not name the file with its hash).
export function checksum(path: string): "ok" | "none" | "bad" {
  let text: string;
  try {
    text = readFileSync(`${path}.sha256`, "utf8");
  } catch {
    return "none";
  }
  const name = path.slice(path.lastIndexOf("/") + 1);
  const want = sha256(path);
  return text.split("\n").some((l) => l.trim() === `${want}  ${name}`) ? "ok" : "bad";
}
