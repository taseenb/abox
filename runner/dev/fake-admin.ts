import { existsSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createServer, type Server, type Socket } from "node:net";

import { fakeExtensions } from "./fake-extensions.js";
import { fakeSettings, type FakeSettings } from "./fake-settings.js";
import { RUNNER } from "./webd-env.js";

/**
 * Development only: stands in for the admin helper (`abox admin serve`) behind the fixture server, same protocol. It
 * checks no peer and no freshness.
 */

interface Request {
  id?: unknown;
  op?: unknown;
  args?: Record<string, unknown> | null;
}

/** The first-party catalog, read once: Configuration > Extensions, and each page's header with its icon. */
const EXTENSIONS = fakeExtensions(join(RUNNER, ".."));

function answer(request: Request, pausedPath: string, settings: FakeSettings, journal: ReturnType<typeof fakeJournal>): Record<string, unknown> {
  const id = typeof request.id === "string" ? request.id : "";
  const setting = typeof request.op === "string" ? settings.answer(request.op, request.args ?? {}) : undefined;
  if (setting !== undefined) return setting.ok ? { id, ok: true, result: setting.result } : { id, ok: false, error: { kind: setting.kind, detail: setting.detail } };
  switch (request.op) {
    case "ext.list":
      return { id, ok: true, result: EXTENSIONS.list() };
    case "ext.status":
      return { id, ok: true, result: EXTENSIONS.status() };
    case "journal.read":
      return { id, ok: true, result: journal.read(request.args ?? {}) };
    case "standby.on":
      writeFileSync(pausedPath, "");
      return { id, ok: true, result: { standby: true, file: pausedPath } };
    case "standby.off":
      rmSync(pausedPath, { force: true });
      return { id, ok: true, result: { standby: false, file: pausedPath } };
    case "stop":
    case "retry": {
      const run = typeof request.args?.run === "string" ? request.args.run : "";
      const file = "(none: the fixture's helper writes no request)";
      return { id, ok: true, result: { request: "0".repeat(16), verb: request.op, run, source: "", thread: "", repo: "", file, paused: existsSync(pausedPath) } };
    }
    default:
      return { id, ok: false, error: { kind: "refused", detail: `the fixture's admin helper does not do ${String(request.op)}` } };
  }
}

/** abox.ask_stream sends a canned answer, a line every PIECE_MS after its first, then the answer and the end; for the
 * question "error" a piece, then the harness's failure, so the screenshots have both. */
const ASK_MS = 1_500;
const PIECE_MS = 120;
const SKILL_TEXT = [
  "---",
  "name: repo-checklist",
  "description: The checks to run before a repository's first run.",
  "---",
  "Before a repository's first run:",
  "",
  "1. Run abox config validate and read each problem it names.",
  "2. Check that its default branch is protected.",
  "3. Name the people who review its pull requests.",
  "",
].join("\n");
const ASK_TEXT = [
  "## Add a repository",
  "",
  "Run `abox repos add OWNER/NAME` on the box, then:",
  "",
  "1. sync the configuration: `abox config sync`",
  "2. check it with **abox config validate**",
  "   - a private repository needs the *App* installed on it",
  "",
  "```sh",
  "abox repos add acme/web",
  "abox config sync",
  "```",
  "",
  "See [Add a repository](https://abox.invalid/how-to/add-a-repository/) for the same from **Configuration, Repositories**.",
  "",
  "Its runs use these models:",
  "",
  "| Role / slot | Model |",
  "|---|---|",
  "| triage | `anthropic/claude-sonnet-5-5` |",
  "| builder | `anthropic/claude-opus-5-5#high` |",
  "| default (any role without its own) | `anthropic/claude-sonnet-5-5#medium` |",
  "| abox (used by `abox ask`) | the default model |",
  "",
  "Runs that name no harness use OpenCode. To keep it so:",
  "",
  "```sh",
  "sudo abox harness default opencode",
  "```",
  "",
  "To have the agents keep notes between runs, add the Memory extension:",
  "",
  "```sh",
  "sudo abox ext add hindsight",
  "```",
  "",
  "A skill that keeps the checks at hand:",
  "",
  "```markdown",
  SKILL_TEXT.trimEnd(),
  "```",
].join("\n");

