// The claude-code extension's session policy (extensions/claude-code/src/session.ts): the render writes
// session/managed-settings.json beside the agents' policy. The person's TUI asks as on a local machine (defaultMode
// "default", only reading and searching allowed without asking); the box's denials, locks and env are kept; the agents'
// policy is unchanged. The session text (session/CLAUDE.md, the core's config/session/AGENTS.md) and the
// denials of ~/.git-credentials, the person's session's only.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { POLICY_FILE, render } from "../src/render.ts";
import { SESSION_ALLOW, SESSION_DENIALS, SESSION_ENV, SESSION_POLICY_FILE, SESSION_TEXT, sessionEnv, sessionPolicy } from "../src/session.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const POLICY = JSON.parse(readFileSync(join(ROOT, "extensions", "claude-code", "config", POLICY_FILE), "utf8")) as Record<string, any>;
const paths = { agents_home: "/home/agents", node: "/opt/abox/node/current/bin/node",
  session_work: "/home/person/work", repo_env_dir: "/etc/abox/repo-env", proxy_env_file: "/etc/abox/proxy/env" };

test("the render writes the session policy beside the agents' policy, which is unchanged", async () => {
  const r = await render({ tree: ROOT, paths, plugins: [{ name: "m", dir: "~/.m", mcp_servers: { mem: { run: "mcp.js" } } }] });
  assert.deepEqual(r.problems, []);
  assert.equal(SESSION_POLICY_FILE, "session/managed-settings.json");
  const agents = JSON.parse(r.files[POLICY_FILE]!) as Record<string, any>;
  assert.equal(agents.permissions.defaultMode, "dontAsk", "the agents' runs still never ask");
  assert.deepEqual(agents.permissions.allow, [...POLICY.permissions.allow, "mcp__mem"]);
  const session = JSON.parse(r.files[SESSION_POLICY_FILE]!) as Record<string, any>;
  assert.deepEqual(session, sessionPolicy(agents));
  assert.equal(SESSION_TEXT, "session/CLAUDE.md", "the bind makes it /etc/claude-code/CLAUDE.md");
  assert.equal(r.files[SESSION_TEXT], readFileSync(join(ROOT, "config", "session", "AGENTS.md"), "utf8"),
    "the session text is the core's, byte for byte");
  assert.deepEqual(Object.keys(r.files).sort(),
    ["managed-models.json", "managed-plugins.json", POLICY_FILE, SESSION_ENV, SESSION_TEXT, SESSION_POLICY_FILE].sort());
});

