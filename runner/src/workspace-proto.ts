// The workspace helper's wire format (`workspaced.ts` and `workspace.ts`): one operation per connection, JSON lines,
// and a git bundle as `{"bundle":N}` plus exactly N bytes. Neither side half-closes early: the helper reads the end of
// its input as its client gone.
import { createWriteStream, statSync, createReadStream } from "node:fs";
import type { Readable, Writable } from "node:stream";

export const LINE_MAX_BYTES = 64 * 1024;
export const EXPORT_MAX_BYTES = 512 * 1024 * 1024;
export const HAVE_MAX = 64;

const SLUG = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;
export const COMMIT_ID = /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/;
/** At most this many tags of the prepared history go to the agents (the newest: enough for `git describe`). */
export const TAGS_MAX = 200;
/** agentd refuses an export with a larger file: a repo host refuses one anyway, and agentd would read it to scan it. */
export const FILE_MAX_BYTES = 100 * 1024 * 1024;

/** The helper's refusal of a resume whose kept branch its clone lacks: agentd reads it (`run/unit-workspace.ts`). */
export const resumeMissingText = (branch: string): string => `the branch ${branch} to resume is missing`;

export function validSlug(slug: unknown): slug is string {
  if (typeof slug !== "string" || !SLUG.test(slug)) return false;
  return slug.split("/").every((part) => part !== "." && part !== "..");
}

