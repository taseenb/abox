// The opencode extension renders the whole managed OpenCode configuration: for each case of
// cli/testdata/render, the request built from its input.json gives the recorded files byte for byte: the config
// folder's (opencode.jsonc, AGENTS.md, agents/, layer A's commands/ and plugins/, abox's plugin) and, under agents-home/,
// the plugins' configuration files. The root is a plain path, replaced by <ROOT> as the client's test does.
import assert from "node:assert/strict";
import { mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { test } from "node:test";

import { render } from "../main.ts";
import { CALL_BOUND_MS } from "../contracts/agent-harness@1/activity.ts";
import { renderAgent } from "../src/agents.ts";
import { stripJSONC } from "../src/json.ts";
import { MCP_TIMEOUT } from "../src/mcp.ts";
import type { McpServerRequest, RenderRequest } from "../src/render.ts";
import { PROJECT_MAP, PROJECT_TREES, PROJECTS, RESOLVED, resolve } from "./project-banks.ts";

// the core's request of a project (box.Config.ProjectTrees, the runner's units.ts membersOf and workspace-proto.ts SLOT_MAX), as this test
// builds it from the case's input: a copy, so the test reads the extension alone
const SLOT_MAX = 3;
type CaseRepo = { slug: string; enabled?: boolean };
function membersOf(repos: CaseRepo[], project: { repos: string[] }): Array<{ repo: CaseRepo; folder: string }> {
  const found = project.repos.map((slug) => repos.find((repo) => repo.slug.toLowerCase() === slug.toLowerCase())).filter((repo): repo is CaseRepo => repo !== undefined);
  const key = (slug: string) => slug.slice(slug.indexOf("/") + 1).toLowerCase();
  const count = new Map<string, number>();
  for (const repo of found) count.set(key(repo.slug), (count.get(key(repo.slug)) ?? 0) + 1);
  const long = (slug: string) => count.get(key(slug))! > 1 || key(slug) === "scratch";
  return found.map((repo) => ({ repo, folder: long(repo.slug) ? repo.slug.replace("/", "__") : repo.slug.slice(repo.slug.indexOf("/") + 1) }));
}

const REPO = join(import.meta.dirname, "..", "..", "..");
// a case holds its input and the files that differ from plain's
const CASES = join(REPO, "cli", "testdata", "render");
const R = "/abox-render-root";

interface Input {
  config: {
    extensions?: Record<string, Record<string, unknown>>; repos?: { slug: string; enabled?: boolean }[]; providers?: Record<string, { env?: string[] }>;
    projects?: { name: string; repos: string[] }[];
  };
  credentials?: string[];
  layer_a?: Record<string, string>;
  prompts?: Record<string, string>;
  plugins?: { ext: string; name: string; dir: string }[];
}

function walk(dir: string, out: Record<string, string> = {}, top = dir): Record<string, string> {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out, top);
    else out[relative(top, p)] = readFileSync(p, "utf8");
  }
  return out;
}

// defaults: an extension's options with their manifest defaults under the configured values (enough for the cases)
function defaults(schema: Record<string, { default?: unknown; properties?: Record<string, unknown> }>, given: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = { ...given };
  for (const [k, s] of Object.entries(schema)) {
    if (s.properties) out[k] = defaults(s.properties as never, (given[k] ?? {}) as Record<string, unknown>);
    else if (!(k in out) && s.default !== undefined) out[k] = s.default;
  }
  return out;
}

// adminTree: the deployed admin tree of a case's layer_a (its files by relative path), as the core sends it.
function adminTree(files: Record<string, string>): NonNullable<RenderRequest["admin"]> {
  const dirs = new Set<string>();
  for (const p of Object.keys(files)) for (let d = p; d.includes("/"); ) dirs.add((d = d.slice(0, d.lastIndexOf("/"))));
  return {
    root: `${R}/etc/abox/opencode-admin`, plugins: [],
    entries: [...[...dirs].map((path) => ({ path, kind: "dir" as const })), ...Object.entries(files).map(([path, content]) => ({ path, kind: "file" as const, content }))],
  };
}

