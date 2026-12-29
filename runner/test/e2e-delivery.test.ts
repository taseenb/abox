import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, PASSWORD, readJson, writeJson, startFakeServer, git, harness, mention, ledgerEvents, deliverInitialBuild, connect, runUntil } from "./e2e-harness.js";
import { invented } from "./invented.js";

goldens();

// A test command runs in the workspace helper, whose environment is its unit's: agentd's variables (a provider's key
// among them) never reach it.
test("a non-seeded provider's key variable never reaches a test command", async (t) => {
  const h = harness({ test: ['test -z "${OTHER_API_KEY:-}" && test -z "${OTHER_ALIAS_KEY:-}" && touch "$FAKE_GH_DIR/test-clean"'] });
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.providers = { other: { env: ["OTHER_API_KEY", "OTHER_ALIAS_KEY"] } };
  config.extensions = { ...config.extensions, opencode: { models: { default: "other/model-1", small: "other/model-1" } } };
  writeJson(join(h.dir, "config.json"), config);
  h.env.OTHER_API_KEY = invented("sk-other-");
  h.env.OTHER_ALIAS_KEY = invented("sk-other-");
  const server = await startFakeServer({ providerID: "other", id: "model-1" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;

  await deliverInitialBuild(h);

  assert.equal(existsSync(join(h.dir, "test-clean")), true, "the provider's key variable reached the test command");
  const testsEvent = ledgerEvents(h).find((event) => event.stage === "tests");
  assert.equal(testsEvent?.status, "passed");
});

test("failing tests block delivery and never push", async (t) => {
  const h = harness({ test: ["echo broken >&2; exit 7"] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  });

  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.match(comments, /tests failed/);
  assert.match(comments, /abox cannot continue: tests failed: /);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  const branches = git(["branch", "--list"], h.origin).toString();
  assert.doesNotMatch(branches, /agent\/issue-1/);
});

test("a secret-looking diff is blocked and redacted from the comment", async (t) => {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadFile: "secret.txt", leadContent: `token ghp_${"a".repeat(36)}\n` },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  });

  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.match(comments, /credential-looking value/);
  assert.doesNotMatch(comments, /ghp_/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
});

test("an empty working tree is blocked without a push", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadFile: null },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  });

  assert.match(readFileSync(join(h.dir, "comments.txt"), "utf8"), /no changes/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  assert.doesNotMatch(git(["branch", "--list"], h.origin).toString(), /agent\/issue-1/);
});