/** git's ref-name shape (git check-ref-format), as the CLI's isBranchName: a base branch, a run's, a kept one. */
export function isBranchName(b: string): boolean {
  if (b === "" || b.length > 255 || b === "@" || b.startsWith("-") || b.endsWith(".") || b.includes("..") || b.includes("@{")) {
    return false;
  }
  if (/[\x00-\x20~^:?*[\\\x7f]/.test(b)) return false;
  return b.split("/").every((c) => c !== "" && !c.startsWith(".") && !c.endsWith(".lock"));
}

/** A repository's clone (`OWNER__REPO`): only the clone, never a slot. */
export function cloneTree(slug: string): string {
  return slug.replace("/", "__");
}

/** A repository's slots: 0 to SLOT_MAX, every one a worktree of its clone (`OWNER__REPO@k`, slot 0 too). */
export const SLOT_MAX = 3;

export const CHANGES_MAX = 1000;

export function validSlot(slot: unknown): slot is number {
  return typeof slot === "number" && Number.isInteger(slot) && slot >= 0 && slot <= SLOT_MAX;
}

export function slotTree(slug: string, slot: number): string {
  return `${cloneTree(slug)}@${slot}`;
}

/**
 * The explorer's tree: `OWNER__REPO@explore`, a worktree of the clone at one commit, detached; never a
 * slot. Neither harness's tree pattern matches its name: its commands get no repository environment and no ABOX_SLOT.
 */
export function exploreTree(slug: string): string {
  return `${cloneTree(slug)}@explore`;
}

/** A project's name (the CLI's `extensionID` pattern): 2 to 32 of a-z, 0-9 and -, starting with a letter. */
const PROJECT_NAME = /^[a-z][a-z0-9-]{1,31}$/;

export function isProjectName(name: unknown): name is string {
  return typeof name === "string" && PROJECT_NAME.test(name);
}

/** A project's slots: `project.NAME@k` at k, slot 0 too (as a repository's). */
export function projectSlotTree(name: string, slot: number): string {
  return `project.${name}@${slot}`;
}

/** A project slot's target for a one-repository request: the member `repo`'s folder `dir` in the project's slot. */
export interface ProjectTarget {
  name: string;
  dir: string;
}

/** A member's folder (and a `keep` entry): a short name or `OWNER__REPO`, never `.`, `..` or `scratch` (any case). */
export function validMemberDir(dir: unknown): dir is string {
  return typeof dir === "string" && /^[A-Za-z0-9_.-]+$/.test(dir) && dir !== "." && dir !== ".." && dir.toLowerCase() !== "scratch";
}

export function validProjectTarget(value: unknown): value is ProjectTarget {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return false;
  const { name, dir } = value as Record<string, unknown>;
  return isProjectName(name) && validMemberDir(dir);
}

/** The slot tree a request works in: the repository's own, or the project's slot it names. */
function requestTree(slug: string, slot: number, project?: ProjectTarget): string {
  return project ? projectSlotTree(project.name, slot) : slotTree(slug, slot);
}

/** One export ref per slot tree, in the clone and in agentd's repository: a project's never meets its member's own. */
export function exportRef(slug: string, slot: number, project?: ProjectTarget): string {
  return `refs/abox/export/${requestTree(slug, slot, project)}`;
}

/** `ABOX_SLOT` in a tree: the slot, or 4 + the slot in a project's (its ports never meet its members' own tasks'). */
export function aboxSlot(slot: number, project?: ProjectTarget): string {
  return String(project ? 4 + slot : slot);
}

/** Empties `scratch/` and removes every other entry not in `keep` (a member worktree through its clone). */
export interface ProjectResetRequest {
  op: "project-reset";
  project: string;
  slot: number;
  keep: string[];
}

/** Every member worktree removed, then the slot's folder; `keep`: each member's work kept first (as `release`'s). */
export interface ProjectReleaseRequest {
  op: "project-release";
  project: string;
  slot: number;
  keep?: boolean;
  /** With `keep`: each member folder's `base`, as `release`'s. */
  bases?: Record<string, string>;
}

/**
 * The projects with a slot's folder under the root, by NAME: agentd cannot read the workspace, and releases the
 * slots of a project no longer configured. Only names that are valid project names are listed; nothing else crosses.
 */
export interface ProjectFoldersRequest {
  op: "project-folders";
}

/** As `slots`: `usable` is a slot folder whose member folders are all usable worktrees. */
export interface ProjectSlotsRequest {
  op: "project-slots";
  project: string;
  /** The members' folders: only they decide a slot's use. Absent: every entry but `scratch`. */
  members?: string[];
}

/** `explore`: the explorer's tree at the target's commit (or `kept`'s head, when the clone has it), detached. */
export type PrepareMode = "build" | "correction" | "seed" | "explore";

export interface PrepareRequest {
  op: "prepare";
  repo: string;
  project?: ProjectTarget;
  /** The agents' clone's `origin`: an https:// URL with no user or password; a local one only under the test setting. */
  remote: string;
  slot?: number;
  branch: string;
  mode: PrepareMode;
  target: string;
  refs: Record<string, string>;
  fresh?: boolean;
  /**
   * A stopped run's kept work continued: the commit that work is based on. The existing branch is checked
   * out as it is (no `-B`, no target), refused when it is missing or does not hold this commit. The answer's `head` is
   * this commit (the delivery diffs from it), wherever the target is now; the target is still fetched.
   */
  resume?: string;
  /**
   * An explore's kept branch (a paused or stopped task's work): the tree is detached at its head when the
   * clone has it (the answer's `kept: true`, `head` that head), else at the target's (`kept: false`). No branch moves.
   */
  kept?: string;
  // An extension's `repo.prepare` commands, run with `bash -lc` after the checkout, in order; the first failure ends
  // the prepare (last message `{ok: false, head, command, code, output, timedOut}`).
  commands?: string[];
}

export function preparableRef(ref: string): boolean {
  return (ref.startsWith("refs/remotes/origin/") || ref.startsWith("refs/tags/")) && !/[\u0000-\u0020\u007f~^:?*[\\]|\.\.|@\{|\/\.|\.lock$|\/$/.test(ref);
}

export interface ExportRequest {
  op: "export";
  repo: string;
  project?: ProjectTarget;
  slot?: number;
  base: string;
  /** Only these paths' changes are exported (the planning run's plan folder); the rest is left and counted. */
  only?: string[];
  /** These paths leave the change (the last phase's plan folder, `keep_plan: false`): out of the index and the tree. */
  drop?: string[];
}

export interface ValidateRequest {
  op: "validate";
  repo: string;
  project?: ProjectTarget;
  slot?: number;
  setup: string[];
  test: string[];
  deadline_ms: number;
  /** The repository's environment (placeholders, plain values, proxy variables) on top of the helper's own. */
  env?: Record<string, string>;
}

/** Ends a run's hold on a slot: its worktree is removed (slot 0's too); the clone is left detached. */
export interface ReleaseRequest {
  op: "release";
  repo: string;
  project?: ProjectTarget;
  slot: number;
  /**
   * A stopped run's work kept first: the tree's changes (tracked, and untracked files that are not ignored)
   * as one local commit on its branch, which stays. The answer's `kept` is `{branch, head}`, or null when nothing was kept.
   */
  keep?: boolean;
  /**
   * With `keep`: the commit the run was prepared on. A clean tree whose head moved past it (the agents' own
   * commits) is kept as it is; without it, a clean tree keeps nothing.
   */
  base?: string;
  /** The explorer's tree removed instead of a slot: no `keep`, no project. */
  explore?: boolean;
}

/** A `release {keep: true}`'s kept work: the tree's branch and its head after the kept commit. */
export interface Kept {
  branch: string;
  head: string;
}

/** A `project-release {keep: true}` answers one entry per member folder. */
export interface KeptMember {
  dir: string;
  kept: Kept | null;
}

/** agentd reads the helper's answer as data: kept work, null, or undefined when it is neither. */
export function readKept(value: unknown): Kept | null | undefined {
  if (value === null) return null;
  if (typeof value !== "object" || Array.isArray(value)) return undefined;
  const { branch, head } = value as Record<string, unknown>;
  if (typeof branch !== "string" || !/^[^\u0000-\u0020\u007f]{1,255}$/.test(branch)) return undefined;
  return typeof head === "string" && COMMIT_ID.test(head) ? { branch, head } : undefined;
}

export function readKeptMembers(value: unknown): KeptMember[] | undefined {
  if (!Array.isArray(value) || value.length > 64) return undefined;
  const members: KeptMember[] = [];
  for (const entry of value as unknown[]) {
    const { dir, kept } = typeof entry === "object" && entry !== null ? (entry as Record<string, unknown>) : {};
    const read = readKept(kept);
    if (!validMemberDir(dir) || read === undefined) return undefined;
    members.push({ dir, kept: read });
  }
  return members;
}

export interface ChangesRequest {
  op: "changes";
  repo: string;
  project?: ProjectTarget;
  slot: number;
  base: string;
}

/** What a drawing shows of a tree's change: at most this many changed files, and of the repository's own this many names. */
export const FILES_MAX = 150;
export const TREE_MAX = 96;

/** The files changed since `base`, for a drawing. `near`: the repository's files too, those under these paths first. */
export interface FilesRequest {
  op: "files";
  repo: string;
  project?: ProjectTarget;
  slot: number;
  base: string;
  near?: string[];
}

/** A changed file: its name and how many lines. Null: a binary, a link or a very large one. */
export interface TreeFile {
  path: string;
  how: "added" | "edited" | "deleted";
  added: number | null;
  removed: number | null;
}

export interface TreeFiles {
  files: TreeFile[];
  more: number;
  tree?: { paths: string[]; more: number };
}

/** agentd reads the helper's `files` answer as data: undefined when it is none. */
export function readFiles(value: Record<string, unknown>): TreeFiles | undefined {
  const whole = (one: unknown): one is number => typeof one === "number" && Number.isSafeInteger(one) && one >= 0;
  const path = (one: unknown): one is string => typeof one === "string" && one !== "";
  const file = (one: unknown): one is TreeFile => {
    const { path: name, how, added, removed } = (one ?? {}) as Record<string, unknown>;
    return path(name) && (how === "added" || how === "edited" || how === "deleted") && (added === null || whole(added)) && (removed === null || whole(removed));
  };
  const { files, more, tree } = value;
  if (!Array.isArray(files) || files.length > FILES_MAX || !files.every(file) || !whole(more)) return undefined;
  if (tree === undefined) return { files, more };
  const { paths, more: others } = (tree ?? {}) as Record<string, unknown>;
  return Array.isArray(paths) && paths.length <= TREE_MAX && paths.every(path) && whole(others) ? { files, more, tree: { paths, more: others } } : undefined;
}

/** Which slots have a tree (read-only): `present` is any directory there, `usable` a working clone or worktree. */
export interface SlotsRequest {
  op: "slots";
  repo: string;
}

export interface CommandLine {
  command: string;
  code: number;
  output: string;
  timedOut: boolean;
}

export class ProtocolError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ProtocolError";
  }
}

const HIGH_WATER = 1024 * 1024;

export class FrameReader {
  private readonly input: Readable;
  private buffer: Buffer = Buffer.alloc(0);
  private ended = false;
  private failure: Error | null = null;
  private waiter: (() => void) | null = null;

  constructor(input: Readable) {
    this.input = input;
    input.on("data", (chunk: Buffer) => {
      this.buffer = this.buffer.length === 0 ? chunk : Buffer.concat([this.buffer, chunk]);
      if (this.buffer.length > HIGH_WATER) input.pause();
      this.wake();
    });
    input.on("end", () => {
      this.ended = true;
      this.wake();
    });
    input.on("close", () => {
      this.ended = true;
      this.wake();
    });
    input.on("error", (error: Error) => {
      this.failure = error;
      this.wake();
    });
  }

  get closed(): boolean {
    return this.ended || this.failure !== null;
  }

  private wake(): void {
    const waiter = this.waiter;
    this.waiter = null;
    waiter?.();
  }

  private take(count: number): Buffer {
    const chunk = this.buffer.subarray(0, count);
    this.buffer = this.buffer.subarray(count);
    if (this.buffer.length <= HIGH_WATER && this.input.isPaused()) this.input.resume();
    return chunk;
  }

  private async more(): Promise<void> {
    if (this.failure) throw this.failure;
    if (this.input.isPaused()) this.input.resume();
    if (this.ended) throw new ProtocolError("the connection ended early");
    await new Promise<void>((resolve) => {
      this.waiter = resolve;
    });
  }

  async line(max = LINE_MAX_BYTES): Promise<string> {
    for (;;) {
      const index = this.buffer.indexOf(0x0a);
      if (index >= 0) {
        if (index > max) throw new ProtocolError(`a message longer than ${max} bytes`);
        const line = this.take(index + 1).subarray(0, index).toString("utf8");
        return line;
      }
      if (this.buffer.length > max) throw new ProtocolError(`a message longer than ${max} bytes`);
      await this.more();
    }
  }

  async message(max = LINE_MAX_BYTES): Promise<Record<string, unknown>> {
    const line = await this.line(max);
    let parsed: unknown;
    try {
      parsed = JSON.parse(line);
    } catch {
      throw new ProtocolError("a message that is not JSON");
    }
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
      throw new ProtocolError("a message that is not a JSON object");
    }
    return parsed as Record<string, unknown>;
  }

  async bytesTo(path: string, count: number): Promise<void> {
    const out = createWriteStream(path, { flags: "wx", mode: 0o600 });
    // a write error (a full disk) is the caller's error, never an unhandled rejection
    let failure: Error | null = null;
    const closed = new Promise<void>((resolve) => {
      out.on("close", () => resolve());
      out.on("error", (error) => {
        failure = error;
        resolve();
      });
    });
    let left = count;
    try {
      while (left > 0 && !failure) {
        if (this.buffer.length === 0) await this.more();
        const chunk = this.take(Math.min(left, this.buffer.length));
        left -= chunk.length;
        if (!out.write(chunk)) {
          await new Promise<void>((resolve) => {
            out.once("drain", () => resolve());
            out.once("error", () => resolve());
            out.once("close", () => resolve());
          });
        }
      }
    } finally {
      out.end();
      await closed;
    }
    if (failure) throw new ProtocolError(`could not write the bundle: ${(failure as Error).message}`);
  }

  async skip(count: number): Promise<void> {
    let left = count;
    while (left > 0) {
      if (this.buffer.length === 0) await this.more();
      left -= this.take(Math.min(left, this.buffer.length)).length;
    }
  }
}

export function writeMessage(output: Writable, message: Record<string, unknown>): Promise<void> {
  return writeChunk(output, `${JSON.stringify(message)}\n`);
}

function writeChunk(output: Writable, chunk: string | Buffer): Promise<void> {
  return new Promise((resolve, reject) => {
    output.write(chunk, (error) => (error ? reject(error) : resolve()));
  });
}

export async function writeBundle(output: Writable, path: string | null): Promise<void> {
  if (path === null) {
    await writeMessage(output, { bundle: 0 });
    return;
  }
  const size = statSync(path).size;
  await writeMessage(output, { bundle: size });
  for await (const chunk of createReadStream(path)) {
    await writeChunk(output, chunk as Buffer);
  }
}

export function bundleSize(message: Record<string, unknown>): number {
  const size = message.bundle;
  if (typeof size !== "number" || !Number.isSafeInteger(size) || size < 0) {
    throw new ProtocolError("a bundle message without a valid size");
  }
  return size;
}

export function errorOf(message: Record<string, unknown>): string | null {
  return typeof message.error === "string" ? message.error : null;
}
