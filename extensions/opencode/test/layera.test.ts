// Layer A's validator in the opencode extension: `render` with the admin tree in its request
// (`admin: { root, entries, plugins? }`) checks it and reports through `problems`: the file (and the line where there is
// one), never a matched value.
import assert from "node:assert/strict";
import { join } from "node:path";
import { test } from "node:test";

import { render } from "../main.ts";
import type { AdminEntry, RenderRequest } from "../src/render.ts";

const REPO = join(import.meta.dirname, "..", "..", "..");
const R = "/abox-layera-root";
const LIMIT = 256 << 10;

// tree: a path ending in / is a directory, "path=content" a file, "@path" a link (as the Go table's tree)
function tree(...specs: string[]): AdminEntry[] {
  return specs.map((s) => {
    if (s.startsWith("@")) return { path: s.slice(1), kind: "other" };
    if (s.endsWith("/")) return { path: s.slice(0, -1), kind: "dir" };
    const at = s.indexOf("=");
    return { path: s.slice(0, at), kind: "file", content: s.slice(at + 1) };
  });
}

function request(root: string, entries: AdminEntry[], plugins?: { name: string; ext: string }[], deployed?: Record<string, string>): RenderRequest {
  return {
    tree: REPO, config: "{}", admin: { root, entries, plugins, deployed },
    paths: { config_dir: `${R}/etc/abox/opencode`, admin_dir: `${R}/etc/abox/opencode-admin`, skills_dir: `${R}/skills`,
      agents_home: `${R}/home`, workspace: `${R}/home/workspace`, repo_env_dir: `${R}/etc/abox/repo-env`, proxy_env_file: `${R}/etc/abox/proxy/env`,
      provider_env_file: `${R}/etc/abox/provider-env`, session_work: `${R}/home/person/work` },
  };
}

async function problems(root: string, entries: AdminEntry[], plugins?: { name: string; ext: string }[]): Promise<string[]> {
  return (await render(request(root, entries, plugins))).problems;
}

const skillMD = "---\nname: review-checklist\ndescription: what to check in a review\n---\n# Review\n";
const agentMD = "---\ndescription: writes the docs\nmode: subagent\n---\nYou write docs.\n";
const commandMD = "---\ndescription: deploy the preview\n---\nDeploy $ARGUMENTS\n";

const validTree = () => tree("agents/", "agents/docs-writer.md=" + agentMD, "commands/", "commands/deploy.md=" + commandMD,
  "plugins/", "plugins/notify.js=export default { id: \"notify\", setup: async () => ({}) }\n",
  `opencode.jsonc={
  // the admin's settings
  "mcp": {"servers": {"files": {"type": "local", "command": ["npx", "files-mcp"], "environment": {"MODE": "ro"}},
                      "docs": {"type": "remote", "url": "https://docs.example.com/mcp", "disabled": true}}},
  "instructions": ["agents/docs-writer.md", "https://example.com/style.md"],
  "formatter": {},
}`);