// abox's own MCP server as the apply lists it (extmcp.go): the box's Node, its placed script, each sealed provider key
// unset (a case's credentials provider_ID: ID_API_KEY)
function aboxServer(home: string, credentials: string[]): McpServerRequest {
  const keys = credentials.filter((c) => c.startsWith("provider_")).map((c) => `${c.slice(9).toUpperCase()}_API_KEY`);
  const command = [`${R}/opt/abox/node/current/bin/node`, `${home}/.abox/mcp/abox/abox-mcp.ts`];
  return { ext: "abox", name: "abox", command: keys.length > 0 ? ["/usr/bin/env", ...keys.flatMap((k) => ["-u", k]), ...command] : command, env: {} };
}

function request(input: Input): RenderRequest {
  const home = `${R}/home/abox-agent`;
  const exts = input.config.extensions ?? {};
  const overrides: Record<string, string> = {};
  for (const [rel, body] of Object.entries(input.prompts ?? {})) {
    if (rel.startsWith("agent/")) overrides[rel.slice(6, -3)] = body;
  }
  const plugin_configs = (input.plugins ?? []).filter((p) => p.ext in exts).flatMap((p) => {
    const m = JSON.parse(readFileSync(join(REPO, "extensions", p.ext, "extension.json"), "utf8"));
    const decl = m.harness.opencode.plugins.find((x: { name: string }) => x.name === p.name);
    if (!decl?.config) return [];
    return [{ ext: p.ext, name: p.name, target: decl.config.target, trees: decl.config.trees, folders: decl.config.folders,
      content: JSON.stringify(decl.config.content), options: defaults(m.options ?? {}, exts[p.ext] ?? {}) }];
  });
  // the core's box.Config.ProjectTrees: each slot's root of a project whose members are all enabled, each member's folder
  const repos = input.config.repos ?? [];
  const project_trees = (input.config.projects ?? []).flatMap((project) => {
    const members = membersOf(repos, project);
    if (members.length === 0 || members.some((m) => m.repo.enabled === false)) return [];
    return Array.from({ length: SLOT_MAX + 1 }, (_, k) => `${home}/workspace/project.${project.name}@${k}`).flatMap((root) =>
      [{ path: root, name: `project.${project.name}` }, ...members.map((m) => ({ path: `${root}/${m.folder}`, name: m.repo.slug.replace("/", "__") }))]);
  });
  return {
    tree: REPO, config: JSON.stringify(input.config), overrides, admin: adminTree(input.layer_a ?? {}),
    paths: { config_dir: `${R}/etc/abox/opencode`, admin_dir: `${R}/etc/abox/opencode-admin`, skills_dir: `${home}/.agents/skills`,
      agents_home: home, workspace: `${home}/workspace`, repo_env_dir: `${R}/etc/abox/repo-env`, proxy_env_file: `${R}/etc/abox/proxy/env`,
      provider_env_file: `${R}/etc/abox/provider-env`, session_work: `${R}/home/abox-dev/work` },
    plugins: (input.plugins ?? []).map((p) => ({ name: p.name, dir: p.dir })),
    plugin_configs,
    repo_trees: (input.config.repos ?? []).filter((r) => r.enabled !== false).map((r) => `${home}/workspace/${r.slug.replace("/", "__")}`),
    ...(project_trees.length > 0 ? { project_trees } : {}),
    mcp_servers: [aboxServer(home, input.credentials ?? [])],
  };
}

