/**
 * agentd's side of the workspace helper (the agents' account). Its answers are checked like anything the agents produced:
 * an export is fetched with fsck into one ref, its parent must be the prepared commit, at most EXPORT_MAX_BYTES.
 */
import { mkdtempSync, rmSync } from "node:fs";
import { connect, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { prepareCommands } from "./extensions.js";
import { indexPack, largestNewBlob, readBundleHeader } from "./workspace-bundle.js";
import type { Git } from "./git.js";
import {
  bundleSize,
  CHANGES_MAX,
  readFiles,
  type TreeFiles,
  COMMIT_ID,
  errorOf,
  EXPORT_MAX_BYTES,
  exportRef,
  FILE_MAX_BYTES,
  FrameReader,
  HAVE_MAX,
  isProjectName,
  preparableRef,
  ProtocolError,
  readKept,
  readKeptMembers,
  TAGS_MAX,
  validSlot,
  type ProjectTarget,
  writeBundle,
  writeMessage,
  type CommandLine,
  type Kept,
  type KeptMember,
  type PrepareMode,
} from "./workspace-proto.js";

export const DEFAULT_WORKSPACE_SOCKET = "/run/abox-workspace/socket";

const OPERATION_TIMEOUT_MS = 30 * 60_000;
const SHORT_OPERATION_MS = 5 * 60_000;
const CHANGES_LINE_MAX = CHANGES_MAX * 4096 + 1024;
/** A project's member folder on a one-repository request. */
const target = (project?: ProjectTarget): { project?: ProjectTarget } => (project ? { project } : {});
const VALIDATE_GRACE_MS = 60_000;

/** `transient`: no answer or a broken connection (a delivery stays pending); otherwise it refused. */
export class WorkspaceError extends Error {
  readonly transient: boolean;

  constructor(message: string, transient = false) {
    super(message);
    this.transient = transient;
    this.name = "WorkspaceError";
  }
}

/** An extension's prepare command failed in the agents' tree: not retried on a fresh clone (the clone was fine). */
export class PrepareCommandError extends Error {
  readonly command: string;
  readonly code: number | null;

  constructor(command: string, code: number | null, output: string, timedOut: boolean) {
    const what = timedOut ? "did not finish in time" : `failed (exit ${code ?? "none"})`;
    const said = cleanText(output);
    super(`the prepare command \`${cleanText(command)}\` ${what}${said ? `: ${said}` : ""}`);
    this.command = command;
    this.code = code;
    this.name = "PrepareCommandError";
  }
}

export class ExportTooLargeError extends Error {
  constructor() {
    super(`the change is larger than abox takes (${EXPORT_MAX_BYTES / (1024 * 1024)} MiB of git objects)`);
    this.name = "ExportTooLargeError";
  }
}

export class ExportRefusedError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ExportRefusedError";
  }
}

interface PrepareOptions {
  git: Git;
  repoDir: string;
  repo: string;
  slot?: number;
  branch: string;
  mode: PrepareMode;
  target: string;
  also?: string[];
  commands?: string[];
  project?: ProjectTarget;
  /** A stopped run's kept branch checked out as it is, prepared on its base (this commit), which it holds. */
  resume?: string;
  /** An explore's kept branch: the agents' clone holds it, the helper checks out its head when there. */
  kept?: string;
}

interface PrepareResult {
  prepared: boolean;
  /** An explore's tree on its kept branch: that branch's head, as the helper read it (agentd's clone does not hold it). */
  kept?: string;
}

interface ExportResult {
  commit: string;
  tree: string;
}

type Changes = { paths: string[] } | { tooMany: true };

interface ValidateOutcome {
  results: Array<CommandLine & { kind: "setup" | "tests"; ms: number }>;
  timeout: "setup" | "tests" | null;
}

interface Connection {
  socket: Socket;
  reader: FrameReader;
  timer: NodeJS.Timeout;
}

/** Kept work the helper answered, read as data: what agentd cannot read is refused. */
function readable<T>(value: T | undefined): T {
  if (value === undefined) throw new WorkspaceError("the workspace helper sent kept work agentd cannot read");
  return value;
}

