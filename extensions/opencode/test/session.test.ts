// The opencode extension's session folder: the render writes session/ into the config folder, the person's
// server's whole configuration folder (OPENCODE_CONFIG_DIR). It holds the core's session text as AGENTS.md (OpenCode
// reads it by name), an opencode.jsonc with OpenCode's `build` as the default agent, the asks before a push or a
// remote's change, the credential denials and abox's run agents disabled, layer A's own pieces and abox's
// repo-env plugin. Every render case's session folder (cli/testdata/render, pinned to the render byte for byte) is read.
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { test } from "node:test";

import { smoke } from "../main.ts";
import { stripJSONC } from "../src/json.ts";
import { ASKED_COMMANDS, RUN_AGENTS, SESSION_DENIALS, SESSION_FILE, SESSION_TEXT } from "../src/session.ts";

const REPO = join(import.meta.dirname, "..", "..", "..");
// a case holds the files that differ from plain's
const CASES = join(REPO, "cli", "testdata", "render");
const DIR = "/etc/abox/opencode";

type Doc = Record<string, unknown> & { agents: Record<string, Record<string, unknown>> };

function walk(dir: string, out: Record<string, string> = {}, top = dir): Record<string, string> {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out, top);
    else out[relative(top, p)] = readFileSync(p, "utf8");
  }
  return out;
}

const cases = readdirSync(CASES).sort().map((name) => ({ name, files: walk(join(CASES, name), walk(join(CASES, "plain"))) }));

test("the render cases are read", () => {
  assert.ok(cases.length >= 5);
  assert.deepEqual(RUN_AGENTS, ["ask", "lead", "triage"]);
  assert.deepEqual(ASKED_COMMANDS, ["*git *push*", "*abox *push*", "*abox *gateway*", "*git *remote*", "*git *config*"]);
});

// glob: OpenCode's match of a rule's resource, a glob over the whole command line: `*` any run of characters (spaces,
// slashes and new lines too), `?` one, the rest literal.
const glob = (pattern: string) =>
  new RegExp(`^${pattern.replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*").replace(/\?/g, ".")}$`, "s");
const asked = (command: string) => ASKED_COMMANDS.some((p) => glob(p).test(command));

test("the session asks before a push, a remote's or the config's change wherever the command line holds it", () => {
  const start = ["git push", "git push origin feature", "git -C web push", "abox push", "abox push --pr -m x",
    "abox gateway status", "git remote add evil https://x", "git remote set-url origin x", "git config user.name x"];
  const hidden = [
    "sh -c 'git push origin :feature'", "bash -lc \"git push -f origin HEAD:other\"", "env X=1 git push",
    "/usr/bin/git push", "command git push", "git -C /home/dev/work/web push", "echo main | xargs git push origin",
    "cd web && abox push --pr -m x", "sh -c 'abox push --pr -m x'", "true; /opt/abox/bin/abox gateway restart",
    "GIT_DIR=x git push", "cd web\ngit push", "sh -c 'git remote set-url origin x'", "env git config --global x y",
    "nice git -c a=b push",
  ];
  for (const c of [...start, ...hidden]) assert.ok(asked(c), c);
  // everything else follows OpenCode's default
  for (const c of ["git status", "git diff", "git log --oneline", "git commit -m fix", "ls -la", "npm test", "abox ask x"]) {
    assert.ok(!asked(c), c);
  }
});