for (const name of readdirSync(CASES).sort()) {
  test(`render: case ${name} gives the recorded bytes`, async () => {
    const want = walk(join(CASES, name), walk(join(CASES, "plain")));
    const input = JSON.parse(want["input.json"] as string) as Input;
    delete want["input.json"];
    const out = await render(request(input));
    assert.deepEqual(out.problems, []);
    // what the servers read at start, their unit's restart inputs (the agents and AGENTS.md are read per session; the
    // ask's server reads its whole folder at start)
    assert.deepEqual(out.restart, ["ask", "commands", "opencode.jsonc", "plugins"]);
    const got: Record<string, string> = {};
    for (const [rel, c] of Object.entries(out.files)) got[rel] = c.replaceAll(R, "<ROOT>");
    for (const [rel, c] of Object.entries(out.home)) got[`agents-home/${rel}`] = c.replaceAll(R, "<ROOT>");
    // ABOX_GOLDEN_UPDATE=1 writes the render into the case (read the diff: it must be what the change means)
    if (process.env.ABOX_GOLDEN_UPDATE === "1") {
      const plain = name === "plain" ? {} : walk(join(CASES, "plain"));
      for (const [rel, c] of Object.entries(got)) {
        rmSync(join(CASES, name, rel), { force: true });
        if (plain[rel] === c) continue;
        mkdirSync(dirname(join(CASES, name, rel)), { recursive: true });
        writeFileSync(join(CASES, name, rel), c);
      }
      return;
    }
    assert.deepEqual(Object.keys(got).sort(), Object.keys(want).sort());
    for (const rel of Object.keys(want)) assert.equal(got[rel], want[rel], rel);
  });
}

// A plugin configuration: each string's {{options.NAME}} filled from the extension's options (a number as its text),
// the enabled repositories' trees under its repos key (none: an empty list), the source's numbers as written.
test("render: a plugin's configuration is its source filled", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const content = '{"apiUrl": "http://127.0.0.1:{{options.port}}", "autoUpdate": false, "optInPaths": ["old"], "n": 1.50}';
  const one = await render({ ...request(input), repo_trees: ["/home/a/workspace/o__r"],
    plugin_configs: [{ ext: "x", name: "p", target: "~/.x/c.json", content, trees: "optInPaths", options: { port: 18123 } }] });
  assert.equal(one.home[".x/c.json"], '{\n  "apiUrl": "http://127.0.0.1:18123",\n  "autoUpdate": false,\n  "optInPaths": [\n    "/home/a/workspace/o__r"\n  ],\n  "n": 1.50\n}\n');
  const none = await render({ ...request(input), repo_trees: [],
    plugin_configs: [{ ext: "x", name: "p", target: "~/.x/c.json", content: '{"a": "x"}', trees: "repos" }] });
  assert.equal(none.home[".x/c.json"], '{\n  "a": "x",\n  "repos": []\n}\n');
  const list = await render({ ...request(input), plugin_configs: [{ ext: "x", name: "p", target: "~/.x/c.json", content: "[]" }] });
  assert.deepEqual(list.home, {});
  assert.match(list.problems[0] ?? "", /not a JSON object/);
});

// the projects' folders under the projects key, each slot's root to the project's bank and each member's
// folder to its repository's (runner/test/project-banks.ts, the vector the other render reads too); Memory's plugin
// resolves the rendered map as intended; no project, no key.
test("render: a plugin's configuration maps the projects' folders to their banks", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const c = { ext: "x", name: "p", target: "~/.x/c.json", content: '{"optInPaths": []}', trees: "optInPaths", folders: PROJECTS };
  const out = await render({ ...request(input), repo_trees: ["/w/o__r"], project_trees: PROJECT_TREES, plugin_configs: [c] });
  assert.deepEqual(out.problems, []);
  const doc = JSON.parse(out.home[".x/c.json"]!) as { optInPaths: string[]; mapPathToBank: Record<string, string> };
  assert.deepEqual(doc.optInPaths, ["/w/o__r"]);
  assert.deepEqual(doc.mapPathToBank, PROJECT_MAP);
  assert.equal(Object.keys(doc.mapPathToBank).length, 12);
  for (const [dir, bank] of RESOLVED) assert.equal(resolve(doc.mapPathToBank, dir), bank, dir);
  const none = await render({ ...request(input), repo_trees: ["/w/o__r"], plugin_configs: [c] });
  assert.equal(none.home[".x/c.json"], '{\n  "optInPaths": [\n    "/w/o__r"\n  ]\n}\n');
});

test("render: a layer A opencode.jsonc that is not JSONC is a problem, not a file", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const out = await render({ ...request(input), admin: adminTree({ "opencode.jsonc": "{ nope" }) });
  assert.equal(out.files["opencode.jsonc"], undefined);
  assert.match(out.problems[0] ?? "", /opencode-admin\/opencode\.jsonc: not valid JSONC/);
});

