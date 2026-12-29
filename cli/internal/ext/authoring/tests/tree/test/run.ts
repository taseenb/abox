// What the tests share: a file of this folder run by Node as the box runs it (no build, no npm), its output read line
// by line, a GET on a Unix socket, and a short folder for sockets (macOS allows 104 bytes a socket path). Not a test
// itself: npm test runs test/*.test.ts.
import { type ChildProcess, spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { request } from "node:http";

export function folder(): { dir: string; remove: () => void } {
  const dir = mkdtempSync("/tmp/ext-test-");
  return { dir, remove: () => rmSync(dir, { recursive: true, force: true }) };
}

export type Child = {
  process: ChildProcess;
  /** The next line of its output (stdout or stderr) that matches, within 5 seconds. */
  line: (pattern: RegExp) => Promise<string>;
  /** Its output so far. */
  output: () => string;
  /** Its exit code once its output is read (1 for a signal). */
  exited: Promise<number>;
};

/** node FILE ARGS…, with env added to this process's. */
export function start(file: string, args: string[], env: Record<string, string> = {}): Child {
  const child = spawn(process.execPath, [file, ...args], { env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
  const lines: string[] = [];
  let partial = "";
  let next = 0;
  let ended = false;
  const waiting = new Set<() => void>();
  const wake = () => {
    for (const w of waiting) w();
  };
  const take = (chunk: Buffer) => {
    const parts = (partial + chunk.toString("utf8")).split("\n");
    partial = parts.pop() ?? "";
    lines.push(...parts);
    wake();
  };
  child.stdout?.on("data", take);
  child.stderr?.on("data", take);
  const exited = new Promise<number>((resolve) => {
    child.on("close", (code) => {
      ended = true;
      wake();
      resolve(code ?? 1);
    });
  });
  const output = () => [...lines, partial].join("\n");
  const line = (pattern: RegExp) =>
    new Promise<string>((resolve, reject) => {
      const timer = setTimeout(() => done(new Error(`no line ${pattern} within 5 seconds:\n${output()}`)), 5000);
      const done = (err?: Error, found?: string) => {
        clearTimeout(timer);
        waiting.delete(look);
        if (err) reject(err);
        else resolve(found ?? "");
      };
      const look = () => {
        for (let i = next; i < lines.length; i++) {
          const l = lines[i] ?? "";
          if (pattern.test(l)) {
            next = i + 1;
            return done(undefined, l);
          }
        }
        if (ended) done(new Error(`it exited before a line ${pattern}:\n${output()}`));
      };
      waiting.add(look);
      look();
    });
  return { process: child, line, output, exited };
}

/** node FILE ARGS… to its end, 20 seconds at most: its exit code and output. */
export async function run(file: string, args: string[], env: Record<string, string> = {}): Promise<{ code: number; out: string }> {
  const c = start(file, args, env);
  const timer = setTimeout(() => c.process.kill("SIGKILL"), 20_000);
  const code = await c.exited;
  clearTimeout(timer);
  return { code, out: c.output() };
}

/** GET path on the Unix socket: the answer's status and JSON. */
export function get(socket: string, path: string): Promise<{ status: number; body: Record<string, unknown> }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, path, headers: { Host: "abox" } }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (c: string) => (text += c));
      res.on("end", () => {
        try {
          resolve({ status: res.statusCode ?? 0, body: JSON.parse(text) as Record<string, unknown> });
        } catch (e) {
          reject(e);
        }
      });
    });
    req.setTimeout(5000, () => req.destroy(new Error("no answer within 5 seconds")));
    req.on("error", reject);
    req.end();
  });
}
