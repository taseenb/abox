import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

// abox's OpenCode plugin (extensions/opencode/config/abox-repo-env.js) as `abox config sync` renders it, given a fake OpenCode
// context.

const template = join(import.meta.dirname, "..", "..", "extensions", "opencode", "config", "abox-repo-env.js");

type Hook = (inv: { cwd?: unknown; shell?: string; env?: Record<string, string> | null }) => void;

async function loadPlugin(
  paths: { workspace: string; repoEnvDir: string; proxyEnv: string; providerEnv?: string; person?: boolean },
  dir: string,
): Promise<Hook> {
  const text = readFileSync(template, "utf8")
    .replace("__ABOX_AGENT_WORKSPACE__", JSON.stringify(paths.workspace))
    .replace("__ABOX_PERSON__", String(paths.person ?? false))
    .replace("__ABOX_REPO_ENV_DIR__", JSON.stringify(paths.repoEnvDir))
    .replace("__ABOX_PROXY_ENV_FILE__", JSON.stringify(paths.proxyEnv))
    .replace("__ABOX_PROVIDER_ENV_FILE__", JSON.stringify(paths.providerEnv ?? join(dir, "no-provider-env")));
  assert.doesNotMatch(text, /__ABOX_/);
  const file = join(dir, "abox-repo-env.mjs");
  writeFileSync(file, text);
  const mod = (await import(pathToFileURL(file).href)) as Record<string, any>;
  assert.deepEqual(Object.keys(mod), ["default"], "the plugin is the module's only export");
  assert.equal(mod.default.id, "abox-repo-env");
  const hooks: Record<string, Hook> = {};
  toolHooks = {};
  await mod.default.setup({
    shell: { hook: async (name: string, fn: Hook) => void (hooks[name] = fn) },
    tool: { hook: async (name: string, fn: ToolHook) => void (toolHooks[name] = fn) },
  });
  assert.deepEqual([Object.keys(hooks), Object.keys(toolHooks)], [["create.before"], ["execute.before", "execute.after"]]);
  return hooks["create.before"]!;
}

type ToolHook = (inv: { tool: string; sessionID?: string; input: Record<string, unknown> }) => void;
let toolHooks: Record<string, ToolHook> = {};

