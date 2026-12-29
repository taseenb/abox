// Running a child, shared by agentd and the workspace helper: `runOnce` (bounded, output cut),
// `cleanEnv` (no credentials), `trustedPath` (no PATH entry an agent can plant a program in). No dependencies.
import { spawn } from "node:child_process";
import { isAbsolute, relative, resolve } from "node:path";

export interface SpawnResult {
  code: number;
  stdout: string;
  stderr: string;
  timedOut: boolean;
  /** stdout went past `maxBuffer` and was cut (a scan must not read a part as the whole). */
  truncated?: boolean;
}

export interface SpawnOptions {
  cwd?: string;
  env?: NodeJS.ProcessEnv;
  timeoutMs?: number;
  input?: string;
  maxBuffer?: number;
  onStdoutLine?: (line: string) => void;
  signal?: AbortSignal;
}

export function runOnce(cmd: string, args: string[], opts: SpawnOptions = {}): Promise<SpawnResult> {
  const timeoutMs = opts.timeoutMs ?? 60_000;
  const maxBuffer = opts.maxBuffer ?? 16 * 1024 * 1024;

  return new Promise((resolve, reject) => {
    const child = spawn(cmd, args, {
      cwd: opts.cwd,
      env: opts.env,
      stdio: ["pipe", "pipe", "pipe"],
      // A detached child leads a process group, so a timeout kills the whole tree (`opencode run` spawns a private
      // serve).
      detached: process.platform !== "win32",
    });

    const out: Buffer[] = [];
    const err: Buffer[] = [];
    let outBytes = 0;
    let errBytes = 0;
    let timedOut = false;
    let truncated = false;
    let killTimer: NodeJS.Timeout | undefined;
    let pendingLine = "";

    const killTree = (signal: NodeJS.Signals): void => {
      if (child.pid) {
        try {
          process.kill(-child.pid, signal);
          return;
        } catch {
        }
      }
      try {
        child.kill(signal);
      } catch {
      }
    };

    const stop = (): void => {
      killTree("SIGTERM");
      if (!killTimer) killTimer = setTimeout(() => killTree("SIGKILL"), 10_000);
    };
    const timer = setTimeout(() => {
      timedOut = true;
      stop();
    }, timeoutMs);
    const onAbort = (): void => stop();
    if (opts.signal) {
      if (opts.signal.aborted) queueMicrotask(onAbort);
      else opts.signal.addEventListener("abort", onAbort, { once: true });
    }

    child.stdout.on("data", (chunk: Buffer) => {
      if (outBytes < maxBuffer) {
        out.push(chunk);
        outBytes += chunk.length;
      } else {
        truncated = true;
      }
      if (opts.onStdoutLine) {
        pendingLine += chunk.toString("utf8");
        let index = pendingLine.indexOf("\n");
        while (index >= 0) {
          opts.onStdoutLine(pendingLine.slice(0, index));
          pendingLine = pendingLine.slice(index + 1);
          index = pendingLine.indexOf("\n");
        }
        // A single absurd line must not grow memory without bound.
        if (pendingLine.length > 1024 * 1024) pendingLine = "";
      }
    });
    child.stderr.on("data", (chunk: Buffer) => {
      if (errBytes < maxBuffer) {
        err.push(chunk);
        errBytes += chunk.length;
      }
    });

    child.on("error", (error) => {
      clearTimeout(timer);
      if (killTimer) clearTimeout(killTimer);
      opts.signal?.removeEventListener("abort", onAbort);
      reject(error);
    });
    // A child that exits before reading its input closes the pipe under the write (EPIPE): an unhandled stream error
    // would end the process (agentd, the helper, the github service).
    child.stdin.on("error", () => undefined);

    // A killed child whose descendants escaped its group (setsid) keeps the pipes open: they are let go shortly after
    // exit.
    child.on("exit", () => {
      if (!killTimer && !timedOut && !opts.signal?.aborted) return;
      setTimeout(() => {
        child.stdout.destroy();
        child.stderr.destroy();
      }, 2_000).unref();
    });

    child.on("close", (code) => {
      clearTimeout(timer);
      if (killTimer) clearTimeout(killTimer);
      opts.signal?.removeEventListener("abort", onAbort);
      if (opts.onStdoutLine && pendingLine) opts.onStdoutLine(pendingLine);
      resolve({
        code: code ?? -1,
        stdout: Buffer.concat(out).toString("utf8"),
        stderr: Buffer.concat(err).toString("utf8"),
        timedOut,
        ...(truncated ? { truncated } : {}),
      });
    });

    if (opts.input !== undefined) child.stdin.end(opts.input);
    else child.stdin.end();
  });
}

/**
 * A child's environment: no GitHub token or `CREDENTIALS_DIRECTORY` (a service's sealed credentials), telemetry off,
 * none of the `scrub` names (agentd's: the variables its providers read a key from; the github service has none) and
 * none under `prefixes` (the harnesses' env_prefixes: a harness's server password and paths).
 */
export function cleanEnv(env: NodeJS.ProcessEnv, scrub: readonly string[] = [], prefixes: readonly string[] = []): NodeJS.ProcessEnv {
  const clean: NodeJS.ProcessEnv = { ...env };
  delete clean.GH_TOKEN;
  delete clean.GITHUB_TOKEN;
  delete clean.GH_ENTERPRISE_TOKEN;
  delete clean.CREDENTIALS_DIRECTORY;
  clean.DO_NOT_TRACK = "1";
  clean.DISABLE_TELEMETRY = "1";
  clean.DISABLE_ERROR_REPORTING = "1";
  clean.OTEL_SDK_DISABLED = "true";
  for (const name of scrub) delete clean[name];
  for (const name of Object.keys(clean)) if (prefixes.some((p) => p !== "" && name.startsWith(p))) delete clean[name];
  return clean;
}

/**
 * PATH without the entries an agent can write: relative ones and those inside `home` (the service account's: a unit's
 * PATH may hold a folder of its home before /usr/bin, so a planted `gh` or `git` would run with a credential).
 */
export function trustedPath(path: string | undefined, home: string | null | undefined): string {
  const root = home ? resolve(home) : null;
  return (path ?? "")
    .split(":")
    .filter((entry) => {
      if (!isAbsolute(entry)) return false;
      if (root === null) return true;
      const rel = relative(root, resolve(entry));
      return rel.startsWith("..") || isAbsolute(rel);
    })
    .join(":");
}