const ASK_FAILED = { kind: "failed", detail: "the model did not answer: the provider answered 529 (overloaded)" };
/**
 * The answer's proposals, as `ops.ParseProposals` reads them from the text: the default harness the box has
 * already (its plan changes nothing), an extension with options (asked before its plan), a skill.
 */
const ASK_PROPOSALS = [
  { kind: "harness", command: "abox harness default opencode", op: "harness.default", args: { id: "opencode" }, summary: "Make opencode the harness of runs that name none" },
  { kind: "extension", command: "abox ext add hindsight", op: "ext.add", args: { id: "hindsight" }, summary: "Add the extension hindsight" },
  {
    kind: "skill",
    command: "abox skills add repo-checklist",
    op: "skills.write",
    args: { put: [{ name: "repo-checklist", source: "abox ask", files: { "SKILL.md": Buffer.from(SKILL_TEXT).toString("base64") } }] },
    summary: `Save the skill repo-checklist (SKILL.md, ${SKILL_TEXT.split("\n").length - 1} lines)`,
  },
];
const ASK_RESULT = { text: ASK_TEXT, model: "anthropic/claude-sonnet-5-5#medium", costUSD: 0, unpriced: true, proposals: ASK_PROPOSALS };
const failing = (args: Record<string, unknown>): boolean => typeof args.question === "string" && args.question.trim().toLowerCase() === "error";


/** abox.ask_stream's lines: its pieces (`{event: {delta}}`), the answer (`{event: {answer}}`), then its end. */
function askStream(id: string, args: Record<string, unknown>, socket: Socket): void {
  const lines = failing(args) ? ["Checking the provider's answer"] : ASK_TEXT.split("\n").map((line, i, all) => (i < all.length - 1 ? `${line}\n` : line));
  const write = (value: unknown): void => void socket.write(`${JSON.stringify(value)}\n`);
  let next = 0;
  let timer: NodeJS.Timeout = setTimeout(function piece() {
    const line = lines[next];
    next += 1;
    if (line !== undefined) {
      write({ id, event: { delta: line } });
      timer = setTimeout(piece, next < lines.length ? PIECE_MS : ASK_MS / 3);
      return;
    }
    if (failing(args)) return void socket.end(`${JSON.stringify({ id, ok: false, error: ASK_FAILED })}\n`);
    write({ id, event: { answer: ASK_RESULT } });
    socket.end(`${JSON.stringify({ id, ok: true, result: { end: "done" } })}\n`);
  }, ASK_MS / 3);
  socket.on("close", () => clearTimeout(timer));
}

interface FakeAdminOptions {
  journalEveryMs?: number;
  settings?: FakeSettings;
}

const UNITS = ["agentd", "opencode", "web"] as const;
const IDENTS = { agentd: "agentd-wrapper", opencode: "opencode-server-wrapper", web: "web-wrapper" } as const;
const SAYINGS = [
  [6, "poll: 3 repositories, 0 new mentions"],
  [6, "run 4f2a9c1e: builder step 3 finished (2.1k tokens)"],
  [6, "GET /api/live 200 4ms"],
  [4, "provider answered 429: retrying in 8s"],
  [6, "session ses_7d1 idle"],
  [3, "git fetch failed: could not resolve host (attempt 1 of 3)"],
] as const;
const KEEP = 2000;
const BEAT_MS = 15_000;
const LIFE_MS = 25 * 60_000;