test("a run's override: a builder call of the recorded lead session gets its model; the reviewer, another session, or a call naming one, does not", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-plugin-"));
  const saved = process.env.OPENCODE_DB;
  try {
    process.env.OPENCODE_DB = join(dir, "opencode.db");
    const { recordRunModel, runModelsFile } = await import("../../extensions/opencode/src/runmodels.ts");
    recordRunModel(runModelsFile()!, "ses_lead", "q/big#high");
    await loadPlugin({ workspace: join(dir, "w"), repoEnvDir: join(dir, "r"), proxyEnv: join(dir, "p") }, dir);
    const hook = toolHooks["execute.before"]!;
    const call = (tool: string, sessionID: string, input: Record<string, unknown>) => {
      const inv = { tool, sessionID, input };
      hook(inv);
      return inv.input;
    };
    assert.deepEqual(call("subagent", "ses_lead", { agent: "builder", prompt: "x" }), { agent: "builder", prompt: "x", model: "q/big#high" });
    assert.deepEqual(call("subagent", "ses_lead", { agent: "builder", model: "" }), { agent: "builder", model: "q/big#high" });
    // the lead and builders only; the independent reviewer keeps its configured model
    assert.deepEqual(call("subagent", "ses_lead", { agent: "reviewer", model: "" }), { agent: "reviewer", model: "" });
    assert.deepEqual(call("subagent", "ses_lead", { agent: "reviewer" }), { agent: "reviewer" });
    assert.deepEqual(call("subagent", "ses_lead", { agent: "builder", model: "a/b" }), { agent: "builder", model: "a/b" });
    assert.deepEqual(call("subagent", "ses_other", { agent: "builder" }), { agent: "builder" });
    assert.deepEqual(call("read", "ses_lead", { path: "x" }), { path: "x" });
  } finally {
    if (saved === undefined) delete process.env.OPENCODE_DB;
    else process.env.OPENCODE_DB = saved;
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the plugin adds a repository's values and the proxy's to a command in its tree, and nothing outside one", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-plugin-"));
  try {
    const workspace = join(dir, "home", "workspace");
    const repoEnvDir = join(dir, "repo-env");
    const proxyEnv = join(dir, "proxy", "env");
    mkdirSync(repoEnvDir, { recursive: true });
    mkdirSync(join(dir, "proxy"));
    writeFileSync(join(repoEnvDir, "acme__web.env"), "# abox\nAPP_MODE=staging\nSTRIPE_SECRET_KEY=sk_test_ABOXPHx\n");
    writeFileSync(join(repoEnvDir, "acme__api.env"), "API_ONLY=1\n");
    const hook = await loadPlugin({ workspace, repoEnvDir, proxyEnv }, dir);
    const run = (cwd: unknown): Record<string, string> => {
      const inv = { cwd, shell: "/bin/bash", env: { HOME: "/home/agents", PATH: "/usr/bin" } as Record<string, string> };
      hook(inv);
      return inv.env;
    };

    assert.deepEqual(run(join(workspace, "acme__web")), {
      HOME: "/home/agents",
      PATH: "/usr/bin",
      APP_MODE: "staging",
      STRIPE_SECRET_KEY: "sk_test_ABOXPHx",
      ABOX_SLOT: "0",
    });
    writeFileSync(proxyEnv, "HTTPS_PROXY=http://127.0.0.1:49382\nNODE_USE_ENV_PROXY=1\n");
    assert.deepEqual(run(join(workspace, "acme__web", "src", "lib")), {
      HOME: "/home/agents",
      PATH: "/usr/bin",
      APP_MODE: "staging",
      STRIPE_SECRET_KEY: "sk_test_ABOXPHx",
      HTTPS_PROXY: "http://127.0.0.1:49382",
      NODE_USE_ENV_PROXY: "1",
      ABOX_SLOT: "0",
    });
    assert.equal(run(join(workspace, "acme__api")).API_ONLY, "1");
    assert.equal(run(join(workspace, "acme__api")).APP_MODE, undefined);
    assert.deepEqual(run(join(workspace, "acme__none")), {
      HOME: "/home/agents",
      PATH: "/usr/bin",
      HTTPS_PROXY: "http://127.0.0.1:49382",
      NODE_USE_ENV_PROXY: "1",
      ABOX_SLOT: "0",
    });
    assert.deepEqual(run(join(workspace, "acme__web@2", "src")), {
      HOME: "/home/agents",
      PATH: "/usr/bin",
      APP_MODE: "staging",
      STRIPE_SECRET_KEY: "sk_test_ABOXPHx",
      HTTPS_PROXY: "http://127.0.0.1:49382",
      NODE_USE_ENV_PROXY: "1",
      ABOX_SLOT: "2",
    });
    assert.equal(run(join(workspace, "acme__api@1")).API_ONLY, "1");
    // slot 0 is `@0`; a clone's own folder, above, reads as slot 0 too
    assert.equal(run(join(workspace, "acme__web@0", "src")).ABOX_SLOT, "0");
    assert.equal(run(join(workspace, "acme__web@0", "src")).APP_MODE, "staging");
    for (const cwd of [workspace, join(dir, "home"), "/tmp", join(workspace, "..", "repo-env"), join(workspace, "acme__web", "..", ".."),
      join(workspace, "not-a-tree"), join(workspace, "..", "workspace2", "acme__web"), join(workspace, "acme__web@9"),
      join(workspace, "acme__web@x", "src"), join(workspace, "acme__web@4"), join(workspace, "acme__web@1@1"), "", undefined, 7]) {
      assert.deepEqual(run(cwd), { HOME: "/home/agents", PATH: "/usr/bin" }, String(cwd));
    }
    // the explorer's tree is no slot: no repository value, no proxy, no ABOX_SLOT
    for (const cwd of [join(workspace, "acme__web@explore"), join(workspace, "acme__web@explore", "src")]) {
      assert.deepEqual(run(cwd), { HOME: "/home/agents", PATH: "/usr/bin" }, cwd);
    }
    hook({ cwd: join(workspace, "acme__web"), env: null });
    hook({ cwd: join(workspace, "acme__web") });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a project's member folder gets its repository's environment through its .git file, with ABOX_SLOT 4 + k", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-plugin-"));
  try {
    const workspace = join(dir, "home", "workspace");
    const repoEnvDir = join(dir, "repo-env");
    mkdirSync(repoEnvDir, { recursive: true });
    writeFileSync(join(repoEnvDir, "acme__web.env"), "APP_MODE=staging\n");
    writeFileSync(join(repoEnvDir, "a.b__api.env"), "API_ONLY=1\n");
    const member = (slot: string, folder: string, gitdir: string): void => {
      mkdirSync(join(workspace, slot, folder, "src"), { recursive: true });
      writeFileSync(join(workspace, slot, folder, ".git"), `gitdir: ${gitdir}\n`);
    };
    member("project.shop", "web", join(workspace, "acme__web", ".git", "worktrees", "web"));
    member("project.shop@2", "api", join(workspace, "a.b__api", ".git", "worktrees", "api1"));
    member("project.shop@0", "web", join(workspace, "acme__web", ".git", "worktrees", "web0"));
    member("project.shop@0", "slotted", join(workspace, "acme__web@0", ".git", "worktrees", "x"));
    member("project.shop", "scratch", join(workspace, "acme__web", ".git", "worktrees", "web"));
    member("project.shop", "slotted", join(workspace, "acme__web@1", ".git", "worktrees", "x"));
    member("project.shop", "outside", join(dir, "acme__web", ".git", "worktrees", "x"));
    member("project.shop", "deep", join(workspace, "acme__web", ".git", "worktrees", "x", "y"));
    mkdirSync(join(workspace, "project.shop", "plain"));
    const hook = await loadPlugin({ workspace, repoEnvDir, proxyEnv: join(dir, "no-proxy") }, dir);
    const run = (cwd: string): Record<string, string> => {
      const inv = { cwd, shell: "/bin/bash", env: { PATH: "/usr/bin" } as Record<string, string> };
      hook(inv);
      return inv.env;
    };
    assert.deepEqual(run(join(workspace, "project.shop", "web", "src")), { PATH: "/usr/bin", APP_MODE: "staging", ABOX_SLOT: "4" });
    assert.deepEqual(run(join(workspace, "project.shop@2", "api")), { PATH: "/usr/bin", API_ONLY: "1", ABOX_SLOT: "6" });
    assert.deepEqual(run(join(workspace, "project.shop@0", "web")), { PATH: "/usr/bin", APP_MODE: "staging", ABOX_SLOT: "4" }, "slot 0");
    assert.deepEqual(run(join(workspace, "a.b__api@1")), { PATH: "/usr/bin", API_ONLY: "1", ABOX_SLOT: "1" }, "an owner with a dot");
    for (const at of ["project.shop", "project.shop/scratch", "project.shop/scratch/x", "project.shop/slotted", "project.shop/outside",
      "project.shop/deep", "project.shop/plain", "project.shop/none", "project.Shop/web", "project.shop@4/web", "project.x/web", "project.shop@0/slotted"]) {
      assert.deepEqual(run(join(workspace, ...at.split("/"))), { PATH: "/usr/bin" }, at);
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the person's copy: a repository's folder and a project's clone get their environment, with no slot", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-plugin-"));
  try {
    const [workspace, repoEnvDir, proxyEnv] = [join(dir, "work"), join(dir, "repo-env"), join(dir, "proxy-env")];
    mkdirSync(repoEnvDir);
    writeFileSync(join(repoEnvDir, "acme__web.env"), "STRIPE_SECRET_KEY=sk_test_ABOXPHx\n");
    writeFileSync(proxyEnv, "HTTPS_PROXY=http://127.0.0.1:49382\n");
    const clone = (folder: string, origin: string): void => {
      mkdirSync(join(workspace, "project.shop", folder, ".git"), { recursive: true });
      writeFileSync(join(workspace, "project.shop", folder, ".git", "config"),
        `[core]\n\tbare = false\n[remote "origin"]\n\turl = ${origin}\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n[branch "main"]\n\tremote = origin\n`);
    };
    clone("web", "http://127.0.0.1:49383/acme/web.git");
    clone("else", "https://example.com/acme/web.git");
    const hook = await loadPlugin({ workspace, repoEnvDir, proxyEnv, person: true }, dir);
    const run = (at: string): Record<string, string> => {
      const inv = { cwd: join(workspace, ...at.split("/")), env: {} as Record<string, string> };
      hook(inv);
      return inv.env;
    };
    const all = { STRIPE_SECRET_KEY: "sk_test_ABOXPHx", HTTPS_PROXY: "http://127.0.0.1:49382" };
    for (const at of ["acme__web", "acme__web/src", "project.shop/web", "project.shop/web/src"]) assert.deepEqual(run(at), all, at);
    for (const at of ["", "..", "project.shop", "project.shop/scratch", "project.shop/else", "notes"]) assert.deepEqual(run(at), {}, at);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// every command loses the provider keys, the server's password and its credentials directory; the repository's and the
// proxy's values are still added, and an unreadable repository env file still strips.
test("the plugin removes the provider keys and the server's secrets from every command", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-plugin-"));
  try {
    const workspace = join(dir, "home", "workspace");
    const repoEnvDir = join(dir, "repo-env");
    const proxyEnv = join(dir, "proxy-env");
    const providerEnv = join(dir, "provider-env");
    mkdirSync(repoEnvDir, { recursive: true });
    writeFileSync(join(repoEnvDir, "acme__web.env"), "APP_MODE=staging\n");
    writeFileSync(proxyEnv, "HTTPS_PROXY=http://127.0.0.1:49382\n");
    writeFileSync(providerEnv, "DEEPSEEK_API_KEY provider_deepseek\nGROQ_API_KEY provider_groq\nOPENAI_API_KEY\n");
    const hook = await loadPlugin({ workspace, repoEnvDir, proxyEnv, providerEnv }, dir);
    const server = () => ({
      HOME: "/home/agents",
      PATH: "/usr/bin",
      DEEPSEEK_API_KEY: "sk-a",
      GROQ_API_KEY: "gsk-b",
      OPENAI_API_KEY: "sk-c",
      OPENCODE_SERVER_PASSWORD: "pw",
      OPENCODE_PASSWORD: "pw2",
      CREDENTIALS_DIRECTORY: "/run/credentials/abox-opencode.service",
      ANTHROPIC_BASE_URL: "kept: not a listed key",
    });
    const run = (cwd: unknown): Record<string, string> => {
      const inv = { cwd, shell: "/bin/bash", env: server() as Record<string, string> };
      hook(inv);
      return inv.env;
    };
    const stripped = { HOME: "/home/agents", PATH: "/usr/bin", ANTHROPIC_BASE_URL: "kept: not a listed key" };
    assert.deepEqual(run(join(workspace, "acme__web")), { ...stripped, APP_MODE: "staging", HTTPS_PROXY: "http://127.0.0.1:49382", ABOX_SLOT: "0" });
    for (const cwd of ["/tmp", workspace, undefined]) assert.deepEqual(run(cwd), stripped, String(cwd));
    writeFileSync(providerEnv, "DEEPSEEK_API_KEY provider_deepseek\n");
    assert.equal(run("/tmp").GROQ_API_KEY, "gsk-b");
    assert.equal(run("/tmp").DEEPSEEK_API_KEY, undefined);
    // the strip comes first and on its own: when adding the repository's values fails, the keys are gone all the same
    const refusing = server() as Record<string, string>;
    Object.defineProperty(refusing, "APP_MODE", { value: "fixed", writable: false, enumerable: true });
    hook({ cwd: join(workspace, "acme__web"), shell: "/bin/bash", env: refusing });
    assert.equal(refusing.APP_MODE, "fixed");
    assert.equal(refusing.DEEPSEEK_API_KEY, undefined);
    assert.equal(refusing.OPENCODE_SERVER_PASSWORD, undefined);
    assert.equal(refusing.CREDENTIALS_DIRECTORY, undefined);
    rmSync(join(repoEnvDir, "acme__web.env"));
    mkdirSync(join(repoEnvDir, "acme__web.env"));
    const broken = run(join(workspace, "acme__web"));
    assert.equal(broken.DEEPSEEK_API_KEY, undefined);
    assert.equal(broken.OPENCODE_SERVER_PASSWORD, undefined);
    rmSync(providerEnv);
    assert.equal(run("/tmp").OPENCODE_SERVER_PASSWORD, undefined);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
