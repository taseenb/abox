import { test } from "node:test";
import assert from "node:assert/strict";
import { appendFileSync, chmodSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { TrailWriter, type TrailedRun, type TrailRun, type TrailSession } from "../src/run/trail.js";
import { fileOfCall, type TrailTree } from "../src/run/trail-file.js";
import { blank } from "../../contracts/agent-harness@1/fake.ts";
import type { Message, MessageKind, ToolCall } from "../src/contracts.js";
import { fakeTrail, fixtureServer, type FakeTrailHarness } from "./trail-fake.js";
import { leadInProgress, textPart as text, trailSessions, trailTranscript } from "./transcripts.js";
import { PREVIEW_CHARS } from "../src/mask.js";
import { TrailPump } from "../src/daemon/trail.js";
import type { Deps } from "../src/daemon/deps.js";
import type { ActiveRun } from "../src/state.js";
import { neutralSession } from "./harness-fixtures.js";
import { invented, pemBlock } from "./invented.js";

const RUN: TrailRun = { run_id: "20261103T164000000Z-abcd1234", thread: "acme/web#79", repo: "acme/web" };
const SECRET = invented("k-live-", 20);

type Rec = Record<string, any>;

// agent-harness@1's messages and tool calls, every field the test does not name empty
const msg = (id: string, kind: MessageKind, over: Partial<Message> = {}): Message => ({ ...blank(id, "", kind, null), ...over });
const call = (id: string, name: string, over: Partial<ToolCall> = {}): ToolCall => ({
  id, name, status: "completed", title: "", input: undefined, output: [], error: null, child: null,
  time: { created: null, ran: null, completed: null }, ...over,
});
const settled = { time: { created: 1, completed: 2 }, model: "p/m" };

interface Rig {
  dir: string;
  writer: TrailWriter;
  server: FakeTrailHarness;
  logs: Array<Record<string, unknown>>;
  sessions: TrailSession[];
  records: () => Rec[];
  file: string;
}

function rig(t: { after: (fn: () => void) => void }, options: { maxBytes?: number; secrets?: string[]; dir?: string } = {}): Rig {
  const dir = options.dir ?? mkdtempSync(join(tmpdir(), "abox-trail-"));
  if (!options.dir) t.after(() => rmSync(dir, { recursive: true, force: true }));
  const logs: Array<Record<string, unknown>> = [];
  const writer = new TrailWriter({
    dir: join(dir, "trails"),
    secrets: () => options.secrets ?? [SECRET],
    log: (event) => logs.push(event),
    ...(options.maxBytes === undefined ? {} : { maxBytes: options.maxBytes }),
  });
  const file = join(dir, "trails", `${RUN.run_id}.jsonl`);
  const records = (): Rec[] => {
    let text = "";
    try {
      text = readFileSync(file, "utf8");
    } catch {
      return [];
    }
    return text.split("\n").flatMap((line): Rec[] => {
      try {
        return line ? [JSON.parse(line) as Rec] : [];
      } catch {
        return []; // a line a crash cut short
      }
    });
  };
  return { dir, writer, server: fixtureServer(), logs, sessions: trailSessions(), records, file };
}

const only = (r: Rig, agent: string): TrailSession[] => r.sessions.filter((s) => s.agent === agent);
const forSession = (records: Rec[], id: string): Rec[] => records.filter((x) => x.session === id);

test("the session record carries the session's own start, not the moment the writer noticed it", async (t) => {
  // the header was stamped with the clock, so a session noticed 16 s late read as "started" after its own first
  // messages
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const records = r.records();
  assert.equal(records[0]?.kind, "session");
  const start = Date.parse(records[0]?.ts);
  for (const [i, record] of records.entries()) assert.ok(Date.parse(record.ts) >= start, `record ${i + 1} reads before the session record`);
  const first = Math.min(...trailTranscript("triage").map((m) => Number(m.time.created)));
  assert.equal(records[0]?.ts, new Date(first).toISOString());
});

test("a session with no message yet is stamped with the clock (nothing else is known)", async (t) => {
  const r = rig(t);
  r.server.messages.set(only(r, "triage")[0]?.id ?? "", []);
  const before = Date.now();
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const records = r.records();
  assert.deepEqual(records.map((x) => x.kind), ["session"]);
  assert.ok(Date.parse(records[0]?.ts) >= before - 1000);
});

test("a finished triage session is written as session, memory, user, step and idle records", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const records = r.records();
  assert.deepEqual(records.map((x) => x.kind), ["session", "synthetic", "user", "assistant", "idle"]);

  for (const [i, record] of records.entries()) {
    assert.equal(record.v, 2, "the record's version");
    assert.equal(record.run_id, RUN.run_id);
    assert.equal(record.repo, RUN.repo);
    assert.equal(record.thread, "acme/web#79");
    assert.equal(record.issue, undefined);
    assert.equal(record.session, only(r, "triage")[0]?.id);
    assert.equal(record.parent, null);
    assert.equal(record.n, i + 1, "a per-run sequence that starts at 1");
    assert.match(record.ts, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);
  }
  assert.equal(records[0]?.model, "deepseek/deepseek-flash");
  assert.equal(records[0]?.agent, "triage");
});