/** The helper's words may be published: no control character, at most 1000 characters. */
function cleanText(text: string): string {
  const flat = text.replace(/[\u0000-\u001f\u007f]+/g, " ").trim();
  return flat.length > 1000 ? `${flat.slice(0, 1000)}…` : flat;
}

export class WorkspaceClient {
  private readonly socketPath: string;
  private readonly commands: () => string[];

  constructor(socketPath: string = DEFAULT_WORKSPACE_SOCKET, commands: () => string[] = prepareCommands) {
    this.socketPath = socketPath;
    this.commands = commands;
  }

  private open(timeoutMs: number): Promise<Connection> {
    return new Promise((resolve, reject) => {
      const socket = connect(this.socketPath);
      const failed = (error: Error): void => {
        socket.destroy();
        reject(new WorkspaceError(`the workspace helper does not answer: ${error.message}`, true));
      };
      socket.once("error", failed);
      socket.once("connect", () => {
        socket.off("error", failed);
        socket.on("error", () => undefined);
        const reader = new FrameReader(socket);
        const timer = setTimeout(() => socket.destroy(new Error("the workspace helper took too long")), timeoutMs);
        resolve({ socket, reader, timer });
      });
    });
  }

  private close(connection: Connection): void {
    clearTimeout(connection.timer);
    connection.socket.destroy();
  }

  private async answer(connection: Connection, max?: number): Promise<Record<string, unknown>> {
    let message: Record<string, unknown>;
    try {
      message = await connection.reader.message(max);
    } catch (error) {
      throw new WorkspaceError(`the workspace helper did not finish: ${error instanceof Error ? error.message : String(error)}`, true);
    }
    const error = errorOf(message);
    if (error !== null) throw new WorkspaceError(`the workspace helper refused: ${cleanText(error)}`);
    return message;
  }

  /** Resets the agents' tree to the target (seeds it when missing), sending the target, `also` and its newest tags. */
  async prepare(options: PrepareOptions): Promise<PrepareResult> {
    // a seed makes the clone only: no tree to run them in
    const commands = options.mode === "seed" ? [] : (options.commands ?? this.commands());
    try {
      return await this.prepareOnce(options, commands, false);
    } catch (error) {
      // a clone the helper cannot bring up to date is rebuilt once from the full bundle; a seed, an explore or a
      // resume never replaces a clone: a fresh clone would lose the kept branch
      if (options.mode === "seed" || options.mode === "explore" || options.resume !== undefined || !(error instanceof WorkspaceError) || error.transient) throw error;
      return await this.prepareOnce(options, commands, true);
    }
  }

