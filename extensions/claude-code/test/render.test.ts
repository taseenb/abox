// The claude-code extension's render (extensions/claude-code/src/render.ts) and its managed plugins
// (src/plugins.ts): the managed policy (this extension's config/managed-settings.json, the plugins' MCP tools allowed;
// its allowManagedHooksOnly and disableAllHooks kept), managed-plugins.json (each plugin the extensions give the harness:
// its hooks as the box's Node and its script, its MCP servers), each plugin's configuration in the agents' home; generic
// over any extension's block. A managed hook runs as an SDK callback: its input on stdin, its answer from stdout.
import assert from "node:assert/strict";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { hookCallback, readPlugins } from "../src/plugins.ts";
import { bare, MODELS_FILE, PLUGINS_FILE, POLICY_FILE, render } from "../src/render.ts";
import { PROJECT_MAP, PROJECT_TREES, RESOLVED, resolve } from "./project-banks.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const POLICY = JSON.parse(readFileSync(join(ROOT, "extensions", "claude-code", "config", POLICY_FILE), "utf8")) as Record<string, unknown>;
const paths = { agents_home: "/home/agents", node: "/opt/abox/node/current/bin/node",
  session_work: "/home/person/work", repo_env_dir: "/etc/abox/repo-env", proxy_env_file: "/etc/abox/proxy/env" };

test("with no plugin: the policy as shipped, no hook, no MCP server, nothing in the home", async () => {
  const r = await render({ tree: ROOT, paths, plugins: [], plugin_configs: [] });
  assert.deepEqual(r.problems, []);
  assert.deepEqual(JSON.parse(r.files[POLICY_FILE]!), POLICY);
  assert.deepEqual(JSON.parse(r.files[PLUGINS_FILE]!), { hooks: {}, mcpServers: {} });
  assert.deepEqual(r.home, {});
});

test("a plugin's hooks, MCP servers and configuration: the managed tier, never a repository's", async () => {
  const r = await render({
    tree: ROOT, paths, repo_trees: ["/home/agents/workspace/o__r"],
    plugins: [
      { name: "mem-cc", dir: "~/.mem/cc", ext: "mem",
        hooks: { UserPromptSubmit: [{ run: "dist/prompt.js", timeout: 30 }], Stop: [{ run: "dist/stop.js" }] },
        mcp_servers: { mem: { run: "dist/mcp.js", env: { MEM_HARNESS: "claude-code" } } } },
      { name: "other", dir: "", ext: "x", hooks: { Stop: [{ run: "never.js" }] } },
    ],
    plugin_configs: [{ ext: "mem", name: "mem-cc", target: "~/.mem/config.json", trees: "optInPaths",
      content: JSON.stringify({ apiUrl: "http://127.0.0.1:{{options.ports.api}}", optInPaths: [], harnesses: { "claude-code": { disabled: false } } }),
      options: { ports: { api: 8888 } } }],
  });
  assert.deepEqual(r.problems, []);
  const policy = JSON.parse(r.files[POLICY_FILE]!) as Record<string, any>;
  assert.equal(policy.allowManagedHooksOnly, true, "a repository's or the agents' own hooks still never run");
  assert.equal(policy.disableAllHooks, true);
  assert.equal(policy.hooks, undefined, "the SDK drops a managed policy's hooks: they are the service's callbacks");
  assert.deepEqual(policy.permissions.allow, [...(POLICY.permissions as { allow: string[] }).allow, "mcp__mem"]);
  assert.deepEqual(policy.permissions.deny, (POLICY.permissions as { deny: string[] }).deny);
  assert.deepEqual(JSON.parse(r.files[PLUGINS_FILE]!), {
    hooks: {
      Stop: [{ argv: [paths.node, "/home/agents/.mem/cc/dist/stop.js"] }],
      UserPromptSubmit: [{ argv: [paths.node, "/home/agents/.mem/cc/dist/prompt.js"], timeout: 30 }],
    },
    mcpServers: { mem: { type: "stdio", command: paths.node, args: ["/home/agents/.mem/cc/dist/mcp.js"], env: { MEM_HARNESS: "claude-code" } } },
  }, "a runtime not swapped in (no dir) is not wired");
  assert.deepEqual(Object.keys(r.home), [".mem/config.json"]);
  assert.deepEqual(JSON.parse(r.home[".mem/config.json"]!), {
    apiUrl: "http://127.0.0.1:8888", optInPaths: ["/home/agents/workspace/o__r"], harnesses: { "claude-code": { disabled: false } } });
});