test("the Memory message is recorded as a marker with its size and never any text", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const memory = r.records().find((x) => x.kind === "synthetic");
  assert.equal(memory?.source, "memory");
  assert.equal(memory?.chars, trailTranscript("triage")[0]?.text.length, "the size of the message, not of a preview");
  assert.deepEqual(Object.keys(memory ?? {}).filter((k) => /text|preview/.test(k)), []);
});

test("a user message keeps its preview and its full size", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const user = r.records().find((x) => x.kind === "user");
  const prompt = trailTranscript("triage")[1]?.text ?? "";
  assert.match(user?.preview, /^You are triaging a GitHub issue/);
  assert.equal(user?.chars, prompt.length);
  assert.equal(user?.preview, prompt, "shorter than the cut, and nothing in it to mask");
});

test("a step records model, finish, duration, cost, tokens and its text size, and no reasoning text", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const step = r.records().find((x) => x.kind === "assistant");
  assert.equal(step?.model, "deepseek/deepseek-flash");
  assert.equal(typeof step?.finish, "string");
  assert.equal(step?.duration_ms, 1793724448422 - 1793724439364);
  assert.equal(typeof step?.cost_usd, "number");
  assert.deepEqual(Object.keys(step?.tokens ?? {}).sort(), ["cache_read", "cache_write", "input", "output", "reasoning"]);
  assert.equal(step?.tool_calls, 0);
  assert.equal(typeof step?.text_chars, "number");
  assert.equal(step?.ts, new Date(1793724448422).toISOString(), "the time the step completed");
  assert.ok(!JSON.stringify(step).includes("We need triage"), "reasoning text is not stored");
});

test("the lead's tool calls become tool records with a useful input preview, before the step that ran them", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "lead"), r.server.runtime);
  const records = r.records();
  const tools = records.filter((x) => x.kind === "tool");
  const names = tools.map((x) => x.name);
  assert.ok(names.includes("shell") && names.includes("read") && names.includes("subagent"), names.join(","));

  const shell = tools.find((x) => x.name === "shell");
  assert.match(shell?.input_preview, /^pwd && git status --short/);
  assert.equal(shell?.status, "completed");
  assert.match(shell?.output_preview, /acme__web/);
  assert.ok(shell?.output_chars > 0);
  assert.equal(typeof shell?.duration_ms, "number");

  const read = tools.find((x) => x.name === "read");
  assert.equal(read?.input_preview, "/home/abox/workspace/acme__web/README.md");

  const sub = tools.find((x) => x.name === "subagent" && /builder/.test(x.input_preview));
  assert.match(sub?.input_preview, /^builder: Append hello count line to README/);
  assert.equal(sub?.child, trailSessions().find((s) => s.agent === "builder")?.id);

  const step = records.find((x) => x.kind === "assistant" && x.msg === shell?.msg);
  assert.ok((step?.n ?? 0) > (shell?.n ?? 99));
  assert.equal(step?.tool_calls, tools.filter((x) => x.msg === shell?.msg).length);
});

test("a session record names the parent of a child session", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, r.sessions, r.server.runtime);
  const builder = only(r, "builder")[0];
  const header = forSession(r.records(), builder?.id ?? "").find((x) => x.kind === "session");
  assert.equal(header?.parent, only(r, "lead")[0]?.id);
  assert.equal(header?.agent, "builder");
  assert.equal(header?.model, "deepseek/flash");
});

test("the trail is the web account's to read through the group: the directory 0750 and the file 0640", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  assert.equal(statSync(join(r.dir, "trails")).mode & 0o777, 0o750);
  assert.equal(statSync(r.file).mode & 0o777, 0o640);
});

test("a run's delivered diff is kept beside its trail, whole, 0640 under the unit's umask; a bad run id is refused", (t) => {
  const umask = process.umask(0o077);
  t.after(() => process.umask(umask));
  const r = rig(t);
  assert.equal(r.writer.writeDiff(RUN, "diff --git a/x b/x\n+one\n"), true);
  assert.equal(r.writer.writeDiff(RUN, "diff --git a/x b/x\n+two\n"), true, "a retried delivery replaces it");
  const file = join(r.dir, "trails", `${RUN.run_id}.diff`);
  assert.equal(readFileSync(file, "utf8"), "diff --git a/x b/x\n+two\n");
  assert.equal(statSync(file).mode & 0o777, 0o640);
  assert.equal(statSync(join(r.dir, "trails")).mode & 0o777, 0o750);
  assert.deepEqual(readdirSync(join(r.dir, "trails")), [`${RUN.run_id}.diff`], "no temporary file is left");
  assert.equal(r.writer.writeDiff({ ...RUN, run_id: "../escape" }, "x"), false);
  assert.equal(r.writer.errors, 1);
  assert.match(String(r.logs.at(-1)?.msg), /could not keep the delivered diff/);
});

