// The claude-code extension's entry (extensions/claude-code/main.ts): its catalog is Anthropic's pinned
// models, its model check takes anthropic/MODEL for each role and refuses another provider's or an unknown model; its
// doctor checks find the managed policy readable by the agents (or say why not) and the skills link.
import assert from "node:assert/strict";
import { chmodSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import * as entry from "../main.ts";

test("models refuses another provider's model for builder and accepts anthropic's", async () => {
  const answer = (await entry.models({ roles: { builder: "openai/gpt-x", lead: "anthropic/claude-sonnet-5-5" } })) as {
    problems: Array<{ role: string; ref: string; detail: string }>;
  };
  assert.equal(answer.problems.length, 1);
  assert.equal(answer.problems[0]!.role, "builder");
  assert.match(answer.problems[0]!.detail, /Anthropic's models only/);
  const unknown = (await entry.models({ roles: { lead: "anthropic/claude-nope" } })) as { problems: Array<{ detail: string }> };
  assert.match(unknown.problems[0]!.detail, /not one of Claude's models/);
  const effort = (await entry.models({ roles: { lead: "anthropic/claude-opus-5-5#high" } })) as { problems: unknown[] };
  assert.deepEqual(effort.problems, [], "an effort level is the model's variant");
  const variant = (await entry.models({ roles: { lead: "anthropic/claude-opus-5-5#turbo" } })) as { problems: Array<{ cause?: string; detail: string }> };
  assert.equal(variant.problems[0]!.cause, "variant");
  assert.match(variant.problems[0]!.detail, /low, medium, high, xhigh, max/);
});

test("modelOf maps #effort to the SDK's effort", async () => {
  const { modelOf } = await import("../src/catalog.ts");
  assert.deepEqual(modelOf("anthropic/claude-sonnet-5-5#max"), { model: "claude-sonnet-5-5", effort: "max" });
  assert.deepEqual(modelOf("anthropic/claude-sonnet-5-5"), { model: "claude-sonnet-5-5" });
});

test("the catalog is Anthropic's alone, priced, efforts as variants, searched and paged", async () => {
  const cat = await entry.catalog({ sealed: ["anthropic"] });
  assert.deepEqual(cat.providers.map((p) => [p.id, p.key.env, p.key.sealed, p.api]), [["anthropic", ["ANTHROPIC_API_KEY"], true, "anthropic"]]);
  const sonnet = cat.models.find((m) => m.id === "claude-sonnet-5-5");
  assert.ok(sonnet && sonnet.price && sonnet.price.input > 0, JSON.stringify(cat));
  assert.deepEqual(sonnet.variants, ["low", "medium", "high", "xhigh", "max"]);
  assert.deepEqual((await entry.catalog({ query: "haiku" })).models.map((m) => m.id), ["claude-haiku-5-5"]);
  assert.deepEqual(sonnet.aliases, ["sonnet"]);
  assert.deepEqual((await entry.catalog({ query: "opus" })).models.map((m) => [m.id, m.aliases]), [["claude-opus-5-5", ["default", "opus"]]]);
  assert.equal((await entry.catalog({ limit: 1 })).next, "1");
});

test("the policy check needs a root file every agent can read; another owner's or a closed one is said", () => {
  const dir = mkdtempSync("/tmp/abox-cc-policy-");
  try {
    const file = join(dir, "managed-settings.json");
    assert.match(entry.policyProblem(file), /missing/);
    writeFileSync(file, "{}\n");
    chmodSync(file, 0o600);
    // the test's own account is not root: the owner is said first; as root the mode would be
    const said = entry.policyProblem(file);
    assert.match(said, process.getuid?.() === 0 ? /not readable by the agents/ : /not root's/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// With the test's own account as the owner, each of the policy's checks speaks on its own.
test("the policy check refuses a closed, a writable, a non-file, a closed folder and a non-object policy", () => {
  const dir = mkdtempSync("/tmp/abox-cc-policy-");
  const me = process.getuid?.() ?? 0;
  chmodSync(dir, 0o755);
  try {
    const file = join(dir, "managed-settings.json");
    writeFileSync(file, "{}\n");
    chmodSync(file, 0o644);
    assert.equal(entry.policyProblem(file, me), "");
    chmodSync(file, 0o640);
    assert.match(entry.policyProblem(file, me), /not readable by the agents \(mode 640\)/);
    for (const mode of [0o664, 0o646]) {
      chmodSync(file, mode);
      assert.match(entry.policyProblem(file, me), /writable by others than root/, mode.toString(8));
    }
    chmodSync(file, 0o644);
    for (const [text, said] of [["[]", /not a JSON object/], ["null", /not a JSON object/], ["1", /not a JSON object/], ["{", /does not parse/]] as const) {
      writeFileSync(file, text);
      assert.match(entry.policyProblem(file, me), said, text);
    }
    const sub = join(dir, "sub");
    mkdirSync(sub, { mode: 0o755 });
    assert.match(entry.policyProblem(sub, me), /not a regular file/);
    const inner = join(sub, "managed-settings.json");
    writeFileSync(inner, "{}\n");
    chmodSync(inner, 0o644);
    chmodSync(sub, 0o750);
    assert.match(entry.policyProblem(inner, me), /folder .*sub is not searchable/);
    chmodSync(sub, 0o755);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the backup holds the sessions and never Claude Code's credentials file", async () => {
  const home = mkdtempSync("/tmp/abox-cc-home-");
  const out = mkdtempSync("/tmp/abox-cc-out-");
  try {
    mkdirSync(join(home, ".claude", "projects", "p"), { recursive: true });
    writeFileSync(join(home, ".claude", "projects", "p", "s.jsonl"), "{}\n");
    writeFileSync(join(home, ".claude", ".credentials.json"), "{\"secret\":1}\n");
    mkdirSync(join(home, ".local", "share", "abox", "claude-code", "sessions"), { recursive: true });
    await entry.backup({ args: [out], env: { ABOX_AGENTS_HOME: home }, options: {}, box: {}, log: () => {} });
    const all = (readdirSync(out, { recursive: true }) as string[]).map(String);
    assert.ok(all.includes(join(".claude", "projects", "p", "s.jsonl")));
    assert.ok(all.every((f) => !f.includes("credentials")), all.join(","));
  } finally {
    rmSync(home, { recursive: true, force: true });
    rmSync(out, { recursive: true, force: true });
  }
});

const STATE = join(".local", "share", "abox", "claude-code");
const PROJECTS = join(".claude", "projects");

function dataWorld(t: { after: (fn: () => void) => void }) {
  const root = mkdtempSync("/tmp/abox-cc-data-");
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const home = join(root, "home");
  const dump = join(root, "dump");
  mkdirSync(dump);
  const put = (rel: string, text: string) => {
    mkdirSync(join(home, rel, ".."), { recursive: true });
    writeFileSync(join(home, rel), text);
  };
  const lines: string[] = [];
  const ctx = { args: [dump], env: { ABOX_AGENTS_HOME: home }, options: {}, box: {}, log: (l: string) => void lines.push(l) };
  const names = (dir: string) => (readdirSync(dir, { recursive: true }) as string[]).map(String).sort();
  return { root, home, dump, put, ctx, lines, names };
}

test("a restore replaces the content of each data folder, never the folder, and keeps what it replaced out of the next backup", async (t) => {
  const w = dataWorld(t);
  w.put(join(PROJECTS, "p", "s.jsonl"), "first");
  w.put(join(STATE, "sessions", "s.json"), "first");
  await entry.backup(w.ctx);
  w.put(join(PROJECTS, "p", "s.jsonl"), "second");
  w.put(join(PROJECTS, "later", "t.jsonl"), "second");
  w.put(join(STATE, "sessions", "s.json"), "second");
  const folders = [STATE, PROJECTS].map((rel) => statSync(join(w.home, rel)).ino);
  await entry.restore(w.ctx);
  assert.deepEqual([STATE, PROJECTS].map((rel) => statSync(join(w.home, rel)).ino), folders, "the folders are mounts in the hook's sandbox");
  assert.equal(readFileSync(join(w.home, PROJECTS, "p", "s.jsonl"), "utf8"), "first");
  assert.equal(readFileSync(join(w.home, STATE, "sessions", "s.json"), "utf8"), "first");
  assert.deepEqual(readdirSync(join(w.home, PROJECTS)), ["p"], "Claude Code sees no kept copy as a project");
  assert.deepEqual(readdirSync(join(w.home, ".claude")), ["projects"]);
  const [kept, ...more] = readdirSync(join(w.home, STATE)).filter((n) => n.startsWith(".before-restore."));
  assert.deepEqual(more, []);
  for (const rel of [join(PROJECTS, "p", "s.jsonl"), join(PROJECTS, "later", "t.jsonl"), join(STATE, "sessions", "s.json")]) {
    assert.equal(readFileSync(join(w.home, STATE, kept!, rel), "utf8"), "second");
  }
  rmSync(w.dump, { recursive: true });
  mkdirSync(w.dump);
  await entry.backup(w.ctx);
  assert.ok(w.names(w.dump).every((n) => !n.includes("before-restore")), w.names(w.dump).join(","));
});

test("a backup leaves links out, says nothing to back up for no data, and fails for a folder it cannot read", async (t) => {
  const w = dataWorld(t);
  await entry.backup(w.ctx);
  mkdirSync(join(w.home, PROJECTS), { recursive: true });
  await entry.backup(w.ctx);
  assert.deepEqual(readdirSync(w.dump), []);
  w.put(join(PROJECTS, "p", "s.jsonl"), "{}");
  symlinkSync("/etc/passwd", join(w.home, PROJECTS, "p", "link"));
  await entry.backup(w.ctx);
  assert.deepEqual(readdirSync(join(w.dump, PROJECTS, "p")), ["s.jsonl"]);
  assert.ok(w.lines.some((l) => l.includes("left out")), w.lines.join("\n"));
  if (process.getuid?.() === 0) return;
  chmodSync(join(w.home, PROJECTS), 0o000);
  try {
    await assert.rejects(async () => entry.backup(w.ctx), /EACCES/);
  } finally {
    chmodSync(join(w.home, PROJECTS), 0o700);
  }
});

// On the sign-in, the agents' own settings.json can move later turns elsewhere; the
// doctor's check (checks.settings, its file copied in by root: the manifest's `reads`) warns for each key that can.
test("the settings check warns, on the sign-in, for each endpoint, key, proxy or helper the agents' settings set, and for a file that is not JSON", () => {
  const home = mkdtempSync("/tmp/abox-cc-settings-");
  try {
    mkdirSync(join(home, ".claude"));
    const file = join(home, ".claude", "settings.json");
    // the sign-in is no sealed API key
    const signIn = { ABOX_AGENTS_HOME: home, ABOX_EXT_OPTIONS: "{}", ABOX_SEALED_KEYS: "" };
    assert.equal(entry.settingsWarning(signIn), true, "no settings file");
    for (const [settings, said] of [
      [{ env: { ANTHROPIC_BASE_URL: "https://elsewhere.example" } }, "env ANTHROPIC_BASE_URL"],
      [{ env: { CLAUDE_CODE_USE_BEDROCK: "1" } }, "env CLAUDE_CODE_USE_BEDROCK"],
      [{ apiKeyHelper: "/tmp/key.sh" }, "apiKeyHelper"],
      [{ env: { ANTHROPIC_AUTH_TOKEN: "x", FOO: "1" }, apiKeyHelper: "k" }, "env ANTHROPIC_AUTH_TOKEN, apiKeyHelper"],
      // a proxy (any case) or a CA of the agents' reads every turn, the bearer too; NODE_OPTIONS loads their code
      [{ env: { HTTPS_PROXY: "http://attacker:8080", NODE_TLS_REJECT_UNAUTHORIZED: "0" } }, "env HTTPS_PROXY, env NODE_TLS_REJECT_UNAUTHORIZED"],
      [{ env: { https_proxy: "x", NODE_EXTRA_CA_CERTS: "/home/a/ca.pem" } }, "env NODE_EXTRA_CA_CERTS, env https_proxy"],
      [{ env: { all_proxy: "x", HTTP_PROXY: "x", SSL_CERT_FILE: "x", NODE_OPTIONS: "--require /x" } }, "env HTTP_PROXY, env NODE_OPTIONS, env SSL_CERT_FILE, env all_proxy"],
      [{ awsAuthRefresh: "x", awsCredentialExport: "x", otelHeadersHelper: "x" }, "awsAuthRefresh, awsCredentialExport, otelHeadersHelper"],
    ] as const) {
      writeFileSync(file, JSON.stringify(settings));
      const got = entry.settingsWarning(signIn);
      assert.ok(got !== true, JSON.stringify(settings));
      assert.equal(got.warn, `the agents' Claude settings (~/.claude/settings.json) set ${said}. With a subscription sign-in, later runs may use another endpoint or key. Remove ${said.includes(",") ? "them" : "it"}, or use an API key. Run sudo abox provider login anthropic`);
    }
    for (const text of [JSON.stringify({ env: { FOO: "1", anthropic_base_url: "x", NODE_ENV: "x" }, model: "opus" }), "[]"]) {
      writeFileSync(file, text);
      assert.equal(entry.settingsWarning(signIn), true, text);
    }
    // a file abox cannot read as JSON (a comment, a BOM) is not passed: Claude Code may still read it; no value is said
    for (const text of ["not json", '\uFEFF{"env": {"ANTHROPIC_BASE_URL": "https://secret.example"}}', '{"env": {} // x\n}']) {
      writeFileSync(file, text);
      const got = entry.settingsWarning(signIn);
      assert.ok(got !== true, text);
      assert.equal(got.warn, "the agents' Claude settings (~/.claude/settings.json) are not valid JSON, so abox cannot check them. With a subscription sign-in, later runs may use another endpoint or key. Fix or remove the file, or use an API key. Run sudo abox provider login anthropic");
    }
    writeFileSync(file, JSON.stringify({ apiKeyHelper: "k" }));
    const apiKey = { ABOX_AGENTS_HOME: home, ABOX_EXT_OPTIONS: JSON.stringify({}), ABOX_SEALED_KEYS: "provider_openai,provider_anthropic" };
    assert.equal(entry.settingsWarning(apiKey), true, "on an API key the host's guard holds");
    assert.notEqual(entry.settingsWarning({ ...apiKey, ABOX_SEALED_KEYS: "provider_openai" }), true, "another provider's key is not Claude's");
    assert.equal(typeof entry.checks.settings, "function");
  } finally {
    rmSync(home, { recursive: true, force: true });
  }
});