/** Line n is written at start + n × every; its cursor is `s=fade;i=<n>`. */
function fakeJournal(every: number) {
  const start = Date.now() - 300 * every;
  const last = (): number => Math.floor((Date.now() - start) / every);
  const entry = (n: number) => {
    const unit = UNITS[n % 3] as (typeof UNITS)[number];
    const [priority, message] = SAYINGS[n % SAYINGS.length] as (typeof SAYINGS)[number];
    const time = new Date(start + n * every).toISOString().replace("Z", "000Z");
    return { cursor: `s=fade;i=${n.toString(16)}`, time, unit, ident: IDENTS[unit], pid: 400 + (n % 3), priority, message };
  };
  const wanted = (units: unknown): ((n: number) => boolean) => {
    const set = Array.isArray(units) && units.length > 0 ? new Set(units) : new Set<unknown>(UNITS);
    return (n) => set.has(UNITS[n % 3]);
  };
  return {
    read(args: Record<string, unknown>) {
      const lines = typeof args.lines === "number" ? args.lines : 100;
      const keep = wanted(args.units);
      const out = [];
      for (let n = last(); n >= 0 && out.length < lines && last() - n < KEEP; n -= 1) if (keep(n)) out.unshift(entry(n));
      return { entries: out, cursor: out.at(-1)?.cursor ?? "" };
    },
    follow(id: string, args: Record<string, unknown>, socket: Socket) {
      const write = (value: unknown): void => void socket.write(`${JSON.stringify(value)}\n`);
      let next = last() + 1;
      if (typeof args.after === "string" && args.after !== "") {
        const seq = /^s=fade;i=([0-9a-f]{1,12})$/.exec(args.after)?.[1];
        if (seq === undefined) return void socket.end(`${JSON.stringify({ id, ok: false, error: { kind: "bad-cursor", detail: "the journal cannot start after that cursor: read its last lines again" } })}\n`);
        next = Number.parseInt(seq, 16) + 1;
        if (last() - next >= KEEP) {
          write({ id, event: { gap: true } });
          next = last() - KEEP + 2;
        }
      }
      const keep = wanted(args.units);
      let quiet = Date.now();
      const tick = (): void => {
        for (; next <= last(); next += 1) {
          if (!keep(next)) continue;
          write({ id, event: { entry: entry(next) } });
          quiet = Date.now();
        }
        if (Date.now() - quiet >= BEAT_MS) {
          write({ id, beat: true });
          quiet = Date.now();
        }
      };
      tick();
      const timer = setInterval(tick, Math.min(every, 1_000));
      const life = setTimeout(() => {
        clearInterval(timer);
        socket.end(`${JSON.stringify({ id, ok: true, result: { end: "timeout" } })}\n`);
      }, LIFE_MS);
      socket.on("close", () => {
        clearInterval(timer);
        clearTimeout(life);
      });
    },
  };
}

export function startFakeAdmin(socketPath: string, pausedPath: string, options: FakeAdminOptions = {}): Server {
  rmSync(socketPath, { force: true });
  const settings = options.settings ?? fakeSettings();
  const journal = fakeJournal(options.journalEveryMs ?? 2_000);
  const server = createServer((socket) => {
    let buffer = "";
    let read = false;
    socket.setEncoding("utf8");
    socket.on("error", () => undefined);
    socket.on("data", (chunk: string) => {
      if (read) return;
      buffer += chunk;
      const end = buffer.indexOf("\n");
      if (end < 0) return;
      read = true;
      let request: Request = {};
      try {
        request = JSON.parse(buffer.slice(0, end)) as Request;
      } catch {
        // answered as an unknown operation
      }
      if (request.op === "journal.follow") return journal.follow(typeof request.id === "string" ? request.id : "", request.args ?? {}, socket);
      if (request.op === "abox.ask_stream") return askStream(typeof request.id === "string" ? request.id : "", request.args ?? {}, socket);
      socket.end(`${JSON.stringify(answer(request, pausedPath, settings, journal))}\n`);
    });
  });
  server.listen(socketPath);
  return server;
}