test("an unsettled step is not written; when it settles it is written, once", async (t) => {
  const lead = trailSessions().find((x) => x.agent === "lead") as TrailSession;
  const messages = leadInProgress();
  const server = fakeTrail({ [lead.id]: messages });
  const r = { ...rig(t), server };
  const open = messages.at(-1) as Message;
  assert.equal(open.time.completed, null, "the captured last message is still in flight");

  await r.writer.pump(RUN, [lead], server.runtime);
  const before = r.records();
  assert.ok(!before.some((x) => x.msg === open.id), "the in-flight step is not on disk");
  assert.ok(before.some((x) => x.kind === "assistant"), "the settled steps before it are");

  const live = server.messages.get(lead.id).at(-1) as Message;
  live.time.completed = (live.time.created ?? 0) + 5000;
  live.finish = "stop";
  live.cost = 0.001;
  live.tokens = { input: 10, output: 20, reasoning: 0, cache_read: 0, cache_write: 0 };
  await r.writer.pump(RUN, [lead], server.runtime);
  await r.writer.pump(RUN, [lead], server.runtime);
  const after = r.records();
  assert.equal(after.filter((x) => x.msg === open.id && x.kind === "assistant").length, 1);
  assert.equal(after.length, before.length + 1);
});

test("a tick with nothing new writes nothing", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, r.sessions, r.server.runtime);
  const size = statSync(r.file).size;
  const count = r.records().length;
  await r.writer.pump(RUN, r.sessions, r.server.runtime);
  assert.equal(statSync(r.file).size, size);
  assert.equal(r.records().length, count);
  assert.deepEqual(
    r.records().map((x) => x.n),
    Array.from({ length: count }, (_, i) => i + 1),
  );
});

test("messages that arrive between ticks are appended after the earlier ones", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const full = trailTranscript("lead");
  r.server.messages.set(lead.id, full.slice(0, 3));
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const first = r.records().length;
  r.server.messages.set(lead.id, full);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const kinds = forSession(r.records(), lead.id).filter((x) => x.kind === "user" || x.kind === "idle" || x.kind === "synthetic");
  assert.deepEqual(kinds.map((x) => x.kind), ["synthetic", "user", "idle"]);
  assert.ok(r.records().length > first);
  assert.equal(new Set(r.records().map((x) => x.n)).size, r.records().length, "no sequence number twice");
});

test("a final pass writes a step that never settled, marked incomplete, with its running tool as running", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  r.server.messages.set(lead.id, [
    msg("msg_open", "assistant", {
      agent: "lead",
      model: "deepseek/deepseek-flash",
      time: { created: 1793724500000, completed: null },
      text: "starting the build",
      tools: [call("call_1", "subagent", { status: "running", input: { agent: "builder", description: "do it", prompt: "p" }, time: { created: 1793724500100, ran: null, completed: null } })],
    }),
  ]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.equal(r.records().filter((x) => x.msg === "msg_open").length, 0);
  await r.writer.pump(RUN, [lead], r.server.runtime, true);
  const written = r.records().filter((x) => x.msg === "msg_open");
  assert.deepEqual(written.map((x) => x.kind), ["tool", "assistant"]);
  assert.equal(written[0]?.status, "running");
  assert.equal(written[1]?.incomplete, true);
  assert.equal(written[1]?.tokens, null);
  assert.equal(written[1]?.cost_usd, null);
  assert.equal(written[1]?.duration_ms, null);
});

test("a new writer on the same run does not write what is already there, and carries the sequence on", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const full = trailTranscript("lead");
  r.server.messages.set(lead.id, full.slice(0, 4));
  await r.writer.pump(RUN, r.sessions.slice(0, 2), r.server.runtime);
  const before = r.records();

  const again = rig(t, { dir: r.dir });
  again.server.messages.set(lead.id, full);
  await again.writer.pump(RUN, again.sessions.slice(0, 2), again.server.runtime);
  const after = again.records();

  assert.deepEqual(after.slice(0, before.length), before, "the earlier records are untouched");
  const keys = after.map((x) => `${x.kind}|${x.msg ?? ""}|${x.call ?? ""}|${x.session}`);
  assert.equal(new Set(keys).size, keys.length, "no record twice");
  assert.deepEqual(after.map((x) => x.n), after.map((_, i) => i + 1));
  assert.ok(after.length > before.length);
});

