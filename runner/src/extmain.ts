// abox's runner of an extension's entry, run by the engine as the extension's own account in its sandbox, for a
// declaration with no command:
//
//   node extmain.ts KIND NAME ENTRY [ARG...]     KIND: op service check backup restore export exports
//
// It calls ENTRY's export for KIND and NAME. An op's request comes on stdin, its one JSON answer goes to stdout (the op
// protocol, cli/internal/ext/ops.go); an export answers {"result": ...}; `exports - ENTRY` lists the entry's function
// exports, sorted. Everything the entry logs goes to stderr (only a raw process.stdout.write reaches stdout). Every
// kind exits once done, whatever handles it left open.
/// <reference path="../../cli/internal/ext/authoring/types/abox-ext.d.ts" />
import type { BoxFacts, Ctx, Entry, OpAnswer } from "abox:ext";
import { pathToFileURL } from "node:url";
import { format } from "node:util";

// the answer's own way out; the entry's console.log, info and debug go to stderr with its other logs
const answerOut = process.stdout.write.bind(process.stdout);
for (const method of ["log", "info", "debug"] as const) {
  console[method] = (...items: unknown[]) => void process.stderr.write(format(...items) + "\n");
}

const answered = Symbol("abox.answer");

function log(line: string): void {
  process.stderr.write(`${line}\n`);
}

function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function record(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

// the options abox gives every kind but an op (whose come in its request): ABOX_EXT_OPTIONS, the options as JSON
function envOptions(): unknown {
  try {
    return JSON.parse(process.env.ABOX_EXT_OPTIONS ?? "{}");
  } catch {
    return {};
  }
}

// context: what every kind gets (abox-ext.d.ts Ctx): log, the options ({} when none or not an object), a copy of the
// environment, the box's facts ({} but for an op called from the web)
function context(options: unknown, box: unknown): Ctx {
  return { log, options: record(options), env: { ...process.env }, box: record(box) as BoxFacts };
}

// exported: the function KIND NAME names in the entry, or the line that says it has none.
function exported(entry: Entry, kind: string, name: string, file: string): Function | string {
  const base = file.slice(file.lastIndexOf("/") + 1);
  const table: Record<string, unknown> | undefined =
    kind === "op" ? entry.ops : kind === "service" ? entry.services : kind === "check" ? entry.checks : undefined;
  const fn = kind === "backup" || kind === "restore" ? entry[kind] : kind === "export" ? (entry as Record<string, unknown>)[name] : table?.[name];
  if (typeof fn === "function") return fn;
  if (kind === "export") return `${base} exports no function "${name}"`;
  return kind === "backup" || kind === "restore" ? `${base} exports no ${kind} function` : `${base} exports no ${kind} "${name}"`;
}

async function op(fn: Function): Promise<void> {
  let text = "";
  for await (const chunk of process.stdin) text += chunk;
  const given: unknown = JSON.parse(text || "{}");
  if (given === null || typeof given !== "object" || Array.isArray(given)) throw new Error("the op's request is not a JSON object");
  const { args, options, box } = given as { args?: unknown; options?: unknown; box?: unknown };
  const request = { args: args ?? {}, options: options ?? {}, box: box ?? {} };
  const ctx = { ...context(options, box), answer: (whole: OpAnswer) => ({ [answered]: whole }) };
  const out: unknown = await fn(request, ctx);
  const answer = out !== null && typeof out === "object" && answered in out ? (out as { [answered]: OpAnswer })[answered] : { result: out };
  answerOut(JSON.stringify(answer) + "\n");
}

async function exportCall(fn: Function): Promise<void> {
  let text = "";
  for await (const chunk of process.stdin) text += chunk;
  const given: unknown = JSON.parse(text || "{}");
  if (given === null || typeof given !== "object" || Array.isArray(given)) throw new Error("the export's request is not a JSON object");
  const out: unknown = await fn(given, context(envOptions(), {}));
  answerOut(JSON.stringify({ result: out ?? null }) + "\n");
}

async function service(fn: Function): Promise<void> {
  const stop = new AbortController();
  process.once("SIGTERM", () => stop.abort());
  // the service runs until it returns: one waiting on its signal alone holds nothing else that keeps Node up
  const alive = setInterval(() => {}, 1 << 30);
  try {
    await fn({ ...context(envOptions(), {}), signal: stop.signal });
  } finally {
    clearInterval(alive);
  }
}

/** An export check's warning ({warn: TEXT}) exits so (cli/internal/ext CheckWarnExit): the doctor shows a warning. */
const CHECK_WARN_EXIT = 3;

async function check(fn: Function): Promise<void> {
  const verdict: unknown = await fn(context(envOptions(), {}));
  if (verdict === true) return;
  const warn = verdict !== null && typeof verdict === "object" ? (verdict as { warn?: unknown }).warn : undefined;
  if (typeof warn === "string" && warn !== "") {
    log(warn);
    process.exitCode = CHECK_WARN_EXIT;
    return;
  }
  log(typeof verdict === "string" ? verdict : "the check returned neither true, a string nor {warn: TEXT}");
  process.exitCode = 1;
}

async function main(argv: string[]): Promise<void> {
  const [kind, name, file, ...args] = argv;
  if (!kind || !name || !file || !["op", "service", "check", "backup", "restore", "export", "exports"].includes(kind)) {
    throw new Error("usage: extmain.ts op|service|check|backup|restore|export|exports NAME ENTRY [ARG...]");
  }
  const entry = (await import(pathToFileURL(file).href)) as Entry;
  if (kind === "exports") {
    const names = Object.keys(entry).filter((key) => typeof (entry as Record<string, unknown>)[key] === "function");
    answerOut(JSON.stringify({ result: names.sort() }) + "\n");
    return;
  }
  const fn = exported(entry, kind, name, file);
  if (typeof fn === "string") throw new Error(fn);
  switch (kind) {
    case "op":
      return op(fn);
    case "service":
      return service(fn);
    case "check":
      return check(fn);
    case "export":
      return exportCall(fn);
    default:
      await fn({ ...context(envOptions(), {}), args });
  }
}

// every kind ends here, even with handles left behind, once stdout and stderr drain
function exit(): void {
  answerOut("", () => process.stderr.write("", () => process.exit(process.exitCode ?? 0)));
}

main(process.argv.slice(2)).then(exit, (error: unknown) => {
  const message = messageOf(error);
  log(message);
  if (["op", "export", "exports"].includes(process.argv[2] ?? "")) answerOut(JSON.stringify({ error: message }) + "\n");
  process.exitCode = 1;
  exit();
});