test("an MCP server two plugins give, and a configuration's unknown option, are problems", async () => {
  const r = await render({ tree: ROOT, paths,
    plugins: [{ name: "a", dir: "~/.a/x", mcp_servers: { m: { run: "m.js" } } }, { name: "b", dir: "~/.b/x", mcp_servers: { m: { run: "m.js" } } }],
    plugin_configs: [{ ext: "a", name: "a", target: "~/.a/c.json", content: `{"u": "{{options.nope}}"}`, options: {} }] });
  assert.deepEqual(r.problems, ["plugin b: the MCP server m is another plugin's too", "extension a: plugin a: {{options.nope}} has no value"]);
});

// an extension's agents.mcp_servers, placed in ~/.ID/mcp/NAME/ by the apply, run by the box's Node
const extServer = { ext: "kb", name: "kb", command: [paths.node, "/home/agents/.kb/mcp/kb/server.ts"], env: { KB_PORT: "18200" } };

test("an extension's MCP server: in managed-plugins.json beside the plugins', its tools allowed", async () => {
  const r = await render({ tree: ROOT, paths, plugins: [{ name: "mem-cc", dir: "~/.mem/cc", mcp_servers: { mem: { run: "m.js" } } }],
    mcp_servers: [extServer, { ext: "kb", name: "kb-docs", command: [paths.node, "/home/agents/.kb/mcp/kb-docs/d.mjs"], env: null }] });
  assert.deepEqual(r.problems, []);
  assert.deepEqual(JSON.parse(r.files[PLUGINS_FILE]!).mcpServers, {
    mem: { type: "stdio", command: paths.node, args: ["/home/agents/.mem/cc/m.js"], env: {} },
    kb: { type: "stdio", command: paths.node, args: ["/home/agents/.kb/mcp/kb/server.ts"], env: { KB_PORT: "18200" } },
    "kb-docs": { type: "stdio", command: paths.node, args: ["/home/agents/.kb/mcp/kb-docs/d.mjs"], env: {} },
  });
  assert.deepEqual(JSON.parse(r.files[POLICY_FILE]!).permissions.allow,
    [...(POLICY.permissions as { allow: string[] }).allow, "mcp__mem", "mcp__kb", "mcp__kb-docs"]);
});

// abox's own server, in every request the apply sends: listed and its tools allowed (the lead's handoff;
// the subagents go without it: roles.test.ts)
test("abox's own MCP server: in managed-plugins.json, mcp__abox allowed", async () => {
  const abox = { ext: "abox", name: "abox", command: ["/usr/bin/env", "-u", "ANTHROPIC_API_KEY", paths.node, "/home/agents/.abox/mcp/abox/abox-mcp.ts"], env: {} };
  const r = await render({ tree: ROOT, paths, mcp_servers: [abox] });
  assert.deepEqual(r.problems, []);
  assert.deepEqual(JSON.parse(r.files[PLUGINS_FILE]!).mcpServers, {
    abox: { type: "stdio", command: "/usr/bin/env", args: ["-u", "ANTHROPIC_API_KEY", paths.node, "/home/agents/.abox/mcp/abox/abox-mcp.ts"], env: {} },
  });
  assert.ok(JSON.parse(r.files[POLICY_FILE]!).permissions.allow.includes("mcp__abox"));
});

test("an extension's MCP server named like a plugin's: a problem, the plugin's kept", async () => {
  const r = await render({ tree: ROOT, paths, plugins: [{ name: "kb-cc", dir: "~/.kb/cc", mcp_servers: { kb: { run: "m.js" } } }],
    mcp_servers: [extServer] });
  assert.deepEqual(r.problems, ["the MCP server kb of extension kb is a plugin's too"]);
  assert.deepEqual(JSON.parse(r.files[PLUGINS_FILE]!).mcpServers, { kb: { type: "stdio", command: paths.node, args: ["/home/agents/.kb/cc/m.js"], env: {} } });
  assert.equal(JSON.parse(r.files[POLICY_FILE]!).permissions.allow.filter((a: string) => a === "mcp__kb").length, 1);
});

