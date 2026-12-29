// The claude-code extension in a repository's tree. repo.prepare: a repository with
// .agents/skills and no .claude/skills gets the link and the exclude line (never delivered); one with its own
// .claude/skills is untouched. The repo-env hook: a Bash call's command first unsets the service's secrets, then exports
// the repository's values and its slot; outside a repository's tree it gets none.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { repoEnvHook, wrapCommand } from "../src/repoenv.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const manifest = JSON.parse(readFileSync(join(ROOT, "extensions", "claude-code", "extension.json"), "utf8")) as { repo: { prepare: string[] } };

function repo(files: string[]): string {
  const dir = mkdtempSync("/tmp/abox-cc-repo-");
  execFileSync("git", ["init", "-q", dir]);
  for (const f of files) {
    mkdirSync(join(dir, f), { recursive: true });
  }
  return dir;
}

const prepare = (dir: string): void => {
  for (const line of manifest.repo.prepare) execFileSync("/bin/sh", ["-c", line], { cwd: dir });
};

test("repo.prepare links .claude/skills to .agents/skills and keeps it out of the change", () => {
  const dir = repo([".agents/skills/review"]);
  try {
    prepare(dir);
    prepare(dir);
    assert.equal(readlinkSync(join(dir, ".claude", "skills")), "../.agents/skills");
    const exclude = readFileSync(join(dir, ".git", "info", "exclude"), "utf8");
    assert.equal(exclude.split("\n").filter((l) => l === "/.claude/skills").length, 1);
    assert.equal(execFileSync("git", ["status", "--porcelain", "--untracked-files=all", "--", ".claude"], { cwd: dir, encoding: "utf8" }), "");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("repo.prepare leaves a repository's own .claude/skills, and one without .agents/skills, alone", () => {
  const own = repo([".agents/skills/a", ".claude/skills/b"]);
  const none = repo([]);
  try {
    prepare(own);
    prepare(none);
    assert.ok(lstatSync(join(own, ".claude", "skills")).isDirectory());
    assert.throws(() => lstatSync(join(none, ".claude")));
  } finally {
    rmSync(own, { recursive: true, force: true });
    rmSync(none, { recursive: true, force: true });
  }
});

test("a Bash call sees the repository's environment and never the service's key", async () => {
  const dir = mkdtempSync("/tmp/abox-cc-env-");
  try {
    const paths = { workspace: join(dir, "workspace"), repoEnvDir: join(dir, "repo-env"), proxyEnvFile: join(dir, "proxy.env") };
    mkdirSync(join(paths.workspace, "acme__web@2", "src"), { recursive: true });
    mkdirSync(paths.repoEnvDir);
    writeFileSync(join(paths.repoEnvDir, "acme__web.env"), "# a comment\nTOKEN=it's\n");
    writeFileSync(paths.proxyEnvFile, "HTTPS_PROXY=http://127.0.0.1:1\n");
    const hook = repoEnvHook(paths, join(paths.workspace, "acme__web@2"));
    const out = await hook({ hook_event_name: "PreToolUse", tool_name: "Bash", tool_input: { command: "env", timeout: 5 }, tool_use_id: "t",
      cwd: join(paths.workspace, "acme__web@2", "src") }, "t", { signal: new AbortController().signal });
    const input = (out.hookSpecificOutput as { updatedInput: { command: string; timeout: number } }).updatedInput;
    assert.equal(input.timeout, 5);
    const shown = execFileSync("/bin/sh", ["-c", input.command], {
      encoding: "utf8", env: { PATH: process.env.PATH ?? "", ANTHROPIC_API_KEY: "sk-ant-secret", CREDENTIALS_DIRECTORY: "/run/x" },
    });
    assert.match(shown, /^TOKEN=it's$/m);
    assert.match(shown, /^ABOX_SLOT=2$/m);
    assert.match(shown, /^HTTPS_PROXY=/m);
    assert.doesNotMatch(shown, /ANTHROPIC_API_KEY|CREDENTIALS_DIRECTORY/);
    assert.doesNotMatch(wrapCommand(paths, "/elsewhere", "true"), /ABOX_SLOT/);
    assert.deepEqual(await hook({ hook_event_name: "PreToolUse", tool_name: "Read", tool_input: { file_path: "x" }, tool_use_id: "r" }, "r",
      { signal: new AbortController().signal }), {});
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a project's member folder gets its repository's environment (its .git file names the clone), ABOX_SLOT 4 + k", () => {
  const dir = mkdtempSync("/tmp/abox-cc-env-");
  try {
    const paths = { workspace: join(dir, "workspace"), repoEnvDir: join(dir, "repo-env"), proxyEnvFile: join(dir, "proxy.env") };
    mkdirSync(join(paths.workspace, "project.shop@1", "web", "src"), { recursive: true });
    mkdirSync(join(paths.workspace, "project.shop@1", "scratch"), { recursive: true });
    mkdirSync(paths.repoEnvDir);
    writeFileSync(join(paths.repoEnvDir, "acme__web.env"), "TOKEN=web\n");
    writeFileSync(join(paths.workspace, "project.shop@1", "web", ".git"), `gitdir: ${join(paths.workspace, "acme__web", ".git", "worktrees", "web")}\n`);
    const member = wrapCommand(paths, join(paths.workspace, "project.shop@1", "web", "src"), "true");
    assert.match(member, /export TOKEN='web'/);
    assert.match(member, /export ABOX_SLOT='5'/);
    for (const cwd of [join(paths.workspace, "project.shop@1"), join(paths.workspace, "project.shop@1", "scratch")]) {
      assert.doesNotMatch(wrapCommand(paths, cwd, "true"), /export /, cwd);
    }
    // slot 0 is `@0` (4 + 0); a folder with no slot in its name reads as slot 0
    for (const slot of ["project.shop@0", "project.shop"]) {
      mkdirSync(join(paths.workspace, slot, "web"), { recursive: true });
      writeFileSync(join(paths.workspace, slot, "web", ".git"), `gitdir: ${join(paths.workspace, "acme__web", ".git", "worktrees", "web0")}\n`);
      assert.match(wrapCommand(paths, join(paths.workspace, slot, "web"), "true"), /export ABOX_SLOT='4'/, slot);
    }
    for (const tree of ["acme__web@0", "acme__web"]) {
      mkdirSync(join(paths.workspace, tree), { recursive: true });
      assert.match(wrapCommand(paths, join(paths.workspace, tree), "true"), /export ABOX_SLOT='0'/, tree);
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// the explorer's tree `OWNER__REPO@explore` is a worktree of the clone, but no slot: a command there
// gets no repository value, no proxy variable and no ABOX_SLOT (the service's secrets are still unset)
test("a command in the explorer's tree gets no repository environment, no proxy and no ABOX_SLOT", () => {
  const dir = mkdtempSync("/tmp/abox-cc-env-");
  try {
    const paths = { workspace: join(dir, "workspace"), repoEnvDir: join(dir, "repo-env"), proxyEnvFile: join(dir, "proxy.env") };
    mkdirSync(join(paths.workspace, "acme__web@explore", "src"), { recursive: true });
    mkdirSync(paths.repoEnvDir);
    writeFileSync(join(paths.repoEnvDir, "acme__web.env"), "TOKEN=web\n");
    writeFileSync(paths.proxyEnvFile, "HTTPS_PROXY=http://127.0.0.1:1\n");
    for (const cwd of [join(paths.workspace, "acme__web@explore"), join(paths.workspace, "acme__web@explore", "src")]) {
      const command = wrapCommand(paths, cwd, "true");
      assert.doesNotMatch(command, /export |ABOX_SLOT|HTTPS_PROXY|=web/, cwd);
      assert.match(command, /unset .*ANTHROPIC_API_KEY/, cwd);
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// Claude Code checks the permission rules against the hook's updatedInput and splits it at `;` and
// newlines, a deny rule matching any part; the agent's command stays a line of its own, so `Bash(sudo *)` still matches.
test("the rewritten command keeps the agent's command whole on its own line after the prefix", () => {
  const paths = { workspace: "/w", repoEnvDir: "/nowhere", proxyEnvFile: "/nowhere/env" };
  for (const command of ["sudo id", "sudo id && ls", "printenv\nx"]) {
    const wrapped = wrapCommand(paths, "/w/acme__web", command);
    const at = wrapped.indexOf("\n");
    assert.equal(wrapped.slice(at + 1), command);
    assert.doesNotMatch(wrapped.slice(0, at), /\n/);
  }
});