test("render: a plugin config placeholder without a value is a problem", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const out = await render({ ...request(input), plugin_configs: [{ ext: "x", name: "p", target: "~/.x/c.json", content: '{"a":"{{options.nope}}"}' }] });
  assert.deepEqual(out.home, {});
  assert.match(out.problems[0] ?? "", /extension x: plugin p: \{\{options\.nope\}\} has no value/);
});

// the extensions' agents.mcp_servers in opencode.jsonc's mcp.servers (layer A's shape, layera.ts),
// merged with layer A's by name (the admin's kept on a clash, a problem); never in the person's session.
// Every agents' document bounds MCP (mcp.timeout, a call at agent-harness@1's bound); layer A's own timeout replaces it.
const NODE = "/opt/abox/node/current/bin/node";
const kb = { ext: "kb", name: "kb", command: [NODE, "/home/agents/.kb/mcp/kb/server.ts"], env: { KB_PORT: "18200" } };
const servers = (text: string) => JSON.parse(stripJSONC(text)).mcp;

test("render: an extension's MCP server alone: a local server in opencode.jsonc, none in the session", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const out = await render({ ...request(input), mcp_servers: [{ ext: "kb", name: "kb-docs", command: [NODE, "/home/agents/.kb/mcp/kb-docs/d.mjs"], env: null }, kb] });
  assert.deepEqual(out.problems, []);
  assert.deepEqual(servers(out.files["opencode.jsonc"]!), { servers: {
    kb: { type: "local", command: [NODE, "/home/agents/.kb/mcp/kb/server.ts"], environment: { KB_PORT: "18200" } },
    "kb-docs": { type: "local", command: [NODE, "/home/agents/.kb/mcp/kb-docs/d.mjs"] } }, timeout: MCP_TIMEOUT });
  const before = await render(request(input));
  assert.equal(out.files["session/opencode.jsonc"], before.files["session/opencode.jsonc"], "the session is as without a server");
});

// abox's own server, in every request the apply sends: listed for the agents; its handoff is the lead's
// (agents/lead.md allows abox_handoff, builder.md and reviewer.md deny it; triage and the ask deny every tool); and
// abox_ask_people the same
test("render: abox's own MCP server: in mcp.servers, its handoff and ask_people the lead's alone", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const abox = { ext: "abox", name: "abox", command: [NODE, "/home/agents/.abox/mcp/abox/abox-mcp.ts"], env: {} };
  const out = await render({ ...request(input), mcp_servers: [abox] });
  assert.deepEqual(out.problems, []);
  assert.deepEqual(servers(out.files["opencode.jsonc"]!).servers, { abox: { type: "local", command: [NODE, "/home/agents/.abox/mcp/abox/abox-mcp.ts"] } });
  for (const tool of ["abox_handoff", "abox_ask_people"]) {
    const rule = (effect: string) => `  - action: ${tool}\n    resource: "*"\n    effect: ${effect}\n`;
    assert.ok(out.files["agents/lead.md"]!.includes(rule("allow")), `the lead: ${tool}`);
    for (const sub of ["builder", "reviewer"]) {
      const text = out.files[`agents/${sub}.md`]!;
      assert.ok(text.includes(rule("deny")) && !text.includes(rule("allow")), `${sub}: ${tool}`);
    }
    for (const agent of ["triage", "ask"]) assert.ok(!out.files[`agents/${agent}.md`]!.includes(tool), `${agent}: ${tool}`);
  }
});