test("a line a crash cut short is left alone and the next record starts on a new line", async (t) => {
  const r = rig(t);
  const triage = only(r, "triage")[0] as TrailSession;
  const lead = only(r, "lead")[0] as TrailSession;
  await r.writer.pump(RUN, [triage], r.server.runtime);
  const good = r.records().length;
  appendFileSync(r.file, '{"v":1,"kind":"user","msg":"msg_cut","pre');

  const again = rig(t, { dir: r.dir });
  await again.writer.pump(RUN, [lead], again.server.runtime);
  const lines = readFileSync(r.file, "utf8").split("\n").filter(Boolean);
  const unreadable = lines.filter((line) => {
    try {
      JSON.parse(line);
      return false;
    } catch {
      return true;
    }
  });
  assert.equal(unreadable.length, 1, "only the cut line, on a line of its own");
  assert.equal(again.records().length, lines.length - 1, "every other line is a whole record");
  assert.ok(again.records().length > good);
  assert.ok(
    again.records().some((x) => x.session === lead.id && x.kind === "session"),
    "the first record after the cut line is whole, not glued to it",
  );
});

test("a run file stops at its cap with one truncated record, and a later tick or a restart reads nothing more", async (t) => {
  const r = rig(t, { maxBytes: 4000 });
  await r.writer.pump(RUN, r.sessions, r.server.runtime);
  const records = r.records();
  assert.ok(statSync(r.file).size <= 4000, String(statSync(r.file).size));
  assert.equal(records.filter((x) => x.kind === "truncated").length, 1);
  assert.equal(records.at(-1)?.kind, "truncated");
  assert.equal(records.at(-1)?.reason, "run-cap");

  const calls = r.server.calls.length;
  await r.writer.pump(RUN, r.sessions, r.server.runtime);
  assert.equal(r.server.calls.length, calls, "a truncated run is not read again");

  const again = rig(t, { dir: r.dir, maxBytes: 4000 });
  await again.writer.pump(RUN, again.sessions, again.server.runtime);
  assert.equal(again.server.calls.length, 0, "nor after a restart");
  assert.equal(again.records().length, records.length);
});

test("the default cap is 8 MiB per run", async () => {
  const { TRAIL_RUN_MAX_BYTES } = await import("../src/run/trail.js");
  assert.equal(TRAIL_RUN_MAX_BYTES, 8 * 1024 * 1024);
});

test("no secret reaches the file: an exact key, a token assignment and a key block in input and output", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  r.server.messages.set(lead.id, [
    msg("msg_s", "assistant", {
      ...settled,
      agent: "lead",
      finish: "stop",
      text: `the key is ${SECRET}`,
      tools: [
        call("c1", "shell", {
          input: { command: `GITHUB_TOKEN=${invented("ghp_")} curl -u me:${SECRET} https://x.test` },
          output: [text(`${pemBlock("PRIVATE KEY", invented("MIIEvQ"))}\nSECRET_VALUE=hunter2hunter2`)],
          time: { created: 1, ran: 1, completed: 2 },
        }),
      ],
    }),
  ]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const raw = readFileSync(r.file, "utf8");
  for (const leak of [SECRET, invented("ghp_"), "MIIEvQ", "hunter2", "BEGIN PRIVATE"]) assert.ok(!raw.includes(leak), `leaked ${leak}`);
  assert.match(raw, /GITHUB_TOKEN=\[MASKED\]/);
});

test("a long output keeps only a 500-character preview and its real size", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const big = "line of output\n".repeat(2000);
  r.server.messages.set(lead.id, [
    msg("msg_b", "assistant", {
      ...settled,
      tools: [call("c1", "shell", { input: { command: "make" }, output: [text(big)], time: { created: 1, ran: null, completed: 2 } })],
    }),
  ]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const tool = r.records().find((x) => x.kind === "tool");
  assert.equal(tool?.output_chars, big.length);
  assert.ok(tool?.output_preview.length < PREVIEW_CHARS + 60);
  assert.match(tool?.output_preview, /more characters\]$/);
});

test("a tool nobody has seen is written with its input as one key: value line per field, and a missing key is no error", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const at = { created: 1, ran: null, completed: 2 };
  r.server.messages.set(lead.id, [
    msg("msg_u", "assistant", {
      ...settled,
      tools: [
        call("c1", "edit", { input: { filePath: "a.txt", oldString: "x", newString: "y" }, output: [text("ok")], time: at }),
        call("c2", "glob", { status: "unknown" }),
        call("c3", "webfetch", { status: "streaming", input: '{"url":"https://x.test' }),
        call("c4", "write", { input: {}, output: [{ type: "file", text: null, name: "a.png", uri: "file:///a.png", mime: "image/png" }] }),
        call("c5", "shell", { status: "error", input: { command: "false" }, error: { type: "ToolError", message: "exit 1", status: null }, time: at }),
      ],
    }),
    msg("msg_bare", "assistant", { time: { created: null, completed: 5 } }),
    msg("msg_new_kind", "other", { time: { created: 1, completed: null } }),
  ]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.equal(r.logs.length, 0, "nothing was logged as an error");
  const tools = r.records().filter((x) => x.kind === "tool");
  assert.equal(tools[0]?.input_preview, "filePath: a.txt\noldString: x\nnewString: y");
  assert.equal(tools[1]?.status, "unknown");
  assert.equal(tools[2]?.input_preview, '{"url":"https://x.test');
  assert.equal(tools[3]?.output_preview, "[file a.png image/png]");
  assert.equal(tools[4]?.status, "error");
  assert.equal(tools[4]?.error, "ToolError: exit 1");
  assert.ok(r.records().some((x) => x.msg === "msg_bare" && x.kind === "assistant"));
  assert.ok(!r.records().some((x) => x.msg === "msg_new_kind"));
  assert.equal(r.writer.errors, 0);
});