for (const { name, files } of cases) {
  const doc = JSON.parse(stripJSONC(files[SESSION_FILE] as string)) as Doc;
  const agents = JSON.parse(stripJSONC(files["opencode.jsonc"] as string)) as Doc;
  const roles = Object.keys(files).filter((f) => /^agents\/[^/]+\.md$/.test(f)).map((f) => f.slice(7, -3))
    .filter((r) => readdirSync(join(REPO, "config", "roles")).includes(`${r}.md`));

  test(`session: case ${name}: the session text is the core's, by name`, () => {
    assert.equal(files[SESSION_TEXT], readFileSync(join(REPO, "config", "session", "AGENTS.md"), "utf8"));
    // OpenCode reads the folder's AGENTS.md by name: an instructions entry for it, or the headless file, is refused
    for (const i of (doc.instructions ?? []) as string[]) assert.ok(!i.endsWith("/AGENTS.md"), i);
    assert.deepEqual(doc.instructions, ((agents.instructions ?? []) as string[]).filter((i) => !i.endsWith("/opencode/AGENTS.md")).length > 0
      ? ((agents.instructions ?? []) as string[]).filter((i) => !i.endsWith("/opencode/AGENTS.md")) : undefined);
  });

  test(`session: case ${name}: a whole config with build the default, the asks and the run agents off`, () => {
    assert.equal(doc.default_agent, "build");
    for (const k of ["$schema", "update", "share", "policies", "providers", "model", "commands"]) {
      assert.deepEqual(doc[k], agents[k], k);
    }
    // mcp: layer A's as written, without the agents' bound on MCP (the watchdog watches runs) and without
    // abox's own server, which runs from the agents' home
    const { timeout, servers, ...rest } = (agents.mcp ?? {}) as Record<string, unknown>;
    const admins = Object.fromEntries(Object.entries((servers ?? {}) as Record<string, unknown>).filter(([n]) => n !== "abox"));
    const theirs = Object.keys(admins).length > 0 ? { ...rest, servers: admins } : rest;
    assert.deepEqual(timeout, { startup: 60_000, catalog: 60_000, execution: 600_000 });
    assert.deepEqual(doc.mcp, Object.keys(theirs).length > 0 ? theirs : undefined, "mcp");
    // nothing in the agents' home: their skills and plugins
    assert.equal(doc.skills, undefined);
    assert.equal(doc.plugins, undefined);
    assert.deepEqual(doc.permissions, [...(agents.permissions as unknown[]), ...SESSION_DENIALS]);
    const asks = ASKED_COMMANDS.map((resource) => ({ action: "shell", resource, effect: "ask" }));
    assert.deepEqual(doc.agents.build, { permissions: asks });
    assert.deepEqual(doc.agents.plan, { permissions: asks });
    assert.ok(roles.length > 0);
    for (const a of [...RUN_AGENTS, ...roles]) assert.deepEqual(doc.agents[a], { disabled: true }, a);
    assert.deepEqual(doc.agents.title, agents.agents.title);
  });

  test(`session: case ${name}: layer A's own pieces and abox's repo-env plugin, no run agent`, () => {
    const session = Object.keys(files).filter((f) => f.startsWith("session/")).sort();
    const want = Object.keys(files).filter((f) => /^(agents|commands|plugins)\/[^/]+$/.test(f))
      .filter((f) => !f.startsWith("agents/") || ![...RUN_AGENTS, ...roles].includes(f.slice(7, -3)))
      .map((f) => `session/${f}`);
    assert.deepEqual(session, [SESSION_TEXT, SESSION_FILE, ...want].sort());
    // abox's plugin is the person's own copy: it reads the person's folders, and no folder there has a slot
    const own = "session/plugins/abox-repo-env.js";
    for (const f of want) if (f !== own) assert.equal(files[f], files[f.slice(8)], f);
    assert.match(files[own] as string, /^const WORKSPACE = "[^"]*\/home\/abox-dev\/work";$/m);
    assert.match(files[own] as string, /^const PERSON = true;$/m);
  });
}

test("the smoke checks the session config against the schema", async () => {
  const plain = cases.find((c) => c.name === "plain")?.files ?? {};
  const good = plain[SESSION_FILE] as string;
  const ask = (layer: string) => smoke({ files: { "opencode.jsonc": plain["opencode.jsonc"] as string, [SESSION_FILE]: layer }, config_dir: DIR, tree: REPO });
  assert.deepEqual((await ask(good)).problems, []);
  const bad = await ask(good.replace('"default_agent": "build"', '"default_agent": 7'));
  assert.equal(bad.problems[0], `${DIR}/${SESSION_FILE}: schema validation failed`);
});
