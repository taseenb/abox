// Claude's reading of the core's roles (extensions/claude-code/src/roles.ts): a role's `tools` is `write` (every
// tool), `read` (no file-editing tool; the shell stays: the lead and the reviewer run the setup and test commands) or
// `none` (no tool at all: triage, as OpenCode's triage agent); any other value is refused.
import assert from "node:assert/strict";
import { join } from "node:path";
import { test } from "node:test";

import { ASK_PEOPLE_TOOL, EXPLORER_DENIED, HANDOFF_TOOL, parseRole, readRole, ROLES, sessionSetup, WRITE_TOOLS } from "../src/roles.ts";
import { type TurnDeps, turnOptions } from "../src/turn.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const SUBS = { builder: { model: "claude-b" }, reviewer: { model: "claude-r" } };
const role = (tools: string) => `---\nrole: x\ndescription: d\ntools: ${tools}\n---\nthe prompt\n`;

test("a role's tools are read, write or none; any other value, or none given, is refused", () => {
  for (const tools of ["read", "write", "none"] as const) assert.equal(parseRole(role(tools)).tools, tools);
  assert.throws(() => parseRole(role("maybe")), /tools must be read, write or none/);
  assert.throws(() => parseRole("---\nrole: x\ndescription: d\n---\nb\n"), /tools must be read, write or none/);
});

test("the shipped roles: triage has no tool, the lead and the reviewer no editing tool, the builder every tool", () => {
  assert.deepEqual(["triage", "lead", "reviewer", "builder"].map((r) => readRole(ROOT, r).tools), ["none", "read", "read", "write"]);
  const triage = sessionSetup(ROOT, "triage", SUBS);
  assert.deepEqual([triage.tools, triage.disallowed, triage.agents], ["none", [], undefined]);
  const lead = sessionSetup(ROOT, "lead", SUBS);
  assert.deepEqual([lead.tools, lead.disallowed], ["read", WRITE_TOOLS]);
  assert.ok(!WRITE_TOOLS.includes("Bash"), "a read role keeps the shell");
  assert.deepEqual(lead.agents?.reviewer?.disallowedTools, [...WRITE_TOOLS, HANDOFF_TOOL, ASK_PEOPLE_TOOL]);
  assert.equal(lead.agents?.reviewer?.tools, undefined, "the reviewer's tool set is not narrowed: it runs the tests");
  assert.deepEqual(lead.agents?.builder?.disallowedTools, [HANDOFF_TOOL, ASK_PEOPLE_TOOL]);
  assert.equal(lead.agents?.builder?.tools, undefined);
});

test("a turn of any role starts abox's own MCP servers only, never a repository's or the agents' files'; triage and the explorer none", () => {
  const deps: TurnDeps = {
    bin: "/n", tree: ROOT, env: {}, policy: () => ({}), repoEnv: { workspace: "/w", repoEnvDir: "/n", proxyEnvFile: "/n" },
    plugins: () => ({ hooks: {}, mcpServers: { mem: { command: "/n" } } }),
  };
  const got = Object.fromEntries(ROLES.map((name) => {
    const options = turnOptions(deps, { id: "s", role: name, directory: "/w", model: "anthropic/claude-opus-5-6", sdk: null }, new AbortController());
    return [name, [options.strictMcpConfig, Object.keys(options.mcpServers ?? {})]];
  }));
  assert.deepEqual(got, { triage: [true, []], lead: [true, ["mem"]], builder: [true, ["mem"]], reviewer: [true, ["mem"]], explorer: [true, []] });
});

// Claude's reviewer is a subagent in the lead's folder, a project's slot that is no repository: the core's
// role text, read at each session, keeps it there
test("the reviewer subagent's prompt is the core's role: it stays in its working folder and runs git in each repository", () => {
  const prompt = sessionSetup(ROOT, "lead", SUBS).agents?.reviewer?.prompt ?? "";
  assert.equal(prompt, readRole(ROOT, "reviewer").prompt);
  assert.match(prompt, /Your working folder is the work to review\./);
  assert.match(prompt, /run git in each\n\(`git -C api diff HEAD`\)\. Never read or review files outside your working\nfolder\./);
});

// abox's handoff is the lead's: the lead keeps it (its policy allows mcp__abox), each subagent goes without;
// the same for ask_people
test("the lead keeps abox's handoff and ask_people tools, and no subagent gets them", () => {
  assert.deepEqual([HANDOFF_TOOL, ASK_PEOPLE_TOOL], ["mcp__abox__handoff", "mcp__abox__ask_people"]);
  const lead = sessionSetup(ROOT, "lead", SUBS);
  for (const tool of [HANDOFF_TOOL, ASK_PEOPLE_TOOL]) {
    assert.ok(!lead.disallowed.includes(tool));
    for (const sub of ["builder", "reviewer"] as const) assert.ok(lead.agents?.[sub]?.disallowedTools?.includes(tool), sub);
  }
});

// the explorer answers a question and changes nothing: a read role that also goes without subagents, the
// web and both abox tools; it keeps the shell and the reads
test("the explorer: a read role with no editing tool, no subagent, no web and neither abox tool", () => {
  assert.ok(ROLES.includes("explorer"));
  assert.equal(readRole(ROOT, "explorer").tools, "read");
  const explorer = sessionSetup(ROOT, "explorer", SUBS);
  assert.equal(explorer.tools, "read");
  assert.equal(explorer.agents, undefined, "no subagents");
  assert.deepEqual(explorer.disallowed, EXPLORER_DENIED);
  for (const tool of [...WRITE_TOOLS, "Task", "Agent", "WebFetch", "WebSearch", HANDOFF_TOOL, ASK_PEOPLE_TOOL]) {
    assert.ok(explorer.disallowed.includes(tool), tool);
  }
  for (const tool of ["Bash", "Read", "Grep", "Glob"]) assert.ok(!explorer.disallowed.includes(tool), `${tool} stays`);
  const reviewer = sessionSetup(ROOT, "reviewer", SUBS);
  assert.deepEqual(reviewer.disallowed, WRITE_TOOLS, "the other read roles are unchanged");
  // no MCP server for the explorer (as triage), so no Memory retain or network tool from a question
  assert.deepEqual(["triage", "explorer", "lead", "reviewer", "builder"].map((r) => sessionSetup(ROOT, r, SUBS).mcp), [false, false, true, true, true]);
});
