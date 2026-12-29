import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, startFakeServer, harness, mention, connect, readJson, runAgentd, type Harness, currentState, ledgerEvents } from "./e2e-harness.js";

goldens();

// agentd hands a repository's values to the setup and test commands and masks every plain value of 8 characters or more
// in all it publishes and records.

const PLAIN = "staging-sandbox-7731";
const PLACEHOLDER = `sk_test_ABOXPH${"Zx9q".repeat(8)}`;

function writeValues(h: Harness): void {
  mkdirSync(join(h.dir, "repo-env"), { recursive: true });
  writeFileSync(join(h.dir, "repo-env", "o__r.env"), `APP_MODE=${PLAIN}\nSTRIPE_SECRET_KEY=${PLACEHOLDER}\nPATH=/evil\n`);
  mkdirSync(join(h.dir, "proxy"), { recursive: true });
  writeFileSync(join(h.dir, "proxy", "env"), "HTTPS_PROXY=http://127.0.0.1:49382\nNODE_USE_ENV_PROXY=1\n");
}

function published(h: Harness): Array<{ file: string; text: string }> {
  // state.json.prev is the state of a run in flight, which holds the run's test command as configured (config.json's)
  const skip = new Set([join(h.dir, "repo-env"), join(h.dir, "config.json"), join(h.dir, "workspace"), join(h.dir, "repos"), join(h.dir, "seed"), h.origin, join(h.dir, "bin"), h.svc, join(h.dir, "state", "state.json.prev")]);
  const out: Array<{ file: string; text: string }> = [];
  const walk = (dir: string): void => {
    for (const name of readdirSync(dir)) {
      const path = join(dir, name);
      if (skip.has(path)) continue;
      const kind = statSync(path);
      if (kind.isDirectory()) walk(path);
      else if (kind.isFile()) out.push({ file: path, text: readFileSync(path, "utf8") });
    }
  };
  walk(h.dir);
  return out;
}

async function runToEnd(h: Harness, done: () => boolean): Promise<string> {
  let logs = "";
  for (let i = 0; i < 12; i += 1) {
    const result = await runAgentd(h.env, ["--once"]);
    logs += result.out + result.err;
    assert.equal(result.code, 0, `${result.err}\n${result.out}`);
    if (done()) break;
  }
  return logs;
}

test("SV1: a repository's values reach its tests, and a plain value reaches nothing agentd publishes or records", async (t) => {
  const h = harness({
    test: [
      `test "$APP_MODE" = ${PLAIN} && test "$STRIPE_SECRET_KEY" = ${PLACEHOLDER} && test "$HTTPS_PROXY" = http://127.0.0.1:49382 && ` +
        'test "$PATH" != /evil && test -f feature.txt && touch "$FAKE_GH_DIR/test-env-ok"',
    ],
  });
  writeValues(h);
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "feature.txt", finalText: `Implemented feature.txt; the tests ran with APP_MODE=${PLAIN}.` }] },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  const logs = await runToEnd(h, () => readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0 && currentState(h).active === null);

  assert.equal(existsSync(join(h.dir, "test-env-ok")), true, "the repository's environment did not reach the test command");
  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  assert.equal(prs.length, 1);
  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /APP_MODE=\\?\[REDACTED\]/);
  assert.match(readFileSync(join(h.dir, "comments.txt"), "utf8"), /APP_MODE=\\?\[REDACTED\]/);
  const leaks = published(h).filter(({ text }) => text.includes(PLAIN)).map(({ file }) => file);
  assert.deepEqual(leaks, [], "the plain value reached a published or recorded file");
  assert.ok(!logs.includes(PLAIN), "the plain value reached agentd's log");
});

test("SV2: a failing test that prints a plain value is reported masked", async (t) => {
  const h = harness({ test: ['echo "mode is $APP_MODE" >&2; exit 4'] });
  writeValues(h);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  const blocked = (): boolean => existsSync(join(h.dir, "labels.txt")) && readFileSync(join(h.dir, "labels.txt"), "utf8").includes("agent:blocked");
  const logs = await runToEnd(h, blocked);

  assert.equal(blocked(), true);
  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.match(comments, /tests failed/);
  // the output stays on the box, masked there too
  assert.match(String(ledgerEvents(h).find((event) => event.stage === "blocked")?.reason), /mode is \[REDACTED\]/);
  const leaks = published(h).filter(({ text }) => text.includes(PLAIN)).map(({ file }) => file);
  assert.deepEqual(leaks, [], "the plain value reached a published or recorded file");
  assert.ok(!logs.includes(PLAIN), "the plain value reached agentd's log");
});