const FLAT: TrailTree = { dir: "/home/abox-agent/work/acme__web@0", members: [{ repo: "acme/web", folder: "" }] };
const NESTED: TrailTree = { dir: "/home/abox-agent/work/project.shop@1", members: [{ repo: "acme/web", folder: "web" }, { repo: "acme/api", folder: "acme__api" }] };

test("a tool call names a file inside the run's own repositories only", () => {
  const on = (path: unknown, tree = FLAT, name = "read", field = "filePath") => fileOfCall(name, { [field]: path }, tree);
  const file = { member: "acme/web", path: "src/a.ts" };
  for (const path of ["src/a.ts", "./src/a.ts", "src/x/../a.ts", `${FLAT.dir}/src/a.ts`, `${FLAT.dir}//src/./a.ts`]) assert.deepEqual(on(path), file, path);
  for (const field of ["path", "filePath", "file_path", "notebook_path"]) assert.deepEqual(on("src/a.ts", FLAT, "Edit", field), file, field);
  assert.deepEqual(on("web/src/a.ts", NESTED), file);
  assert.deepEqual(on(`${NESTED.dir}/acme__api/b.ts`, NESTED), { member: "acme/api", path: "b.ts" });
  assert.deepEqual(on("..a/b.ts"), { member: "acme/web", path: "..a/b.ts" });
  const elsewhere = ["/etc/hosts", "~", "~/.config/a.json", "../acme__docs@0/a.ts", "src/../../x", "..", ".", "", FLAT.dir, `${FLAT.dir}/../acme__web@01/a.ts`, "/home/abox-agent/work/acme__web@01/a.ts", "a\nb", "a\u0000", "x".repeat(301), 7, undefined];
  for (const path of elsewhere) assert.equal(on(path), null, String(path));
  for (const path of ["README.md", "scratch/a.txt", "web", "webby/a.ts", "web/../scratch/a", "../acme__web@0/a.ts"]) assert.equal(on(path, NESTED), null, path);
  for (const name of ["bash", "shell", "glob", "webfetch"]) assert.equal(on("src/a.ts", FLAT, name), null, name);
  for (const input of [undefined, null, "src/a.ts", []]) assert.equal(fileOfCall("read", input, FLAT), null);
});

test("a tool record has its file as fields of their own, and none for a path with a secret or outside the run", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const time = { created: 1, ran: null, completed: 2 };
  const tools = ["src/a.ts", `keys/${SECRET}.txt`, `conf/API_KEY=${invented("", 12)}`, "/etc/shadow"].map((filePath, n) => call(`c${n}`, "read", { input: { filePath }, time }));
  r.server.messages.set(lead.id, [msg("m", "assistant", { ...settled, tools })]);
  await r.writer.pump({ ...RUN, tree: FLAT }, [lead], r.server.runtime);
  const files = r.records().filter((x) => x.kind === "tool").map(({ member, path }) => ({ member, path }));
  const none = { member: undefined, path: undefined };
  assert.deepEqual(files, [{ member: "acme/web", path: "src/a.ts" }, none, none, none]);
  assert.ok(!readFileSync(r.file, "utf8").includes(SECRET));
});

test("a failed step and a failed idle message carry their error text", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const limited = { type: "ProviderError", message: "rate limited", status: 429 };
  r.server.messages.set(lead.id, [
    msg("m1", "assistant", { ...settled, finish: "error", error: limited }),
    msg("m2", "idle", { time: { created: 3, completed: null }, outcome: "failed", error: limited }),
  ]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const [step, idle] = r.records().filter((x) => x.kind === "assistant" || x.kind === "idle");
  assert.equal(step?.error, "ProviderError (HTTP 429): rate limited");
  assert.equal(idle?.outcome, "failed");
  assert.equal(idle?.error, "ProviderError (HTTP 429): rate limited");
});

test("a user-run shell message is recorded when it has finished", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  r.server.messages.set(lead.id, [msg("sh1", "shell", { time: { created: 1, completed: null }, status: "running", command: "sleep 5", output: "" })]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.equal(r.records().filter((x) => x.kind === "shell").length, 0);
  const shell = r.server.messages.get(lead.id)[0] as Message;
  shell.status = "exited";
  shell.time.completed = 6;
  shell.output = "done\n";
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const written = r.records().find((x) => x.kind === "shell");
  assert.equal(written?.command_preview, "sleep 5");
  assert.equal(written?.output_preview, "done\n");
});