  private async prepareOnce(options: PrepareOptions, commands: string[], fresh: boolean): Promise<PrepareResult> {
    const { git, repoDir } = options;
    const cwd = repoDir;
    const refs: Record<string, string> = {};
    for (const ref of [options.target, ...(options.also ?? [])]) {
      refs[ref] = (await git.run(["rev-parse", "--verify", ref], { cwd })).trim();
    }
    const tags = await git.tryRun(
      ["for-each-ref", `--merged=${refs[options.target]}`, "--sort=-creatordate", `--count=${TAGS_MAX}`, "--format=%(objectname) %(refname)", "refs/tags"],
      { cwd },
    );
    if (tags.code === 0) {
      for (const line of tags.stdout.split("\n")) {
        const [id, ref] = line.trim().split(" ");
        if (id && ref && COMMIT_ID.test(id) && preparableRef(ref)) refs[ref] = id;
      }
    }
    if (options.resume !== undefined && !COMMIT_ID.test(options.resume)) throw new WorkspaceError("the kept work's base is not a commit id");
    // the commit the tree is prepared on: a resume's kept base, else the target's
    const commit = options.resume ?? (refs[options.target] as string);
    // the agents' clone names the repository's remote as the repo host gives it (never a credential)
    const remote = await git.remoteOf(options.repo);
    const connection = await this.open(OPERATION_TIMEOUT_MS);
    const scratch = mkdtempSync(join(tmpdir(), "abox-prepare-"));
    try {
      await writeMessage(connection.socket, {
        op: "prepare",
        repo: options.repo,
        remote,
        slot: options.slot ?? 0,
        ...target(options.project),
        branch: options.branch,
        mode: options.mode,
        target: options.target,
        refs,
        ...(fresh ? { fresh: true } : {}),
        ...(options.resume !== undefined ? { resume: options.resume } : {}),
        ...(options.kept !== undefined ? { kept: options.kept } : {}),
        ...(commands.length > 0 ? { commands } : {}),
      });
      const first = await this.answer(connection);
      const have = Array.isArray(first.have) ? first.have.filter((id): id is string => typeof id === "string" && COMMIT_ID.test(id)) : [];
      if (options.mode === "seed" && first.exists === true) {
        await this.answer(connection);
        return { prepared: false };
      }
      const known: string[] = [];
      for (const id of have.slice(0, HAVE_MAX)) {
        if ((await git.tryRun(["cat-file", "-e", `${id}^{commit}`], { cwd })).code === 0) known.push(id);
      }
      // Commits the clone has (or their ancestors) are not sent again; one rev-list per ref.
      const send: string[] = [];
      for (const [ref, id] of Object.entries(refs)) {
        const tagObject = (await git.tryRun(["cat-file", "-t", id], { cwd })).stdout.trim() !== "commit";
        const left = known.length === 0 || tagObject ? null : await git.tryRun(["rev-list", "-n", "1", id, "--not", ...known], { cwd });
        if (!left || left.code !== 0 || left.stdout.trim() !== "") send.push(ref);
      }
      if (send.length === 0) {
        await writeBundle(connection.socket, null);
      } else {
        const file = join(scratch, "prepare.bundle");
        await git.run(["bundle", "create", "-q", file, ...send, ...known.map((id) => `^${id}`)], { cwd });
        await writeBundle(connection.socket, file);
      }
      const last = await this.answer(connection);
      if (last.ok === false && last.head === commit && typeof last.command === "string") {
        const code = typeof last.code === "number" ? last.code : null;
        throw new PrepareCommandError(last.command, code, typeof last.output === "string" ? last.output : "", last.timedOut === true);
      }
      const kept = options.kept !== undefined && last.kept === true && typeof last.head === "string" && COMMIT_ID.test(last.head) ? last.head : null;
      if (last.ok !== true || (last.head !== commit && kept === null)) throw new WorkspaceError("the workspace helper did not reset the working tree");
      return kept === null ? { prepared: true } : { prepared: true, kept };
    } finally {
      this.close(connection);
      rmSync(scratch, { recursive: true, force: true });
    }
  }

  /** The slot's change as one commit on `base`, or null; its pack goes through `git index-pack --strict`. */
  async export(options: { git: Git; repoDir: string; repo: string; base: string; slot?: number; project?: ProjectTarget; only?: readonly string[]; drop?: readonly string[] }): Promise<ExportResult | null> {
    const { git, repoDir, base } = options;
    const slot = options.slot ?? 0;
    const ref = exportRef(options.repo, slot, options.project);
    const cwd = repoDir;
    const connection = await this.open(OPERATION_TIMEOUT_MS);
    const scratch = mkdtempSync(join(tmpdir(), "abox-export-"));
    try {
      await writeMessage(connection.socket, { op: "export", repo: options.repo, slot, base, ...target(options.project), ...(options.only ? { only: [...options.only] } : {}), ...(options.drop ? { drop: [...options.drop] } : {}) });
      const first = await this.answer(connection);
      if (first.changes === false) return null;
      let size: number;
      try {
        size = bundleSize(first);
      } catch (error) {
        throw new WorkspaceError(`the workspace helper did not finish: ${(error as ProtocolError).message}`);
      }
      if (size > EXPORT_MAX_BYTES) throw new ExportTooLargeError();
      const file = join(scratch, "export.bundle");
      try {
        await connection.reader.bytesTo(file, size);
      } catch (error) {
        throw new WorkspaceError(`the workspace helper did not finish: ${error instanceof Error ? error.message : String(error)}`);
      }
      const last = await this.answer(connection);
      const commit = typeof last.commit === "string" ? last.commit : "";
      if (last.ok !== true || !COMMIT_ID.test(commit)) throw new WorkspaceError("the workspace helper did not name its export");

      const header = readBundleHeader(file);
      if (header.heads.length !== 1 || header.heads[0] !== `${commit} ${ref}`) {
        throw new ExportRefusedError(`the export is not one commit under ${ref}`);
      }
      for (const id of header.prerequisites) {
        if ((await git.tryRun(["cat-file", "-e", `${id}^{commit}`], { cwd })).code !== 0) {
          throw new ExportRefusedError("the export stands on a commit agentd does not have");
        }
      }
      const indexed = await indexPack(git, cwd, file, header.packOffset);
      if (indexed.code !== 0) {
        throw new ExportRefusedError(`git refused the export: ${indexed.stderr.trim().split("\n").slice(-3).join(" ")}`);
      }
      const got = await git.tryRun(["rev-parse", "-q", "--verify", `${commit}^{commit}`], { cwd });
      const parents = await git.tryRun(["rev-list", "--parents", "-n", "1", commit], { cwd });
      if (got.code !== 0 || got.stdout.trim() !== commit || parents.stdout.trim() !== `${commit} ${base}`) {
        throw new ExportRefusedError("the export is not one commit on the prepared one");
      }
      await git.run(["update-ref", ref, commit], { cwd });
      const tree = (await git.run(["rev-parse", `${commit}^{tree}`], { cwd })).trim();
      const big = await largestNewBlob(git, cwd, base, commit);
      if (big > FILE_MAX_BYTES) {
        throw new ExportRefusedError(`the change has a file larger than abox takes (${FILE_MAX_BYTES / (1024 * 1024)} MiB)`);
      }
      return { commit, tree };
    } finally {
      this.close(connection);
      rmSync(scratch, { recursive: true, force: true });
    }
  }

