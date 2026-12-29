// The core's session text: config/session/AGENTS.md, what the agent in the person's own session reads
// about abox. Each harness's render ships it into its session folder; the headless rules never hold it.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

const REPO = join(import.meta.dirname, "..", "..");

// SESSION_TEXT_LINE and HEADLESS_LINE: the first lines that tell the two texts apart (the separation tests read them).
export const SESSION_TEXT_LINE = "# abox: the person's session";
export const HEADLESS_LINE = "# Global rules — abox headless agent";

const text = readFileSync(join(REPO, "config", "session", "AGENTS.md"), "utf8");

test("the session text has 250 words or fewer, as wc -w counts them", () => {
  const words = text.split(/\s+/).filter((w) => w !== "").length;
  assert.ok(words <= 250, `${words} words`);
});

test("the session text's first line names it, and the headless rules' first line is theirs", () => {
  assert.equal(text.split("\n")[0], SESSION_TEXT_LINE);
  const headless = readFileSync(join(REPO, "config", "agents", "AGENTS.md"), "utf8");
  assert.equal(headless.split("\n")[0], HEADLESS_LINE);
  assert.ok(!text.includes(HEADLESS_LINE));
  assert.ok(!headless.includes(SESSION_TEXT_LINE));
});