test("a failing read is counted and logged once per run, and the next tick writes normally", async (t) => {
  const r = rig(t);
  r.server.failNext = new Error("server went away");
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  assert.equal(r.writer.errors, 1);
  assert.equal(r.logs.length, 1);
  assert.equal(r.logs[0]?.run_id, RUN.run_id);
  assert.match(String(r.logs[0]?.error), /server went away/);

  r.server.failNext = new Error("again");
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  assert.equal(r.writer.errors, 2);
  assert.equal(r.logs.length, 1, "the journal hears about it once per run");

  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  assert.ok(r.records().some((x) => x.kind === "idle"), "and the trail recovers");
});

test("one failing session does not stop the others", async (t) => {
  const r = rig(t);
  const triage = only(r, "triage")[0] as TrailSession;
  const lead = only(r, "lead")[0] as TrailSession;
  await r.writer.pump(RUN, [{ ...triage, id: "ses_missing" }, lead], r.server.runtime);
  assert.equal(r.writer.errors, 1);
  assert.ok(r.records().some((x) => x.session === lead.id && x.kind === "idle"));
});

test("a trail directory that cannot be created is an error to count, not to throw", async (t) => {
  const r = rig(t);
  writeFileSync(join(r.dir, "trails"), "not a directory");
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  assert.equal(r.writer.errors, 1);
});

test("a run id that is not a plain name never becomes a path", async (t) => {
  const r = rig(t);
  for (const bad of ["../escape", "a/b", "", ".hidden", "x".repeat(200)]) {
    await r.writer.pump({ ...RUN, run_id: bad }, only(r, "triage"), r.server.runtime);
  }
  assert.equal(r.writer.errors, 5);
  assert.equal(r.server.calls.length, 0);
});

test("only the first sessions of a very large tree are read in one tick", async (t) => {
  const r = rig(t);
  const many = Array.from({ length: 50 }, (_, i) => ({ id: `ses_${i}`, agent: "builder", parent: null, model: null }));
  const server = fakeTrail(Object.fromEntries(many.map((x) => [x.id, [] as Message[]])));
  await r.writer.pump(RUN, many, server.runtime);
  assert.equal(r.records().filter((x) => x.kind === "session").length, 32);
});

test("a final pass reads the sessions the file already knows; a tick does not", async (t) => {
  const r = rig(t);
  const [triage, lead, builder] = [only(r, "triage")[0], only(r, "lead")[0], only(r, "builder")[0]] as TrailSession[];
  await r.writer.pump(RUN, [triage, lead, builder] as TrailSession[], r.server.runtime);
  const before = r.records().length;

  const step = msg("msg_late", "assistant", { ...settled, text: "late step" });
  const again = rig(t, { dir: r.dir });
  again.server.messages.set((builder as TrailSession).id, [...r.server.messages.get((builder as TrailSession).id), step]);

  await again.writer.pump(RUN, [lead] as TrailSession[], again.server.runtime);
  assert.equal(again.records().length, before, "a tick reads only the sessions it was given");

  await again.writer.pump(RUN, [lead] as TrailSession[], again.server.runtime, true);
  const late = again.records().find((x) => x.msg === "msg_late");
  assert.equal(late?.session, (builder as TrailSession).id);
  assert.equal(late?.parent, (lead as TrailSession).id, "the parent comes from the session record already in the file");
});

test("no field escapes the last redaction: an exact secret in a field nothing else masks is not written", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  r.server.messages.set(lead.id, [msg("m1", "idle", { time: { created: 1, completed: null }, outcome: `done ${SECRET}` })]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.ok(!readFileSync(r.file, "utf8").includes(SECRET));
  assert.equal(r.records().find((x) => x.kind === "idle")?.outcome, "done [MASKED]");
});

test("messages of a kind schema 1 does not record write nothing", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  // a harness's kinds the contract has no word for (OpenCode's agent-switched, skill, compaction) are `other`
  r.server.messages.set(lead.id, [1, 2, 3].map((n) => msg(`k${n}`, "other", { time: { created: n, completed: null } })));
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.deepEqual(r.records().map((x) => x.kind), ["session"], "only the session record");
  const size = statSync(r.file).size;
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.equal(statSync(r.file).size, size);
});

test("the sessions of a tick are read together but written in the order given", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, [only(r, "lead")[0], only(r, "triage")[0]] as TrailSession[], r.server.runtime);
  const order = [...new Set(r.records().map((x) => x.session))];
  assert.deepEqual(order, [only(r, "lead")[0]?.id, only(r, "triage")[0]?.id]);
  assert.deepEqual(r.records().map((x) => x.n), r.records().map((_, i) => i + 1));
});