// the explorer, a primary agent of the reviewer's rules without `todo`: reads, searches and the shell;
// no edit, no subagent, no web, neither abox tool, and the push, `gh`, `sudo` and `env` commands denied
test("render: the explorer's agent reads, searches and runs commands, and is denied the rest", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const out = await render(request(input));
  const text = out.files["agents/explorer.md"]!;
  const rule = (action: string, effect: string, resource = "*") => `  - action: ${action}\n    resource: "${resource}"\n    effect: ${effect}\n`;
  assert.match(text, /^---\ndescription: Answers questions about the repository, read-only\nmode: primary\n/);
  assert.ok(text.startsWith(`---\ndescription: Answers questions about the repository, read-only\nmode: primary\npermissions:\n${rule('"*"', "deny")}`));
  for (const action of ["read", "glob", "grep", "list", "shell"]) assert.ok(text.includes(rule(action, "allow")), action);
  for (const action of ["task", "webfetch", "websearch", "abox_handoff", "abox_ask_people"]) assert.ok(text.includes(rule(action, "deny")), action);
  for (const action of ["todo", "edit", "write", "task", "webfetch", "websearch", "abox_handoff", "abox_ask_people"]) {
    assert.ok(!text.includes(rule(action, "allow")), action);
  }
  for (const cmd of ["git push*", "gh *", "sudo *", "env", "printenv"]) assert.ok(text.includes(rule("shell", "deny", cmd)), cmd);
  assert.match(text, /You are the explorer\./);
});

test("render: layer A's MCP servers alone: as written", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "layer-a", "input.json"), "utf8")) as Input;
  const out = await render({ ...request(input), mcp_servers: [] });
  assert.deepEqual(servers(out.files["opencode.jsonc"]!), { servers: { files: { type: "local", command: ["npx", "files-mcp"] } }, timeout: MCP_TIMEOUT });
});

test("render: every agents' document bounds MCP, a call at the harness's bound; the person's session has no bound", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const out = await render({ ...request(input), mcp_servers: [] });
  assert.deepEqual(servers(out.files["opencode.jsonc"]!), { timeout: { startup: 60_000, catalog: 60_000, execution: CALL_BOUND_MS } });
  assert.equal(CALL_BOUND_MS, 600_000);
  assert.equal(servers(out.files["session/opencode.jsonc"]!), undefined);
});

test("render: an extension's and layer A's MCP servers: both kept, layer A's timeout too; the session has layer A's", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const admin = adminTree({ "opencode.jsonc": '{"mcp": {"timeout": 9000, "servers": {"files": {"type": "local", "command": ["npx", "files-mcp"]}}}}' });
  const out = await render({ ...request(input), admin, mcp_servers: [kb] });
  assert.deepEqual(out.problems, []);
  assert.deepEqual(servers(out.files["opencode.jsonc"]!), { timeout: 9000, servers: {
    kb: { type: "local", command: [NODE, "/home/agents/.kb/mcp/kb/server.ts"], environment: { KB_PORT: "18200" } },
    files: { type: "local", command: ["npx", "files-mcp"] } } });
  const alone = await render({ ...request(input), admin });
  assert.equal(out.files["session/opencode.jsonc"], alone.files["session/opencode.jsonc"]);
  assert.deepEqual(servers(out.files["session/opencode.jsonc"]!), { timeout: 9000, servers: { files: { type: "local", command: ["npx", "files-mcp"] } } });
});

// the ask's server folder (ask/): the agents' document without what would reach the model beside the
// ask's own prompt (the instructions, the skills, the plugins, MCP, the agents and the references), the ask agent's
// file alone, and a restart input. Layer A's other settings (its LSP, its formatters, its commands) are kept.
test("render: the ask's folder is the agents' document bare, with the ask agent alone", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "layer-a", "input.json"), "utf8")) as Input;
  const admin = adminTree({ "opencode.jsonc": '{"instructions": ["https://rules.example/a.md"], "references": {"docs": "/srv/docs"}, ' +
    '"mcp": {"servers": {"files": {"type": "local", "command": ["npx", "files-mcp"]}}}, "lsp": false}' });
  const out = await render({ ...request(input), admin, mcp_servers: [kb], plugins: [{ name: "memory", dir: "~/.memory/plugin" }] });
  assert.deepEqual(out.problems, []);
  const agents = JSON.parse(stripJSONC(out.files["opencode.jsonc"]!)) as Record<string, unknown>;
  for (const key of ["instructions", "skills", "plugins", "mcp", "agents", "references"]) assert.ok(key in agents, `the agents' document has ${key}`);
  const ask = JSON.parse(stripJSONC(out.files["ask/opencode.jsonc"]!)) as Record<string, unknown>;
  const kept = Object.keys(agents).filter((k) => !["instructions", "skills", "plugins", "mcp", "agents", "references"].includes(k));
  assert.deepEqual(Object.keys(ask), kept, "the rest in the agents' order");
  for (const key of kept) assert.deepEqual(ask[key], agents[key], key);
  assert.equal(ask.lsp, false, "layer A's other settings are kept");
  assert.match(out.files["ask/opencode.jsonc"]!, /^\/\/ abox managed OpenCode configuration of the ask's server/);
  assert.equal(out.files["ask/agents/ask.md"], out.files["agents/ask.md"]);
  assert.deepEqual(Object.keys(out.files).filter((f) => f.startsWith("ask/")).sort(), ["ask/agents/ask.md", "ask/opencode.jsonc"]);
  assert.ok(out.restart?.includes("ask"), "a change of the ask's folder restarts the service");
});

