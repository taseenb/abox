// The opencode extension's smoke export: a candidate configuration (render's files) is refused before the
// core swaps it in when opencode.jsonc fails the pinned schema or loses the keys abox manages; the load by the
// installed binary runs a private copy without plugins/ or package.json, in a throwaway home.
import assert from "node:assert/strict";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { smoke } from "../main.ts";

const REPO = join(import.meta.dirname, "..", "..", "..");
const GOOD = readFileSync(join(REPO, "cli", "testdata", "render", "plain", "opencode.jsonc"), "utf8");
const DIR = "/etc/abox/opencode";

const ask = (config: string, more: Record<string, string> = {}, tree = REPO, load = false) =>
  smoke({ files: { "opencode.jsonc": config, ...more }, config_dir: DIR, tree, load });

test("a rendered configuration passes: the schema line is its note", async () => {
  assert.deepEqual(await ask(GOOD), { problems: [], notes: [`valid: ${DIR}/opencode.jsonc (OpenCode v2 schema)`] });
});

test("a candidate the pinned schema refuses fails, with the validator's lines", async () => {
  const bad = GOOD.replace(/"share": "disabled"/, '"share": 7');
  const r = await ask(bad);
  assert.equal(r.problems[0], `${DIR}/opencode.jsonc: schema validation failed`);
  assert.ok(r.problems.some((l) => l.startsWith("  share: ")), r.problems.join("\n"));
  assert.deepEqual((await ask("{ not json")).problems.length > 0, true);
});

test("the keys abox manages: share and update, the permissions and policies (past a schema that allows all)", async () => {
  const ext = mkdtempSync(join(tmpdir(), "smoke-ext-"));
  mkdirSync(join(ext, "config"));
  writeFileSync(join(ext, "config", "opencode.schema.json"), "{}");
  const loose = (config: string) => smoke({ files: { "opencode.jsonc": config }, config_dir: DIR, tree: REPO, ext });
  try {
    assert.deepEqual((await loose(GOOD.replace('"share": "disabled"', '"share": "manual"'))).problems,
      [`${DIR}/opencode.jsonc: must set share=disabled and update=disable`]);
    assert.deepEqual((await loose(GOOD.replace('"policies": [', '"policies": [], "unused": ['))).problems,
      [`${DIR}/opencode.jsonc: the managed permissions/policies are missing`]);
  } finally {
    rmSync(ext, { recursive: true, force: true });
  }
  assert.deepEqual((await smoke({ files: {}, config_dir: DIR, tree: REPO })).problems, [`${DIR}/opencode.jsonc: the render has no opencode.jsonc`]);
});

test("the load runs the tree's v2 binary on a copy without plugins, in a private home; a failed load refuses", async () => {
  const tree = mkdtempSync(join(tmpdir(), "smoke-tree-"));
  try {
    mkdirSync(join(tree, "runner"), { recursive: true });
    // the validator is the repository's runner's
    symlinkSync(join(REPO, "runner", "src"), join(tree, "runner", "src"));
    symlinkSync(join(REPO, "runner", "node_modules"), join(tree, "runner", "node_modules"));
    const bin = join(tree, "opencode", "bin", "opencode");
    mkdirSync(join(tree, "opencode", "bin"), { recursive: true });
    const seen = join(tree, "seen");
    writeFileSync(bin, `#!/bin/sh
if [ "$1" = --version ]; then echo "opencode v2.4.1"; exit 0; fi
{ echo "pwd=$(pwd) home=$HOME dir=$OPENCODE_CONFIG_DIR project=$OPENCODE_DISABLE_PROJECT_CONFIG"; cd "$OPENCODE_CONFIG_DIR" && find . -type f | sort; } > ${seen}
[ -f "$OPENCODE_CONFIG_DIR/fail" ] && { echo "boom"; exit 3; }
[ -f "$OPENCODE_CONFIG_DIR/loud" ] && { echo 'bad provider: "apiKey": "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"'; i=0; while [ $i -lt 200 ]; do echo "line $i"; i=$((i+1)); done; exit 3; }
exit 0
`);
    chmodSync(bin, 0o755);
    const ok = await ask(GOOD, { "AGENTS.md": "rules\n", "plugins/x.js": "x\n", "package.json": "{}" }, tree, true);
    assert.deepEqual(ok.problems, []);
    assert.equal(ok.notes.at(-1), "OpenCode load smoke OK (opencode.jsonc)");
    const lines = readFileSync(seen, "utf8").trim().split("\n");
    const head = /^pwd=(\S+) home=(\S+) dir=(\S+) project=1$/.exec(lines[0] ?? "");
    assert.ok(head?.[1] && head[2] && head[1].replace(/^\/private/, "") === head[2].replace(/^\/private/, "") && head[3] === `${head[2]}/opencode`, lines[0] ?? "");
    assert.deepEqual(lines.slice(1), ["./AGENTS.md", "./opencode.jsonc"]);
    const bad = await ask(GOOD, { fail: "" }, tree, true);
    assert.deepEqual(bad.problems, [`OpenCode could not load ${DIR}/opencode.jsonc:`, "boom"]);
    // the quoted output is masked and capped (40 lines, 4 KiB)
    const loud = await ask(GOOD, { loud: "" }, tree, true);
    const text = loud.problems.join("\n");
    assert.ok(!text.includes("abcdefghijklmnopqrstuvwxyz0123456789"), text);
    assert.ok(text.includes("[MASKED]"), text);
    assert.ok(loud.problems.length <= 42 && text.length <= 4300, `${loud.problems.length} lines, ${text.length} bytes`);
    assert.match(loud.problems.at(-1) ?? "", /^\[\d+ more lines\]$/);
  } finally {
    rmSync(tree, { recursive: true, force: true });
  }
});