test("a file an agent writes with an unknown tool is masked as the text it is (real line breaks, quotes unescaped)", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const at = { created: 1, ran: null, completed: 2 };
  r.server.messages.set(lead.id, [
    msg("msg_w", "assistant", {
      ...settled,
      tools: [
        call("w1", "write", { input: { path: "config.json", content: '{"password": "hunter2hunter2", "user": "me"}' }, time: at }),
        call("w2", "write", { input: { path: "app.yml", content: "db:\n  password: hunter2hunter2\n  user: me\n" }, time: at }),
        call("w3", "edit", { input: { path: ".env", content: "X=0\nA=1\nDB_HOST=db\nDB_PORT=5432\n" }, time: at }),
      ],
    }),
  ]);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const text = readFileSync(r.file, "utf8");
  assert.ok(!text.includes("hunter2hunter2"), "no password reached the file");
  assert.ok(!/DB_HOST=db|DB_PORT=5432/.test(text), "a dotenv file written by the agent is masked whole");
  assert.ok(text.includes('"user: me"') || text.includes("user: me") || text.includes('user\\": \\"me'), "the rest of what it wrote is still there");
});

test("a run with more sessions than the trail follows is counted and logged once, not silently cut", async (t) => {
  const r = rig(t);
  const many: TrailSession[] = Array.from({ length: 40 }, (_, i) => ({ id: `ses_extra_${i}`, agent: "builder", parent: null, model: "p/m" }));
  for (const session of many) r.server.messages.set(session.id, []);
  await r.writer.pump(RUN, many, r.server.runtime);
  assert.equal(r.writer.errors, 1);
  assert.equal(r.logs.length, 1);
  assert.match(String(r.logs[0]?.error), /40 sessions/);
});

test("after an append that failed part way, the next record starts on a line of its own", async (t) => {
  const r = rig(t);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  const before = r.records().length;
  chmodSync(r.file, 0o400);
  const lead = only(r, "lead")[0] as TrailSession;
  await r.writer.pump(RUN, [lead], r.server.runtime); // cannot append: counted, not thrown
  chmodSync(r.file, 0o600);
  if (r.writer.errors === 0) return; // running as root: a read-only file is still writable
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const lines = readFileSync(r.file, "utf8").split("\n").filter(Boolean);
  assert.ok(lines.every((line) => { try { JSON.parse(line); return true; } catch { return false; } }), "every line is a whole record");
  assert.ok(r.records().length > before);
});

test("two runs in flight keep their own trails, each written once (a trail per run)", async (t) => {
  const r = rig(t);
  const other: TrailRun = { run_id: "20261103T164500000Z-ef567890", thread: "acme/other#3", repo: "acme/other" };
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  await r.writer.pump(other, only(r, "triage"), r.server.runtime);
  await r.writer.pump(RUN, only(r, "triage"), r.server.runtime);
  await r.writer.pump(other, only(r, "triage"), r.server.runtime);
  const otherFile = join(r.dir, "trails", `${other.run_id}.jsonl`);
  const theirs = readFileSync(otherFile, "utf8").trim().split("\n").map((line) => JSON.parse(line) as Rec);
  assert.deepEqual(r.records().map((x) => x.kind), ["session", "synthetic", "user", "assistant", "idle"]);
  assert.deepEqual(theirs.map((x) => x.kind), ["session", "synthetic", "user", "assistant", "idle"]);
  assert.ok(theirs.every((x) => x.run_id === other.run_id && x.thread === "acme/other#3"));
  assert.deepEqual(theirs.map((x) => x.n), [1, 2, 3, 4, 5], "each run counts its own records");
});

test("a session whose updated has not moved since the last read is not read again", async (t) => {
  const r = rig(t);
  const lead = { ...(only(r, "lead")[0] as TrailSession), updated: 100 };
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const calls = r.server.calls.length;
  assert.ok(calls > 0);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.equal(r.server.calls.length, calls, "no read while updated holds");
  await r.writer.pump(RUN, [{ ...lead, updated: 101 }], r.server.runtime);
  assert.ok(r.server.calls.length > calls, "read once it moved");
});

test("a session with no updated (an old server, a double) is read every tick, from where the last read left off", async (t) => {
  const r = rig(t);
  const lead = only(r, "lead")[0] as TrailSession;
  const server = fakeTrail({ [lead.id]: trailTranscript("lead") }, { pageSize: 2 });
  await r.writer.pump(RUN, [lead], server.runtime);
  const first = server.calls.length;
  await r.writer.pump(RUN, [lead], server.runtime);
  const second = server.calls.slice(first);
  assert.ok(second.length > 0, "read again");
  assert.ok(second.length < first, "not from the first message");
  assert.equal(typeof second[0]?.from, "string");
});