  async validate(options: {
    repo: string;
    slot?: number;
    project?: ProjectTarget;
    setup: string[];
    test: string[];
    deadlineMs: number;
    env?: Record<string, string>;
    signal?: AbortSignal;
  }): Promise<ValidateOutcome> {
    if (options.signal?.aborted) throw new WorkspaceError("the validation was stopped", true);
    const connection = await this.open(Math.max(0, options.deadlineMs) + VALIDATE_GRACE_MS);
    const stop = (): void => void connection.socket.destroy(new Error("the validation was stopped"));
    options.signal?.addEventListener("abort", stop, { once: true });
    try {
      await writeMessage(connection.socket, {
        op: "validate",
        repo: options.repo,
        slot: options.slot ?? 0,
        ...target(options.project),
        setup: options.setup,
        test: options.test,
        deadline_ms: options.deadlineMs,
        ...(options.env && Object.keys(options.env).length > 0 ? { env: options.env } : {}),
      });
      const outcome: ValidateOutcome = { results: [], timeout: null };
      let since = performance.now();
      const expected = [
        ...options.setup.map((command) => ({ kind: "setup", command })),
        ...options.test.map((command) => ({ kind: "tests", command })),
      ];
      for (;;) {
        const message = await this.answer(connection);
        if (message.done === true) return outcome;
        if (message.timeout === "setup" || message.timeout === "tests") {
          outcome.timeout = message.timeout;
          continue;
        }
        const kind = message.kind;
        if (
          (kind !== "setup" && kind !== "tests") ||
          typeof message.command !== "string" ||
          typeof message.code !== "number" ||
          typeof message.output !== "string" ||
          typeof message.timedOut !== "boolean"
        ) {
          throw new WorkspaceError("the workspace helper sent a result agentd cannot read");
        }
        const want = expected[outcome.results.length];
        if (!want || want.kind !== kind || want.command !== message.command) {
          throw new WorkspaceError("the workspace helper reported a command agentd did not ask for");
        }
        const now = performance.now();
        outcome.results.push({
          kind,
          command: message.command,
          code: message.code,
          output: message.output,
          timedOut: message.timedOut,
          ms: Math.round(now - since),
        });
        since = now;
      }
    } finally {
      options.signal?.removeEventListener("abort", stop);
      this.close(connection);
    }
  }

  /** `keep`: the tree's changes committed to its branch first; `base`: a clean tree past it kept as it is. Its branch and head, or null. */
  async release(options: { repo: string; slot: number; project?: ProjectTarget; keep?: true; base?: string; explore?: true }): Promise<Kept | null> {
    const keep = options.keep ? { keep: true, ...(options.base !== undefined ? { base: options.base } : {}) } : {};
    const answer = await this.ok({ op: "release", repo: options.repo, slot: options.slot, ...target(options.project), ...keep, ...(options.explore ? { explore: true } : {}) }, "release the slot");
    return options.keep ? readable(readKept(answer.kept)) : null;
  }