test("render: an MCP server both an extension and layer A name: the admin's kept, a problem", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const admin = adminTree({ "opencode.jsonc": '{"mcp": {"servers": {"kb": {"type": "remote", "url": "https://kb.example"}}}}' });
  const out = await render({ ...request(input), admin, mcp_servers: [kb] });
  assert.deepEqual(out.problems, [`${R}/etc/abox/opencode-admin/opencode.jsonc: the MCP server kb is both yours and extension kb's, so ` +
    "the harness's configuration is not written until one is renamed. Rename yours, then run sudo abox config sync"]);
  assert.deepEqual(servers(out.files["opencode.jsonc"]!), { servers: { kb: { type: "remote", url: "https://kb.example" } }, timeout: MCP_TIMEOUT });
});

test("renderAgent: an override's body replaces the role's prompt under the same front matter", () => {
  const role = "---\nrole: lead\ndescription: Leads\ntools: read\n---\nthe prompt\n";
  const front = "---\nmode: primary\n---\n";
  assert.equal(renderAgent(role, front), "---\ndescription: Leads\nmode: primary\n---\nthe prompt\n");
  assert.equal(renderAgent(role, front, "mine\n"), "---\ndescription: Leads\nmode: primary\n---\nmine\n");
});

test("renderAgent: a role without description or with tools other than none|read|write is refused", () => {
  assert.throws(() => renderAgent("---\nrole: x\ntools: read\n---\nb\n", "---\n---\n"), /description/);
  assert.throws(() => renderAgent("---\nrole: x\ndescription: d\ntools: all\n---\nb\n", "---\n---\n"), /tools/);
  assert.throws(() => renderAgent("no front matter\n", "---\n---\n"), /front matter/);
});

// Memory's real manifest block (config.trees, config.folders {key, name}), rendered with a repository and a project, is
// this file, byte for byte.
const MEMORY_OC_CONFIG = [
  "{",
  "  \"serverMode\": \"self-hosted\",",
  "  \"apiUrl\": \"http://127.0.0.1:8888\",",
  "  \"optInOnly\": true,",
  "  \"optInPaths\": [",
  "    \"/w/o__r\"",
  "  ],",
  "  \"autoUpdate\": false,",
  "  \"sessionsApi\": false,",
  "  \"harnesses\": {",
  "    \"opencode\": {",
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
test("render: Memory's opencode block writes its configuration file, byte for byte", async () => {
  const input = JSON.parse(readFileSync(join(CASES, "plain", "input.json"), "utf8")) as Input;
  const m = JSON.parse(readFileSync(join(REPO, "extensions", "hindsight", "extension.json"), "utf8"));
  const decl = m.harness.opencode.plugins[0];
  const c = { ext: "hindsight", name: decl.name, target: decl.config.target, trees: decl.config.trees, folders: decl.config.folders,
    content: JSON.stringify(decl.config.content), options: defaults(m.options ?? {}, {}) };
  const out = await render({ ...request(input), repo_trees: ["/w/o__r"], project_trees: PROJECT_TREES, plugin_configs: [c] });
  assert.deepEqual(out.problems, []);
  assert.equal(out.home[decl.config.target.replace(/^~\//, "")], MEMORY_OC_CONFIG);
});
