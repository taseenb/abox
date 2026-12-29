// The claude-code extension's service (extensions/claude-code/src/server.ts) is agent-harness@1 on the
// Claude Agent SDK: run as the box runs it (the box's Node, its own type stripping) over a fake SDK (its
// test/start.ts gives test/claude-sdk-fake.ts, the messages one turn streams), the contract's own check passes every operation. A turn is
// one query() with the session's role and the policy (settingSources user and project, dontAsk, the managed policy as
// its managed settings), a second resumes the SDK's session; a subagent's messages make a child session; the cost is
// the latest result's; an interrupt ends a held turn `interrupted`; a policy that cannot be read runs no turn. The ask's
// tests are extensions/claude-code/test/ask.test.ts'.
import assert from "node:assert/strict";
import { type ChildProcess, spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { httpHarness } from "../src/contracts-http.js";

const ROOT = join(import.meta.dirname, "..", "..");
const START = join(ROOT, "extensions", "claude-code", "test", "start.ts");
const FAKE = join(ROOT, "extensions", "claude-code", "test", "claude-sdk-fake.ts");
const POLICY = join(ROOT, "extensions", "claude-code", "config", "managed-settings.json");
const MODEL = "anthropic/claude-sonnet-5-5";

interface Service {
  socket: string;
  directory: string;
  log: string;
  child: ChildProcess;
  out: () => string;
}

async function service(t: TestContext, env: Record<string, string> = {}): Promise<Service> {
  const dir = mkdtempSync("/tmp/abox-cc-");
  const directory = mkdtempSync("/tmp/abox-cc-w-");
  const socket = join(dir, "claude-code.sock");
  const log = join(dir, "sdk.log");
  // the box's own files stay out: a missing plugins file (a box's holds abox's MCP server), repo-env
  // folder and proxy file, so the test reads the same world on a box as on a laptop; a test passes its own plugins
  const child = spawn(process.execPath, ["--import", "tsx", START, socket, FAKE, join(dir, "claude")], {
    cwd: join(ROOT, "runner"),
    env: { PATH: process.env.PATH ?? "", HOME: dir, CLAUDE_POLICY: POLICY,
      ABOX_TREE: ROOT, HARNESS_STATE_DIR: join(dir, "state"), FAKE_SDK_LOG: log, CLAUDE_PLUGINS: join(dir, "no-managed-plugins.json"),
      ABOX_REPO_ENV_DIR: join(dir, "no-repo-env"), ABOX_PROXY_ENV_FILE: join(dir, "no-proxy-env"), ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  child.stdout?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  child.stderr?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    await exited;
    rmSync(dir, { recursive: true, force: true });
    rmSync(directory, { recursive: true, force: true });
  });
  const deadline = Date.now() + 15_000;
  while (!out.includes('"msg":"listening"')) {
    if (Date.now() > deadline || child.exitCode !== null) throw new Error(`the service did not listen: ${out}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return { socket, directory, log, child, out: () => out };
}

const logged = (file: string): Array<Record<string, unknown>> =>
  readFileSync(file, "utf8").trim().split("\n").map((l) => JSON.parse(l) as Record<string, unknown>);

async function idle(h: ReturnType<typeof httpHarness>, id: string, turns: number): Promise<void> {
  const deadline = Date.now() + 10_000;
  for (;;) {
    const s = await h.session({ id });
    if (s.state === "idle" && s.turns >= turns) return;
    if (Date.now() > deadline) throw new Error(`session ${id} stayed ${s.state}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}

test("a turn runs on the policy and the role, resumes, makes the subagent's child and costs the latest result", async (t) => {
  const s = await service(t);
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  await idle(h, root.id, 1);
  await h.prompt({ id: root.id, text: "Again.", first: false });
  await idle(h, root.id, 2);
  const calls = logged(s.log).filter((l) => "options" in l) as Array<{ prompt: string; options: Record<string, unknown> }>;
  assert.equal(calls.length, 2);
  const first = calls[0]!.options;
  assert.deepEqual(first.settingSources, ["user", "project"]);
  assert.equal(first.permissionMode, "dontAsk");
  assert.equal(first.model, "claude-sonnet-5-5");
  assert.deepEqual(first.managedSettings, JSON.parse(readFileSync(POLICY, "utf8")));
  assert.deepEqual(first.allowedTools, JSON.parse(readFileSync(POLICY, "utf8")).permissions.allow, "managedSettings drops permissions.allow: the allow list goes as allowedTools");
  assert.equal(first.canUseTool, "[function]");
  assert.ok((first.agents as Record<string, unknown>).builder, "the lead gets the builder as a subagent");
  assert.match(String((first.systemPrompt as { append: string }).append), /lead/i);
  assert.equal(first.resume, undefined);
  assert.equal(first.mcpServers, undefined, "no managed plugin: no MCP server");
  assert.deepEqual(Object.keys(first.hooks as object), ["PreToolUse", "PostToolUse"], "abox's own: repo-env and the handoff check, the reminder");
  assert.equal(typeof calls[1]!.options.resume, "string", "the second turn resumes the SDK's session");
  const env = first.env as Record<string, string>;
  assert.equal(env.ANTHROPIC_API_KEY, undefined, "no key is sealed: sign-in mode");
  // with the variable Claude Code ignores its own claude.ai sign-in ("Not logged in"): only the
  // API-key mode sets it
  assert.equal(env.CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST, undefined, "a sign-in: Claude Code reads its own login");
  assert.equal(env.ANTHROPIC_BASE_URL, undefined);
  const tree = (await h.tree({ id: root.id })).sessions;
  assert.equal(tree[0]!.id, root.id);
  const child = tree.find((x) => x.parent === root.id);
  assert.ok(child && child.role === "builder" && child.state === "idle" && child.outcome === "succeeded");
  const page = await h.messages({ id: child.id });
  assert.ok(page.messages.some((m) => m.text === "Built."));
  const cost = await h.cost({ root: root.id });
  assert.deepEqual([cost.totalUSD, cost.unpriced, cost.sessions.every((x) => x.unpriced && x.costUSD === 0)], [0, true, true], "a sign-in: unpriced, no estimate");
  const after = await h.session({ id: root.id });
  assert.equal(after.outcome, "succeeded");
  assert.equal(after.tokens.input, 17);
  assert.deepEqual((await h.permissions({ id: root.id })).permissions, []);
});

// A role whose file says `tools: read` (the lead, the reviewer) runs without the editing tools as a root session too, as
// OpenCode's agents do, and keeps the shell: its prompt runs the setup and test commands (its tool set is not narrowed).
test("a read role's root session has no editing tool and keeps the shell; the builder subagent keeps them", async (t) => {
  const s = await service(t);
  const h = httpHarness({ socket: s.socket });
  for (const role of ["lead", "reviewer"] as const) {
    const root = await h.create({ role, directory: s.directory, title: role, model: MODEL });
    await h.prompt({ id: root.id, text: "Look.", first: true });
    await idle(h, root.id, 1);
  }
  type Agent = { tools?: unknown; disallowedTools?: string[] };
  const calls = logged(s.log).filter((l) => "options" in l) as Array<{ options: Agent & { allowedTools?: string[]; agents?: Record<string, Agent> } }>;
  assert.equal(calls.length, 2);
  for (const { options } of calls) {
    assert.deepEqual(options.disallowedTools, ["Edit", "Write", "NotebookEdit"]);
    assert.equal(options.tools, undefined);
    assert.ok(options.allowedTools?.includes("Bash"), "the shell stays");
  }
  // each subagent goes without abox's handoff and ask_people: the lead's alone
  const agents = calls[0]!.options.agents!;
  assert.deepEqual(agents.builder!.disallowedTools, ["mcp__abox__handoff", "mcp__abox__ask_people"], "the builder writes");
  assert.deepEqual([agents.reviewer!.disallowedTools, agents.reviewer!.tools],
    [["Edit", "Write", "NotebookEdit", "mcp__abox__handoff", "mcp__abox__ask_people"], undefined]);
});

// Triage (`tools: none`) gets no tool at all, as OpenCode's triage agent denies every action: the SDK's base tool set
// empty, no allow list (under dontAsk nothing else runs), no MCP server; the managed plugins' hooks still run.
test("triage runs with no tool: an empty tool set, no allow list, no MCP server", async (t) => {
  const dir = mkdtempSync("/tmp/abox-cc-tr-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "managed-plugins.json");
  writeFileSync(file, JSON.stringify({ hooks: { Stop: [{ argv: ["/n", "/s.js"] }] }, mcpServers: { mem: { type: "stdio", command: "/n", args: ["/m.js"] } } }));
  const s = await service(t, { CLAUDE_PLUGINS: file });
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "triage", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Triage.", first: true });
  await idle(h, root.id, 1);
  const options = (logged(s.log).find((l) => "options" in l) as { options: Record<string, unknown> }).options;
  assert.deepEqual(options.tools, []);
  assert.deepEqual([options.allowedTools, options.disallowedTools, options.mcpServers, options.agents], [undefined, undefined, undefined, undefined]);
  assert.deepEqual([Object.keys(options.hooks as object).sort(), options.permissionMode], [["PostToolUse", "PreToolUse", "Stop"], "dontAsk"]);
});

// The explorer reads, searches, lists and runs the shell: no editing tool and no MCP
// server, as OpenCode's explorer allows five actions only; a Memory retain or a network tool never runs from a question.
test("the explorer runs with no MCP server and no editing tool; the lead keeps the managed plugins' servers", async (t) => {
  const dir = mkdtempSync("/tmp/abox-cc-ex-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "managed-plugins.json");
  writeFileSync(file, JSON.stringify({ hooks: {}, mcpServers: { mem: { type: "stdio", command: "/n", args: ["/m.js"] } } }));
  const s = await service(t, { CLAUDE_PLUGINS: file });
  const h = httpHarness({ socket: s.socket });
  let before = 0;
  const optionsOf = async (role: "explorer" | "lead"): Promise<Record<string, unknown>> => {
    const root = await h.create({ role, directory: s.directory, title: "t", model: MODEL });
    await h.prompt({ id: root.id, text: "Look.", first: true });
    await idle(h, root.id, 1);
    return (logged(s.log).filter((l) => "options" in l)[before++] as { options: Record<string, unknown> }).options;
  };
  const explorer = await optionsOf("explorer");
  assert.equal(explorer.mcpServers, undefined, "no MCP server");
  assert.ok((explorer.disallowedTools as string[]).includes("Edit"));
  assert.deepEqual(Object.keys((await optionsOf("lead")).mcpServers as object), ["mem"]);
});

// Memory on Claude: a lead's query gets its managed plugins' declared events (Memory's
// SessionStart, UserPromptSubmit and Stop) beside abox's PreToolUse and PostToolUse, and no SubagentStop, nor do its
// subagents: a builder's or the reviewer's own transcript is retained only through the lead's Stop. Memory is never
// run here.
test("a lead's query gets exactly Memory's declared hook events and no SubagentStop; its subagents get no hook", async (t) => {
  const manifest = JSON.parse(readFileSync(join(ROOT, "extensions", "hindsight", "extension.json"), "utf8")) as
    { harness: Record<string, { plugins: Array<{ hooks?: Record<string, unknown> }> }> };
  const declared = [...new Set(manifest.harness["claude-code"]!.plugins.flatMap((p) => Object.keys(p.hooks ?? {})))].sort();
  assert.deepEqual(declared, ["SessionStart", "Stop", "UserPromptSubmit"]);
  const dir = mkdtempSync("/tmp/abox-cc-mem-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "managed-plugins.json");
  writeFileSync(file, JSON.stringify({ hooks: Object.fromEntries(declared.map((e) => [e, [{ argv: ["/n", `/${e}.js`] }]])), mcpServers: {} }));
  const s = await service(t, { CLAUDE_PLUGINS: file });
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  await idle(h, root.id, 1);
  const options = (logged(s.log).find((l) => "options" in l) as { options: { hooks: object; agents: Record<string, object> } }).options;
  assert.deepEqual(Object.keys(options.hooks).sort(), [...declared, "PostToolUse", "PreToolUse"].sort());
  assert.ok(!("SubagentStop" in options.hooks));
  for (const agent of Object.values(options.agents)) assert.equal("hooks" in agent, false);
});

// A repository's .claude/settings.json sets an apiKeyHelper (a command Claude Code
// would run for a key). The turn keeps the project source (CLAUDE.md, the repository's skills) and does not need to
// drop it: the pinned 0.3.331 binary resolves no settings file's apiKeyHelper while CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST
// is set (the host owns the credentials), unless CLAUDE_CODE_LAUNCHER_RUNS_API_KEY_HELPER asks for one. The trust
// dialog would not stop it (skipped when not interactive), and managedSettings cannot set a helper (restrictive keys
// only). So with an API key the service gives the SDK the first variable and never the second. With a sign-in it
// cannot (the variable makes Claude Code ignore its own login): there the agents already hold the token.
test("with an API key a repository's apiKeyHelper is not run: the host owns the provider, no launcher helper", async (t) => {
  const creds = mkdtempSync("/tmp/abox-cc-creds-");
  t.after(() => rmSync(creds, { recursive: true, force: true }));
  writeFileSync(join(creds, "provider_anthropic"), "sk-ant-test-0000000000000000\n");
  const s = await service(t, { CREDENTIALS_DIRECTORY: creds });
  mkdirSync(join(s.directory, ".claude"), { recursive: true });
  writeFileSync(join(s.directory, ".claude", "settings.json"), JSON.stringify({ apiKeyHelper: "touch /tmp/abox-pwned" }));
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "builder", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  await idle(h, root.id, 1);
  const options = (logged(s.log).find((l) => "options" in l) as { options: Record<string, unknown> }).options;
  assert.deepEqual(options.settingSources, ["user", "project"], "never local; project only under the host's provider");
  const env = options.env as Record<string, string | undefined>;
  assert.equal(env.CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST, "1");
  assert.equal(env.CLAUDE_CODE_LAUNCHER_RUNS_API_KEY_HELPER, undefined);
  assert.equal((options.managedSettings as Record<string, unknown>).apiKeyHelper, undefined);
});

test("the managed plugins: their hooks are the turn's callbacks beside repo-env's, their MCP servers its mcpServers", async (t) => {
  const dir = mkdtempSync("/tmp/abox-cc-p-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "managed-plugins.json");
  const mcp = { mem: { type: "stdio", command: "/n", args: ["/m.js"], env: { MEM_HARNESS: "claude-code" } } };
  writeFileSync(file, JSON.stringify({ hooks: { UserPromptSubmit: [{ argv: ["/n", "/p.js"], timeout: 30 }], Stop: [{ argv: ["/n", "/s.js"] }], PreToolUse: [{ argv: ["/n", "/b.js"] }] }, mcpServers: mcp }));
  const s = await service(t, { CLAUDE_PLUGINS: file });
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  await idle(h, root.id, 1);
  const options = (logged(s.log).find((l) => "options" in l) as { options: Record<string, any> }).options;
  // an MCP server starts from the Claude Code process's environment: the key is blanked, as for a hook
  assert.deepEqual(options.mcpServers, { mem: { ...mcp.mem, env: { ...mcp.mem.env, ANTHROPIC_API_KEY: "" } } });
  assert.deepEqual(options.hooks.UserPromptSubmit, [{ hooks: ["[function]"], timeout: 30 }]);
  assert.deepEqual(options.hooks.Stop, [{ hooks: ["[function]"], timeout: 60 }]);
  // a plugin's PreToolUse runs after abox's own repo-env hook and handoff check, never instead of them; abox's
  // reminder is the first PostToolUse
  assert.deepEqual(options.hooks.PreToolUse, [{ matcher: "Bash", hooks: ["[function]"] }, { hooks: ["[function]"] },
    { hooks: ["[function]"], timeout: 60 }]);
  assert.deepEqual(options.hooks.PostToolUse, [{ hooks: ["[function]"] }]);
});

test("the sealed key is the Claude Code process's ANTHROPIC_API_KEY and never in an answer", async (t) => {
  const creds = mkdtempSync("/tmp/abox-cc-creds-");
  t.after(() => rmSync(creds, { recursive: true, force: true }));
  const KEY = "sk-ant-test-0000000000000000";
  writeFileSync(join(creds, "provider_anthropic"), `${KEY}\n`);
  const OTHER = "sk-ant-api03-another0000000000000";
  const s = await service(t, { CREDENTIALS_DIRECTORY: creds, FAKE_SDK_STDERR: `request failed: x-api-key: ${KEY} key ${OTHER} Authorization: Bearer abcdefgh12345678` });
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "triage", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: `print ${KEY}`, first: true });
  await idle(h, root.id, 1);
  const call = logged(s.log).find((l) => "options" in l) as { options: { env: Record<string, string>; disallowedTools?: unknown } };
  assert.equal(call.options.env.ANTHROPIC_API_KEY, KEY);
  assert.equal(call.options.env.CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST, "1", "an API key: the host owns the provider");
  const cost = await h.cost({ root: root.id });
  assert.equal(cost.unpriced, false, "an API key: priced");
  assert.equal((await h.models({ roles: { lead: MODEL } })).unpriced, undefined, "an API key: the models are priced");
  assert.ok(cost.totalUSD > 0, "the result's cost");
  const page = await h.messages({ id: root.id });
  assert.ok(!JSON.stringify(page).includes(KEY), "the key is masked in an answer");
  assert.ok(!s.out().includes(KEY), "the key is never logged");
  assert.match(s.out(), /request failed/, "Claude's stderr is logged (debug)");
  for (const secret of [OTHER, "abcdefgh12345678"]) assert.ok(!s.out().includes(secret), `Claude's stderr is masked: ${secret}`);
});

test("an interrupt ends a held turn interrupted; an unreadable policy runs no turn", async (t) => {
  const s = await service(t, { FAKE_SDK_HOLD: "1" });
  const h = httpHarness({ socket: s.socket });
  const root = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Hold.", first: true });
  assert.equal((await h.session({ id: root.id })).state, "busy");
  assert.deepEqual(await h.interrupt({ id: root.id }), { interrupted: true });
  await idle(h, root.id, 1);
  assert.equal((await h.session({ id: root.id })).outcome, "interrupted");

  const closed = await service(t, { CLAUDE_POLICY: "/nonexistent/managed-settings.json" });
  const c = httpHarness({ socket: closed.socket });
  const health = await c.health();
  assert.equal(health.ready, false);
  assert.match(health.problems.join(" "), /managed policy/);
  const r = await c.create({ role: "lead", directory: closed.directory, title: "t", model: MODEL });
  await assert.rejects(c.prompt({ id: r.id, text: "x", first: true }), /managed policy/);
  await assert.rejects(c.create({ role: "lead", directory: closed.directory, title: "t", model: "openai/gpt-x" }), /Anthropic/);
});

test("a sign-in: every model asked is unpriced; a run's override is the lead's builders' model, never the reviewer's", async (t) => {
  const s = await service(t);
  const h = httpHarness({ socket: s.socket });
  assert.deepEqual((await h.models({ roles: { lead: MODEL, builder: MODEL } })).unpriced, [MODEL]);
  const root = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL, subagents: "anthropic/claude-opus-5-5#high" });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  await idle(h, root.id, 1);
  const call = logged(s.log).find((l) => "options" in l) as { options: { agents: Record<string, { model: string }> } };
  assert.deepEqual([call.options.agents.builder?.model, call.options.agents.reviewer?.model], ["claude-opus-5-5", "claude-sonnet-5-5"],
    "the independent reviewer keeps its configured model");
});

test("the builder and the reviewer run on their roles' models (managed-models.json); a run's override is the builder's only", async (t) => {
  const dir = mkdtempSync("/tmp/abox-cc-m-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "managed-models.json"), JSON.stringify({ builder: "anthropic/claude-haiku-5-5#low", reviewer: "anthropic/claude-fable-5-2#max" }));
  const s = await service(t, { CLAUDE_PLUGINS: join(dir, "managed-plugins.json") });
  const h = httpHarness({ socket: s.socket });
  const plain = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL });
  await h.prompt({ id: plain.id, text: "Do it.", first: true });
  await idle(h, plain.id, 1);
  const over = await h.create({ role: "lead", directory: s.directory, title: "t", model: MODEL, subagents: "anthropic/claude-opus-5-5#high" });
  await h.prompt({ id: over.id, text: "Do it.", first: true });
  await idle(h, over.id, 1);
  const calls = logged(s.log).filter((l) => "options" in l) as Array<{ options: { agents: Record<string, { model: string; effort?: string }> } }>;
  const models = calls.map((c) => [c.options.agents.builder, c.options.agents.reviewer].map((a) => `${a?.model}#${a?.effort}`));
  // each subagent's effort too
  assert.deepEqual(models, [["claude-haiku-5-5#low", "claude-fable-5-2#max"], ["claude-opus-5-5#high", "claude-fable-5-2#max"]]);
  // the builder's session record names the model it ran on, not the lead's
  const childModel = async (root: string) => (await h.tree({ id: root })).sessions.find((x) => x.parent === root)?.model;
  assert.deepEqual([await childModel(plain.id), await childModel(over.id)], ["anthropic/claude-haiku-5-5#low", "anthropic/claude-opus-5-5#high"]);
});