const key = "s" + "k-abcdefghij0123456789";
const table: [string, string[], string][] = [
  ["outside the layout", ["notes.txt=hi"], "R/notes.txt: not part of the layout"],
  ["an unknown directory", ["modes/"], "R/modes: not part of the layout"],
  ["a link", ["@agents/x.md"], "R/agents/x.md: only plain files and directories"],
  ["a bad name", ["agents/Docs_Writer.md=" + agentMD], `R/agents/Docs_Writer.md: "Docs_Writer" is not a agent name`],
  ["abox's agent", ["agents/lead.md=" + agentMD], "R/agents/lead.md: the agent name lead is reserved by abox or OpenCode"],
  ["OpenCode's agent", ["agents/build.md=" + agentMD], "R/agents/build.md: the agent name build is reserved by abox or OpenCode"],
  ["abox's plugin", ["plugins/abox-repo-env.js=x"], "R/plugins/abox-repo-env.js: the plugin name abox-repo-env is reserved"],
  ["package.json", ["plugins/package.json={}"], "R/plugins/package.json: not part of the layout"],
  ["no front matter", ["agents/a.md=You write docs.\n"], "R/agents/a.md: line 1: front matter must open with ---"],
  ["front matter not closed", ["commands/c.md=---\ndescription: x\n"], "R/commands/c.md: line 1: front matter is not closed"],
  ["permissions", ["agents/a.md=---\ndescription: x\npermissions:\n  - action: bash\n---\n"], "R/agents/a.md: line 3: permissions is refused"],
  ["tools", ["agents/a.md=---\ndescription: x\ntools:\n  bash: true\n---\n"], "R/agents/a.md: line 3: tools is refused"],
  ["request", ["agents/a.md=---\nrequest: {}\n---\n"], "R/agents/a.md: line 2: request is refused"],
  ["allowed-tools", ["agents/a.md=---\ndescription: d\nallowed-tools: Bash\n---\n"], "R/agents/a.md: line 3: allowed-tools is refused"],
  ["a skill", ["skills/", "skills/s/SKILL.md=" + skillMD], "R/skills: skills are in the box's skills store, not in OpenCode's files: abox skills add R/skills"],
  ["an unknown agent key", ["agents/a.md=---\ndescription: x\ntemperature: 0.2\n---\n"], "R/agents/a.md: line 3: temperature is not an OpenCode 2.2 setting here"],
  ["a quoted key", ["agents/a.md=---\ndescription: x\n\"permission\": {bash: allow}\n---\n"], "R/agents/a.md: line 3: not a plain key: value line"],
  ["a space before the colon", ["agents/a.md=---\ndescription: x\npermission : {bash: allow}\n---\n"], "R/agents/a.md: line 3: not a plain key: value line"],
  ["an indented block", ["agents/a.md=---\n  description: x\n  permission: {bash: allow}\n---\n"], "R/agents/a.md: line 2: front matter must start with a key"],
  ["a flow mapping", ["agents/a.md=---\n{description: x, tools: {bash: true}}\n---\n"], "R/agents/a.md: line 2: not a plain key: value line"],
  ["a merge key", ["agents/a.md=---\ndescription: x\n<<: *base\n---\n"], "R/agents/a.md: line 3: not a plain key: value line"],
  ["a secret", ["agents/a.md=---\ndescription: x\n---\nuse " + key + "\n"], "R/agents/a.md: line 4: looks like a credential"],
  ["too large", ["agents/a.md=" + agentMD + "x".repeat(LIMIT)], "R/agents/a.md: larger than 256 KiB"],
  ["a top-level setting", [`opencode.jsonc={"model": "x"}`], "R/opencode.jsonc: model is not allowed here"],
  ["the singular command", [`opencode.jsonc={"command": {}}`], "R/opencode.jsonc: command is OpenCode's deprecated spelling"],
  ["not JSONC", [`opencode.jsonc={ nope`], "R/opencode.jsonc: not valid JSONC"],
  ["MCP headers", [`opencode.jsonc={"mcp": {"servers": {"s": {"type": "remote", "url": "https://x", "headers": {}}}}}`], "R/opencode.jsonc: mcp.servers.s.headers is refused: it would hold the server's token, and no file here may"],
  ["MCP oauth", [`opencode.jsonc={"mcp": {"servers": {"s": {"type": "remote", "url": "https://x", "oauth": {}}}}}`], "mcp.servers.s.oauth is refused"],
  ["MCP pool", [`opencode.jsonc={"mcp": {"servers": {"s": {"type": "local", "command": ["x"], "pool": 2}}}}`], "mcp.servers.s.pool is not allowed"],
  ["MCP enabled", [`opencode.jsonc={"mcp": {"servers": {"s": {"type": "local", "command": ["x"], "enabled": true}}}}`], "mcp.servers.s.enabled is not allowed"],
  ["MCP local without a command", [`opencode.jsonc={"mcp": {"servers": {"s": {"type": "local"}}}}`], "mcp.servers.s.command must be a list"],
  ["MCP of no type", [`opencode.jsonc={"mcp": {"servers": {"s": {"url": "https://x"}}}}`], "mcp.servers.s.type must be local or remote"],
  ["a command twice", ["commands/deploy.md=" + commandMD, `opencode.jsonc={"commands": {"deploy": {"template": "x"}}}`], "commands.deploy: also commands/deploy.md"],
  ["an instruction outside", [`opencode.jsonc={"instructions": ["../etc/passwd"]}`], "instructions[0]: must be a path inside ~/.abox/opencode"],
  ["an absolute instruction", [`opencode.jsonc={"instructions": ["/etc/passwd"]}`], "instructions[0]: must be"],
  ["a missing instruction", [`opencode.jsonc={"instructions": ["notes.md"]}`], "instructions[0]: must be"],
  ["an http instruction", [`opencode.jsonc={"instructions": ["http://example.com/x"]}`], "instructions[0]: must be"],
];

