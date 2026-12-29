// agent-harness@1's fake (fake.ts): the work hook a consumer's test gives it, so a prompted session does work in its
// folder (writes files the core then commits and delivers) and answers a text of the test's (a triage's verdict). Off by
// default: with no hook, the fake only turns busy, then idle, answering "done".
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, isAbsolute, relative, resolve } from "node:path";
import type { Session } from "./types.ts";

/** What a prompted session does: each file (a path relative to its folder) written with its text, and its answer. */
export interface Work {
  files?: Record<string, string>;
  /** The session's answer when it turns idle (default "done"). */
  text?: string;
}

/** The test's hook: the work of a prompt (`text`) to `session` (a copy); nothing is no work. */
export type WorkHook = (session: Session, text: string) => Work | undefined;

/**
 * Runs `hook` on a prompt: writes its files inside the session's folder (a path that leaves it is the test's mistake,
 * thrown) and returns its answer, or undefined for none.
 */
export function work(hook: WorkHook | undefined, session: Session, text: string): string | undefined {
  const done = hook?.(structuredClone(session), text);
  for (const [path, content] of Object.entries(done?.files ?? {})) {
    const target = resolve(session.directory, path);
    const inside = relative(session.directory, target);
    if (session.directory === "" || isAbsolute(path) || inside === "" || inside.startsWith("..") || isAbsolute(inside)) {
      throw new Error(`the work hook's file ${path} is not inside the session's folder ${session.directory || "(none)"}`);
    }
    mkdirSync(dirname(target), { recursive: true });
    writeFileSync(target, content);
  }
  return done?.text;
}
