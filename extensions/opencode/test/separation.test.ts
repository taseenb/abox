// The separation, both ways, for OpenCode: the person's session folder holds none of the headless rules,
// and no file the agents read (the config folder outside session/: opencode.jsonc, AGENTS.md, agents/, commands/,
// plugins/) holds the session text. Every render case of cli/testdata/render is read (pinned to the render byte for
// byte by render.test.ts). Claude Code's half is its own file.
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { test } from "node:test";


// the first lines that tell the two texts apart (the core's: runner/test/session-text.test.ts holds them to its files)
const SESSION_TEXT_LINE = "# abox: the person's session";
const HEADLESS_LINE = "# Global rules — abox headless agent";
// a case holds the files that differ from plain's
const CASES = join(import.meta.dirname, "..", "..", "..", "cli", "testdata", "render");

function walk(dir: string, out: Record<string, string> = {}, top = dir): Record<string, string> {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out, top);
    else out[relative(top, p)] = readFileSync(p, "utf8");
  }
  return out;
}

for (const name of readdirSync(CASES).sort()) {
  test(`separation: case ${name}: the session folder and the agents' files share no text`, () => {
    const files = walk(join(CASES, name), walk(join(CASES, "plain")));
    delete files["input.json"];
    const session = Object.keys(files).filter((f) => f.startsWith("session/"));
    const run = Object.keys(files).filter((f) => !f.startsWith("session/") && !f.startsWith("agents-home/"));
    assert.ok(session.includes("session/AGENTS.md") && run.includes("AGENTS.md") && run.includes("opencode.jsonc"));
    for (const f of session) assert.ok(!(files[f] as string).includes(HEADLESS_LINE), `${f} holds the headless rules`);
    for (const f of run) assert.ok(!(files[f] as string).includes(SESSION_TEXT_LINE), `${f} holds the session text`);
    // the session config names neither text: OpenCode reads the folder's AGENTS.md by name
    assert.ok(!(files["session/opencode.jsonc"] as string).includes("AGENTS.md"));
  });
}
