// The separation, both ways, for Claude Code: the person's session folder (session/, bound onto
// /etc/claude-code) holds none of the headless rules, and nothing the agents' runs read holds the session text: the
// render's other files (managed-settings.json, managed-plugins.json, managed-models.json), the plugins' files in the
// agents' home, and each role's system-prompt append with the lead's subagents (src/roles.ts). OpenCode's half is
// extensions/opencode/test/separation.test.ts.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { render } from "../src/render.ts";
import { ROLES, sessionSetup } from "../src/roles.ts";
import { SESSION_TEXT } from "../src/session.ts";

// the first lines that tell the two texts apart (the core's: runner/test/session-text.test.ts holds them to its files)
const SESSION_TEXT_LINE = "# abox: the person's session";
const HEADLESS_LINE = "# Global rules — abox headless agent";
const ROOT = join(import.meta.dirname, "..", "..", "..");
const paths = { agents_home: "/home/agents", node: "/opt/abox/node/current/bin/node",
  session_work: "/home/person/work", repo_env_dir: "/etc/abox/repo-env", proxy_env_file: "/etc/abox/proxy/env" };
const subs = { builder: { model: "claude-sonnet-4-5" }, reviewer: { model: "claude-sonnet-4-5" } };

test("separation: Claude Code's session folder and the agents' runs share no text", async () => {
  const r = await render({
    tree: ROOT, paths, repo_trees: ["/home/agents/workspace/o__r"],
    plugins: [{ name: "m", dir: "~/.m", hooks: { Stop: [{ run: "stop.js" }] }, mcp_servers: { mem: { run: "mcp.js" } } }],
    plugin_configs: [{ ext: "m", name: "m", target: "~/.m/config.json", content: "{}", trees: "paths" }],
  });
  assert.deepEqual(r.problems, []);
  const session = Object.keys(r.files).filter((f) => f.startsWith("session/"));
  const run = Object.keys(r.files).filter((f) => !f.startsWith("session/"));
  assert.ok(session.includes(SESSION_TEXT) && run.length >= 3 && Object.keys(r.home).length === 1);
  assert.equal(r.files[SESSION_TEXT], readFileSync(join(ROOT, "config", "session", "AGENTS.md"), "utf8"));
  for (const f of session) assert.ok(!(r.files[f] as string).includes(HEADLESS_LINE), `${f} holds the headless rules`);
  for (const f of run) assert.ok(!(r.files[f] as string).includes(SESSION_TEXT_LINE), `${f} holds the session text`);
  for (const [f, content] of Object.entries(r.home)) assert.ok(!content.includes(SESSION_TEXT_LINE), `~/${f} holds the session text`);
  for (const role of ROLES) {
    const setup = sessionSetup(ROOT, role, subs);
    assert.ok(setup.append.includes(HEADLESS_LINE), `${role}'s append holds the headless rules`);
    assert.ok(!setup.append.includes(SESSION_TEXT_LINE), `${role}'s append holds the session text`);
    for (const [name, a] of Object.entries(setup.agents ?? {})) {
      assert.ok(!a.prompt.includes(SESSION_TEXT_LINE), `${role}'s subagent ${name} holds the session text`);
    }
  }
});