  /** A project slot made ready: `scratch/` emptied, every member folder not in `keep` removed. */
  async projectReset(options: { project: string; slot: number; keep: string[] }): Promise<void> {
    await this.ok({ op: "project-reset", project: options.project, slot: options.slot, keep: options.keep }, "reset the project slot");
  }

  /** A project slot let go: every member worktree removed, then the slot's folder; `keep` and `bases` (each folder's) as `release`'s, one entry per member. */
  async projectRelease(options: { project: string; slot: number; keep?: true; bases?: Record<string, string> }): Promise<KeptMember[]> {
    const answer = await this.ok({ op: "project-release", project: options.project, slot: options.slot, ...(options.keep ? { keep: true, ...(options.bases ? { bases: options.bases } : {}) } : {}) }, "release the project slot");
    return options.keep ? readable(readKeptMembers(answer.kept)) : [];
  }

  /** The projects with a folder in the workspace (a slot's), by NAME: a name that is not a project's is refused. */
  async projectFolders(): Promise<string[]> {
    const { names } = await this.ask({ op: "project-folders" });
    if (!Array.isArray(names) || !names.every((name) => isProjectName(name))) throw new WorkspaceError("the workspace helper sent project folders agentd cannot read");
    return names as string[];
  }

  async projectSlots(options: { project: string; members?: string[] }): Promise<{ present: number[]; usable: number[] }> {
    return await this.slotList({ op: "project-slots", project: options.project, ...(options.members !== undefined ? { members: options.members } : {}) });
  }

  /** An operation of one message and one answer. */
  private async ask(message: Record<string, unknown>, max?: number): Promise<Record<string, unknown>> {
    const connection = await this.open(SHORT_OPERATION_MS);
    try {
      await writeMessage(connection.socket, message);
      return await this.answer(connection, max);
    } finally {
      this.close(connection);
    }
  }

  private async ok(message: Record<string, unknown>, what: string): Promise<Record<string, unknown>> {
    const answer = await this.ask(message);
    if (answer.ok !== true) throw new WorkspaceError(`the workspace helper did not ${what}`);
    return answer;
  }

  async slots(options: { repo: string }): Promise<{ present: number[]; usable: number[] }> {
    return await this.slotList({ op: "slots", repo: options.repo });
  }

  private async slotList(message: Record<string, unknown>): Promise<{ present: number[]; usable: number[] }> {
    const answer = await this.ask(message);
    const list = (value: unknown): number[] => {
      if (!Array.isArray(value) || !value.every((slot) => validSlot(slot))) throw new WorkspaceError("the workspace helper sent slots agentd cannot read");
      return value as number[];
    };
    return { present: list(answer.present), usable: list(answer.usable) };
  }

  async changes(options: { repo: string; slot: number; base: string; project?: ProjectTarget }): Promise<Changes> {
    const answer = await this.ask({ op: "changes", repo: options.repo, slot: options.slot, base: options.base, ...target(options.project) }, CHANGES_LINE_MAX);
    if (answer.too_many === true) return { tooMany: true };
    const paths = answer.paths;
    if (!Array.isArray(paths) || paths.length > CHANGES_MAX || !paths.every((path) => typeof path === "string" && path !== "")) {
      throw new WorkspaceError("the workspace helper sent changes agentd cannot read");
    }
    return { paths: paths as string[] };
  }

  /** What a drawing shows of the tree's change since `base`; with `near`, the repository's own files too. */
  async files(options: { repo: string; slot: number; base: string; project?: ProjectTarget; near?: string[] }): Promise<TreeFiles> {
    const read = readFiles(await this.ask({ op: "files", repo: options.repo, slot: options.slot, base: options.base, ...target(options.project), ...(options.near ? { near: options.near } : {}) }, CHANGES_LINE_MAX));
    if (read === undefined) throw new WorkspaceError("the workspace helper sent files agentd cannot read");
    return read;
  }
}