test("no extension's MCP server: the files name none", async () => {
  const request = { tree: ROOT, paths, plugins: [{ name: "mem-cc", dir: "~/.mem/cc", mcp_servers: { mem: { run: "m.js" } } }] };
  const before = await render(request);
  const after = await render({ ...request, mcp_servers: [] });
  assert.deepEqual(after, before);
});

test("the managed plugins file: read at each turn; missing or broken, none", () => {
  const dir = mkdtempSync("/tmp/abox-cc-plugins-");
  try {
    const file = join(dir, PLUGINS_FILE);
    assert.deepEqual(readPlugins(file), { hooks: {}, mcpServers: {} });
    writeFileSync(file, "{");
    assert.deepEqual(readPlugins(file), { hooks: {}, mcpServers: {} });
    writeFileSync(file, JSON.stringify({ hooks: { Stop: [{ argv: ["/n", "s.js"] }, { argv: [] }, { argv: [1] }], Bad: "x" }, mcpServers: { m: { command: "/n" } } }));
    assert.deepEqual(readPlugins(file), { hooks: { Stop: [{ argv: ["/n", "s.js"] }] }, mcpServers: { m: { command: "/n" } } });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a managed hook: its input on stdin, its JSON or text answer, never the key; a failure changes nothing", async () => {
  const dir = mkdtempSync("/tmp/abox-cc-hook-");
  try {
    const script = join(dir, "hook.mjs");
    writeFileSync(script, [
      `let input = ""; process.stdin.on("data", (c) => (input += c)); process.stdin.on("end", () => {`,
      `  const ev = JSON.parse(input);`,
      `  if (ev.prompt === "json") console.log(JSON.stringify({ hookSpecificOutput: { hookEventName: ev.hook_event_name, additionalContext: "key:" + (process.env.ANTHROPIC_API_KEY ?? "none") + " cwd:" + process.cwd() } }));`,
      `  else if (ev.prompt === "fail") process.exit(1);`,
      `  else console.log("remembered " + ev.prompt);`,
      `});`].join("\n"));
    chmodSync(script, 0o644);
    const logs: Array<Record<string, unknown>> = [];
    const hook = hookCallback({ argv: [process.execPath, script], timeout: 10 }, dir, { PATH: process.env.PATH, ANTHROPIC_API_KEY: "sk-ant-secret" }, (e) => logs.push(e));
    const signal = new AbortController().signal;
    const ask = (prompt: string) => hook({ hook_event_name: "UserPromptSubmit", prompt } as never, undefined, { signal });
    const json = (await ask("json")) as { hookSpecificOutput: { additionalContext: string } };
    assert.match(json.hookSpecificOutput.additionalContext, /^key:none cwd:/);
    assert.ok(json.hookSpecificOutput.additionalContext.endsWith(dir.replace(/^\/tmp/, "")), "it runs in the session's folder");
    assert.deepEqual(await ask("x"), { hookSpecificOutput: { hookEventName: "UserPromptSubmit", additionalContext: "remembered x" } });
    assert.deepEqual(await ask("fail"), {});
    assert.equal(logs.length, 1);
    const missing = hookCallback({ argv: [join(dir, "nope")] }, dir, {}, (e) => logs.push(e));
    assert.deepEqual(await missing({ hook_event_name: "Stop" } as never, undefined, { signal }), {});
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// Memory's own block for claude-code (extensions/hindsight/extension.json) renders to the package's Claude Code
// hooks, its MCP server for claude-code and its configuration with the harness on and the survey off.
test("Memory's claude-code block: the package's Claude Code hooks, its MCP server, its configuration", async () => {
  const memory = JSON.parse(readFileSync(join(ROOT, "extensions", "hindsight", "extension.json"), "utf8")) as { harness: Record<string, { plugins: any[] }> };
  const [pl] = memory.harness["claude-code"]!.plugins;
  const r = await render({ tree: ROOT, paths, repo_trees: ["/home/agents/workspace/o__r"],
    plugins: [{ name: pl.name, dir: pl.dir, ext: "hindsight", hooks: pl.hooks, mcp_servers: pl.mcp_servers }],
    plugin_configs: [{ ext: "hindsight", name: pl.name, target: pl.config.target, trees: pl.config.trees, content: JSON.stringify(pl.config.content), options: { ports: { api: 8888, ui: 9999 } } }] });
  assert.deepEqual(r.problems, []);
  const dist = "/home/agents/.hindsight/claude-code/dist";
  assert.deepEqual(JSON.parse(r.files[PLUGINS_FILE]!), {
    hooks: {
      SessionStart: [{ argv: [paths.node, `${dist}/claude-sessionstart-hook.js`], timeout: 30 }],
      Stop: [{ argv: [paths.node, `${dist}/claude-stop-hook.js`], timeout: 60 }],
      UserPromptSubmit: [{ argv: [paths.node, `${dist}/claude-hook.js`], timeout: 30 }],
    },
    mcpServers: { hindsight: { type: "stdio", command: paths.node, args: [`${dist}/mcp-server.js`], env: { HINDSIGHT_MCP_HARNESS: "claude-code" } } },
  });
  assert.ok((JSON.parse(r.files[POLICY_FILE]!) as { permissions: { allow: string[] } }).permissions.allow.includes("mcp__hindsight"));
  const config = JSON.parse(r.home[".hindsight/coding-agent.json"]!) as Record<string, unknown>;
  assert.deepEqual([config.apiUrl, config.optInPaths, config.autoUpdate, config.codebaseSurvey, config.harnesses],
    ["http://127.0.0.1:8888", ["/home/agents/workspace/o__r"], false, false, { "claude-code": { disabled: false } }]);
});

test("an MCP tool the shipped policy already allows is listed once", async () => {
  const ext = mkdtempSync("/tmp/abox-cc-ext-");
  try {
    mkdirSync(join(ext, "config"));
    writeFileSync(join(ext, "config", POLICY_FILE), JSON.stringify({ permissions: { allow: ["Bash", "mcp__mem"] } }));
    const r = await render({ tree: ROOT, ext, paths, plugins: [{ name: "p", dir: "~/.p", mcp_servers: { mem: { run: "m.js" } } }] });
    assert.deepEqual(JSON.parse(r.files[POLICY_FILE]!).permissions.allow, ["Bash", "mcp__mem"]);
  } finally {
    rmSync(ext, { recursive: true, force: true });
  }
});

test("the builder's and reviewer's models: managed-models.json from the configuration, a role's own else the default", async () => {
  const config = JSON.stringify({ extensions: { "claude-code": { models: { default: "anthropic/claude-sonnet-5-5",
    roles: { lead: "anthropic/claude-opus-5-5", builder: "anthropic/claude-haiku-5-5#low" } } } } });
  const r = await render({ tree: ROOT, paths, config });
  assert.deepEqual(JSON.parse(r.files[MODELS_FILE]!), { builder: "anthropic/claude-haiku-5-5#low", reviewer: "anthropic/claude-sonnet-5-5" });
  const none = await render({ tree: ROOT, paths, config: "{}" });
  assert.deepEqual(JSON.parse(none.files[MODELS_FILE]!), {}, "no model configured: the subagents take the lead's");
});

// Memory's claude-code block maps the projects' folders (runner/test/project-banks.ts, the vector the other
// render reads too): each slot's root to the project's bank, each member's folder to its repository's, as the plugin
// resolves them; with no project the key is absent.
test("Memory's claude-code block: the projects' folders mapped to their banks", async () => {
  const memory = JSON.parse(readFileSync(join(ROOT, "extensions", "hindsight", "extension.json"), "utf8")) as { harness: Record<string, { plugins: any[] }> };
  const [pl] = memory.harness["claude-code"]!.plugins;
  const c = { ext: "hindsight", name: pl.name, target: pl.config.target, trees: pl.config.trees, folders: pl.config.folders,
    content: JSON.stringify(pl.config.content), options: { ports: { api: 8888, ui: 9999 } } };
  const r = await render({ tree: ROOT, paths, repo_trees: ["/home/agents/workspace/o__r"], project_trees: PROJECT_TREES, plugin_configs: [c] });
  assert.deepEqual(r.problems, []);
  const config = JSON.parse(r.home[".hindsight/coding-agent.json"]!) as { mapPathToBank: Record<string, string> };
  assert.deepEqual(config.mapPathToBank, PROJECT_MAP);
  for (const [dir, bank] of RESOLVED) assert.equal(resolve(config.mapPathToBank, dir), bank, dir);
  const none = await render({ tree: ROOT, paths, repo_trees: ["/home/agents/workspace/o__r"], plugin_configs: [c] });
  assert.equal("mapPathToBank" in JSON.parse(none.home[".hindsight/coding-agent.json"]!), false);
});

// Memory's real manifest block (config.trees, config.folders {key, name}), rendered with a repository and a project, is
// this file, byte for byte.
const MEMORY_CC_CONFIG = [
  "{",
  "  \"serverMode\": \"self-hosted\",",
  "  \"apiUrl\": \"http://127.0.0.1:8888\",",
  "  \"optInOnly\": true,",
  "  \"optInPaths\": [",
  "    \"/home/agents/workspace/o__r\"",
  "  ],",
  "  \"autoUpdate\": false,",
  "  \"sessionsApi\": false,",
  "  \"codebaseSurvey\": false,",
  "  \"harnesses\": {",
  "    \"claude-code\": {",
  "      \"disabled\": false",
  "    }",
  "  },",
  "  \"mapPathToBank\": {",
  "    \"/home/agents/workspace/project.demo@0\": \"coding-agent::project.demo\",",
  "    \"/home/agents/workspace/project.demo@0/web\": \"coding-agent::acme__web\",",
  "    \"/home/agents/workspace/project.demo@0/acme__scratch\": \"coding-agent::acme__scratch\",",
  "    \"/home/agents/workspace/project.demo@1\": \"coding-agent::project.demo\",",
  "    \"/home/agents/workspace/project.demo@1/web\": \"coding-agent::acme__web\",",
  "    \"/home/agents/workspace/project.demo@1/acme__scratch\": \"coding-agent::acme__scratch\",",
  "    \"/home/agents/workspace/project.demo@2\": \"coding-agent::project.demo\",",
  "    \"/home/agents/workspace/project.demo@2/web\": \"coding-agent::acme__web\",",
  "    \"/home/agents/workspace/project.demo@2/acme__scratch\": \"coding-agent::acme__scratch\",",
  "    \"/home/agents/workspace/project.demo@3\": \"coding-agent::project.demo\",",
  "    \"/home/agents/workspace/project.demo@3/web\": \"coding-agent::acme__web\",",
  "    \"/home/agents/workspace/project.demo@3/acme__scratch\": \"coding-agent::acme__scratch\"",
  "  }",
  "}",
].join("\n") + "\n";
test("Memory's claude-code block: the configuration file, byte for byte", async () => {
  const memory = JSON.parse(readFileSync(join(ROOT, "extensions", "hindsight", "extension.json"), "utf8")) as { harness: Record<string, { plugins: any[] }> };
  const [pl] = memory.harness["claude-code"]!.plugins;
  const c = { ext: "hindsight", name: pl.name, target: pl.config.target, trees: pl.config.trees, folders: pl.config.folders,
    content: JSON.stringify(pl.config.content), options: { ports: { api: 8888, ui: 9999 } } };
  const r = await render({ tree: ROOT, paths, repo_trees: ["/home/agents/workspace/o__r"], project_trees: PROJECT_TREES, plugin_configs: [c] });
  assert.deepEqual(r.problems, []);
  assert.equal(r.home[".hindsight/coding-agent.json"], MEMORY_CC_CONFIG);
});

// a plugin's MCP server and hooks start with the provider keys unset (env -u), as the core's
// agents.mcp_servers commands do; with no key they are the commands themselves.
test("a plugin's MCP server and hooks start without the provider keys", async () => {
  const r = await render({ tree: ROOT, paths, provider_keys: ["DEEPSEEK_API_KEY"],
    plugins: [{ name: "mem-cc", dir: "~/.mem/cc", hooks: { Stop: [{ run: "stop.js" }] }, mcp_servers: { mem: { run: "m.js" } } }] });
  const out = JSON.parse(r.files[PLUGINS_FILE]!);
  assert.deepEqual(out.mcpServers.mem, { type: "stdio", command: "/usr/bin/env", args: ["-u", "DEEPSEEK_API_KEY", paths.node, "/home/agents/.mem/cc/m.js"], env: {} });
  assert.deepEqual(out.hooks.Stop, [{ argv: ["/usr/bin/env", "-u", "DEEPSEEK_API_KEY", paths.node, "/home/agents/.mem/cc/stop.js"] }]);
  assert.deepEqual(bare([], ["n", "s"]), ["n", "s"]);
});