test("layer A: a valid tree and an empty one have no problems", async () => {
  assert.deepEqual(await problems("~/.abox/opencode", validTree()), []);
  assert.deepEqual(await problems("x", []), []);
});

for (const [name, specs, want] of table) {
  test(`layer A refuses ${name}, naming the file, never the value`, async () => {
    const got = (await problems("R", tree(...specs))).join("\n");
    assert.ok(got.includes(want), `${name}: ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    assert.ok(!got.includes(key), `${name}: a refusal quotes the secret`);
  });
}

test("layer A: an extension's plugin name is taken", async () => {
  assert.deepEqual(await problems("R", tree("plugins/hs.js=x"), [{ name: "hs", ext: "hindsight" }]),
    ["R/plugins/hs.js: the plugin name hs is reserved by abox or OpenCode. Choose another name"]);
});

// with the tree, render answers what only OpenCode knows of it: abox's own pieces and the extensions'
// plugins for the listing, the admin's MCP servers and commands of opencode.jsonc with their state, the reserved names,
// the skill hint.
test("render with the admin tree answers its rows, reserved names and hints", async () => {
  const mcp = (url: string) => `{"mcp": {"servers": {"docs": {"type": "remote", "url": "${url}"}, "old": {"type": "remote", "url": "https://o"}}}, "commands": {"ship": {"template": "x"}}}`;
  const out = await render(request("R", tree(`opencode.jsonc=${mcp("https://a")}`.replace(', "old": {"type": "remote", "url": "https://o"}', "")),
    [{ name: "hs", ext: "hindsight" }], { "opencode.jsonc": mcp("https://b") }));
  const a = out.admin;
  assert.ok(a);
  assert.deepEqual(a.rows.filter((r) => r.origin !== "abox"), [
    { kind: "plugin", name: "hs", origin: "hindsight" },
    { kind: "mcp", name: "docs", origin: "you", state: "not applied (changed)" },
    { kind: "command", name: "ship", origin: "you", state: "applied" },
    { kind: "mcp", name: "old", origin: "you", state: "not applied (removed)" },
  ]);
  assert.ok(a.rows.some((r) => r.kind === "agent" && r.name === "lead" && r.origin === "abox"));
  assert.ok(a.rows.some((r) => r.kind === "plugin" && r.name === "abox-repo-env" && r.origin === "abox"));
  assert.ok(a.reserved.agent?.includes("build") && a.reserved.plugin?.includes("hs"));
  assert.match(a.hints.skill ?? "", /skills store/);
});

test("render without the admin tree checks nothing", async () => {
  const out = await render({ tree: REPO, config: "{}",
    paths: { config_dir: `${R}/c`, admin_dir: `${R}/l`, skills_dir: `${R}/s`, agents_home: `${R}/h`, workspace: `${R}/w`, repo_env_dir: `${R}/r`, proxy_env_file: `${R}/p`, provider_env_file: `${R}/pe`, session_work: `${R}/home/person/work` } });
  assert.deepEqual(out.problems, []);
  assert.equal(out.admin, undefined);
});