test("the session policy: Claude Code asks; reading and searching allowed; the denials, the locks and env kept", () => {
  const s = sessionPolicy(POLICY) as Record<string, any>;
  assert.equal(s.permissions.defaultMode, "default");
  assert.deepEqual(s.permissions.allow, ["Read", "Glob", "Grep", "LS", "Task", "Agent", "TodoWrite"]);
  for (const t of ["Edit", "Write", "Bash", "NotebookEdit", "WebFetch", "WebSearch", "Skill"]) {
    assert.ok(!s.permissions.allow.includes(t), `${t} asks`);
  }
  assert.ok(s.permissions.allow.every((t: string) => SESSION_ALLOW.includes(t)));
  assert.deepEqual(SESSION_DENIALS, ["Read(~/.git-credentials)", "Edit(~/.git-credentials)"]);
  assert.deepEqual(s.permissions.deny, [...POLICY.permissions.deny, ...SESSION_DENIALS], "the box's denials, then the session's");
  assert.ok(!POLICY.permissions.deny.some((d: string) => d.includes(".git-credentials")), "the agents' policy has no such denial");
  assert.equal(s.permissions.disableBypassPermissionsMode, "disable");
  assert.equal(s.disableAllHooks, true);
  assert.equal(s.allowManagedHooksOnly, true);
  assert.deepEqual(s.env, { ...POLICY.env, CLAUDE_ENV_FILE: "/etc/claude-code/abox-env.sh" }, "the unit's bind of session/ is there");
  assert.equal(POLICY.env.CLAUDE_ENV_FILE, undefined, "the agents' runs have their hook");
  assert.ok(!s.permissions.deny.some((d: string) => /^Bash\(git\b/.test(d)), "git is not denied");
  assert.equal(s.allowManagedPermissionRulesOnly, true, "a repository's .claude/settings.json allows nothing");
  assert.equal(POLICY.allowManagedPermissionRulesOnly, undefined, "the agents' policy is not changed");
  assert.deepEqual(Object.keys(s).sort(), [...Object.keys(POLICY), "allowManagedPermissionRulesOnly"].sort(),
    "no other key added or dropped");
  assert.equal(POLICY.permissions.defaultMode, "dontAsk", "the box's policy object is not changed");
});

test("a session's command gets its repository's environment, in the shell it runs in, and nothing outside a repository", () => {
  const dir = realpathSync(mkdtempSync(join(tmpdir(), "abox-session-env-")));
  try {
    const [work, envs, proxy, script] = [join(dir, "it's work"), join(dir, "repo-env"), join(dir, "proxy-env"), join(dir, "env.sh")] as const;
    mkdirSync(envs);
    writeFileSync(join(envs, "acme__web.env"), "# abox\nSTRIPE_SECRET_KEY=sk_test_ABOXPHx\nODD=a 'b' $(echo no) \"c\"=d \\\\\nbad-name=1\nno line\nLAST=1");
    writeFileSync(proxy, "HTTPS_PROXY=http://127.0.0.1:49382\n");
    writeFileSync(script, sessionEnv(readFileSync(join(ROOT, "extensions", "claude-code", "config", "session-env.sh"), "utf8"),
      { session_work: work, repo_env_dir: envs, proxy_env_file: proxy }));
    const clone = (folder: string, origin: string): void => {
      mkdirSync(join(work, "project.shop", folder, ".git"), { recursive: true });
      mkdirSync(join(work, "project.shop", folder, "src"));
      writeFileSync(join(work, "project.shop", folder, ".git", "config"),
        `[core]\n\tbare = false\n[remote "origin"]\n\turl = ${origin}\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n[remote "other"]\n\turl = http://127.0.0.1:49383/acme/other.git\n`);
    };
    clone("web", "http://127.0.0.1:49383/acme/web.git");
    clone("else", "https://example.com/acme/web.git");
    for (const folder of ["acme__web/src", "acme__none", "project.shop/scratch", "notes"]) mkdirSync(join(work, folder), { recursive: true });
    const all = { STRIPE_SECRET_KEY: "sk_test_ABOXPHx", ODD: "a 'b' $(echo no) \"c\"=d \\\\", LAST: "1", HTTPS_PROXY: "http://127.0.0.1:49382" };
    const print = `process.stdout.write(JSON.stringify(Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^(PATH|PWD|OLDPWD|SHLVL|_|__CF.*)$/.test(k)))))`;
    for (const shell of ["sh", "bash"]) {
      const run = (at: string): unknown => JSON.parse(execFileSync(shell, ["-c", `set -e; . "$0"; set | grep -c abox_ >&2 || :; exec "$1" -e "$2"`, script, process.execPath, print],
        { cwd: join(work, at), env: { PATH: process.env.PATH, ANTHROPIC_API_KEY: "sk-ant-x", CREDENTIALS_DIRECTORY: "/run/x" }, encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }));
      for (const at of ["acme__web", "acme__web/src", "project.shop/web", "project.shop/web/src"]) assert.deepEqual(run(at), all, `${shell} ${at}`);
      assert.deepEqual(run("acme__none"), { HTTPS_PROXY: all.HTTPS_PROXY }, `${shell}: a repository with no values`);
      for (const at of ["", "..", "notes", "project.shop", "project.shop/scratch", "project.shop/else"]) assert.deepEqual(run(at), {}, `${shell} ${at}`);
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
