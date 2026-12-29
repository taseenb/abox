/** agentd's checks of an export's bundle (`workspace.ts`): its header, its pack through index-pack, its largest file. */
import { spawn } from "node:child_process";
import { closeSync, createReadStream, openSync, readSync } from "node:fs";

import { LOCAL_ARGS, UNTRUSTED_ENV, type Git } from "./git.js";
import type { SpawnResult } from "../../contracts/lib/run.js";
import { ExportRefusedError } from "./workspace.js";
import { COMMIT_ID } from "./workspace-proto.js";

interface BundleHeader {
  heads: string[];
  prerequisites: string[];
  packOffset: number;
}

const BUNDLE_HEADER_MAX = 64 * 1024;

export function readBundleHeader(file: string): BundleHeader {
  const fd = openSync(file, "r");
  let bytes: Buffer;
  try {
    bytes = Buffer.alloc(BUNDLE_HEADER_MAX);
    bytes = bytes.subarray(0, readSync(fd, bytes, 0, BUNDLE_HEADER_MAX, 0));
  } finally {
    closeSync(fd);
  }
  const end = bytes.indexOf("\n\n");
  if (end < 0) throw new ExportRefusedError("the export is not a git bundle");
  const lines = bytes.subarray(0, end).toString("utf8").split("\n");
  const version = lines.shift();
  if (version !== "# v2 git bundle" && version !== "# v3 git bundle") throw new ExportRefusedError("the export is not a git bundle");
  const header: BundleHeader = { heads: [], prerequisites: [], packOffset: end + 2 };
  for (const line of lines) {
    if (line.startsWith("@")) {
      if (version !== "# v3 git bundle" || !/^@object-format=(?:sha1|sha256)$/.test(line)) {
        throw new ExportRefusedError("the export's bundle has a capability agentd does not take");
      }
    } else if (line.startsWith("-")) {
      const id = line.slice(1).split(" ")[0] ?? "";
      if (!COMMIT_ID.test(id)) throw new ExportRefusedError("the export's bundle header is malformed");
      header.prerequisites.push(id);
    } else {
      header.heads.push(line);
    }
  }
  return header;
}

const INDEX_TIMEOUT_MS = 10 * 60_000;

/** Bounded in memory and time: a pack within the size limit can still hold objects that take gigabytes or hours to unpack. */
export function indexPack(git: Git, cwd: string, file: string, offset: number, timeoutMs = INDEX_TIMEOUT_MS): Promise<SpawnResult> {
  return new Promise((resolve, reject) => {
    const child = spawn(git.binary, [...LOCAL_ARGS, "index-pack", "--stdin", "--strict", "--fix-thin"], {
      cwd,
      env: { ...git.environment(), ...UNTRUSTED_ENV },
      stdio: ["pipe", "pipe", "pipe"],
    });
    const out: Buffer[] = [];
    const err: Buffer[] = [];
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      child.kill("SIGKILL");
    }, timeoutMs);
    child.stdout.on("data", (chunk: Buffer) => out.push(chunk));
    child.stderr.on("data", (chunk: Buffer) => {
      if (err.length < 256) err.push(chunk);
    });
    child.on("error", (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.stdin.on("error", () => undefined);
    child.on("close", (code) => {
      clearTimeout(timer);
      if (timedOut) reject(new ExportRefusedError("git took too long to read the export"));
      else resolve({ code: code ?? -1, stdout: Buffer.concat(out).toString("utf8"), stderr: Buffer.concat(err).toString("utf8"), timedOut });
    });
    createReadStream(file, { start: offset }).pipe(child.stdin);
  });
}

export async function largestNewBlob(git: Git, cwd: string, base: string, commit: string): Promise<number> {
  const listed = await git.tryRun(["diff-tree", "-r", "-z", "--no-renames", "--no-commit-id", base, commit], { cwd });
  if (listed.code !== 0 || listed.truncated) throw new ExportRefusedError("agentd could not list the export's files");
  const ids: string[] = [];
  for (const field of listed.stdout.split("\0")) {
    const match = /^:\d+ (\d+) [0-9a-f]+ ([0-9a-f]+) [A-Z]/.exec(field);
    if (match && match[1] !== "160000" && !/^0+$/.test(match[2]!)) ids.push(match[2]!);
  }
  if (ids.length === 0) return 0;
  const sizes = await git.tryRun(["cat-file", "--batch-check=%(objectsize)"], { cwd, input: `${ids.join("\n")}\n` });
  if (sizes.code !== 0) throw new ExportRefusedError("agentd could not size the export's files");
  return Math.max(0, ...sizes.stdout.split("\n").map((line) => Number(line.trim())).filter(Number.isFinite));
}