test("a changed session is read from the cursor of its last page, and what it adds is written after the rest", async (t) => {
  const r = rig(t);
  const lead = { ...(only(r, "lead")[0] as TrailSession), updated: 1 };
  const full = trailTranscript("lead");
  const server = fakeTrail({ [lead.id]: full.slice(0, 5) }, { pageSize: 2 });
  await r.writer.pump(RUN, [lead], server.runtime);
  // pages [0,1] [2,3] [4], the last with no next: the last page with messages was fetched from the second page's next
  assert.equal(server.calls.length, 3);
  const lastFetch = server.calls.at(-1)?.from;
  assert.equal(typeof lastFetch, "string");
  const before = r.records().length;
  server.messages.set(lead.id, full.map((m) => structuredClone(m)));
  const mark = server.calls.length;
  await r.writer.pump(RUN, [{ ...lead, updated: 2 }], server.runtime);
  assert.deepEqual(server.calls[mark], { id: lead.id, from: lastFetch }, "from the last page's cursor");
  const keys = r.records().map((x) => `${x.kind}|${x.msg ?? ""}|${x.call ?? ""}`);
  assert.equal(new Set(keys).size, keys.length, "no record twice");
  const all = rig(t);
  await all.writer.pump(RUN, [lead], fakeTrail({ [lead.id]: full }).runtime);
  assert.equal(r.records().length, all.records().length, "the same records as one read of the whole session");
  assert.ok(r.records().length > before);
});

test("a last message that grows in place is read again from its page and written once, when it settles", async (t) => {
  const r = rig(t);
  const lead = { ...(trailSessions().find((x) => x.agent === "lead") as TrailSession), updated: 1 };
  const messages = leadInProgress();
  const server = fakeTrail({ [lead.id]: messages }, { pageSize: 2 });
  const open = messages.at(-1) as Message;
  await r.writer.pump(RUN, [lead], server.runtime);
  assert.ok(!r.records().some((x) => x.msg === open.id));

  const live = server.messages.get(lead.id).at(-1) as Message;
  live.text = [live.text, "more"].join("\n");
  live.time.completed = (live.time.created ?? 0) + 5000;
  live.finish = "stop";
  live.cost = 0.001;
  live.tokens = { input: 10, output: 20, reasoning: 0, cache_read: 0, cache_write: 0 };
  const mark = server.calls.length;
  await r.writer.pump(RUN, [{ ...lead, updated: 2 }], server.runtime);
  assert.equal(typeof server.calls[mark]?.from, "string", "from the open message's page, not the first");
  await r.writer.pump(RUN, [{ ...lead, updated: 3 }], server.runtime);
  assert.equal(r.records().filter((x) => x.msg === open.id && x.kind === "assistant").length, 1);
});

test("a final pass reads a session whose updated has not moved", async (t) => {
  const r = rig(t);
  const lead = { ...(only(r, "lead")[0] as TrailSession), updated: 7 };
  await r.writer.pump(RUN, [lead], r.server.runtime);
  const calls = r.server.calls.length;
  await r.writer.pump(RUN, [lead], r.server.runtime, true);
  assert.ok(r.server.calls.length > calls);
});

test("a failed read leaves the session's mark: the next tick reads it although its updated did not move", async (t) => {
  const r = rig(t);
  const lead = { ...(only(r, "lead")[0] as TrailSession), updated: 7 };
  r.server.failNext = new Error("boom");
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.equal(r.records().length, 0);
  await r.writer.pump(RUN, [lead], r.server.runtime);
  assert.ok(r.records().length > 0);
});

test("the pump gives each session its updated: the polled session's from its info, the children's from the tree", async (t) => {
  const r = rig(t);
  const [lead, builder] = [only(r, "lead")[0], only(r, "builder")[0]] as TrailSession[];
  const seen: TrailSession[][] = [];
  const runs: TrailedRun[] = [];
  const writer = { pump: async (run: TrailedRun, sessions: readonly TrailSession[]) => void (seen.push([...sessions]), runs.push(run)) };
  const tree = { totalUSD: 0, unpriced: false, sessions: [lead, builder], updated: { [(lead as TrailSession).id]: 1, [(builder as TrailSession).id]: 5 } };
  const pump = new TrailPump(() => ({ config: { repos: [], projects: [] }, paths: { workspaceRoot: "/w" }, costs: { liveTree: () => tree }, trailWriter: writer, runtime: r.server.runtime }) as unknown as Deps);
  const active = { ...RUN, session_id: (lead as TrailSession).id } as unknown as ActiveRun;
  await pump.pumpTrail(active, neutralSession({ id: (lead as TrailSession).id, title: "t", created: 0, updated: 9 }));
  assert.deepEqual(seen[0]?.map((s) => [s.id, s.updated]), [[(lead as TrailSession).id, 9], [(builder as TrailSession).id, 5]]);
  // and where the run works, which its tool calls' files are told from
  assert.deepEqual(runs, [{ ...RUN, tree: { dir: "/w/acme__web@0", members: [{ repo: RUN.repo, folder: "" }] } }]);
});
