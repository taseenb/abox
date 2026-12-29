/**
 * The 500-line rule for agentd's sources, the extensions' and the examples': no `runner/src/**\/*.ts`,
 * `extensions/**\/*.ts` or `examples/**\/*.ts` over 500 lines. The files already over it are listed with their count:
 * one may shrink (lower its count here), never grow. An extension's tests (`extensions/ID/test/`, the author's tooling,
 * which never ships: `ext.AuthorTooling`) are not shipped code and have no bound here, as `runner/test/` has none.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, relative } from "node:path";

const ROOT = join(import.meta.dirname, "..", "..");
const LIMIT = 500;
const OVER: Record<string, number> = {
  "runner/src/agentd.ts": 739,
  "runner/src/observe/index.ts": 713,
  "runner/src/state.ts": 589,
};

// sources: the .ts files under dir; an extension's test/ (extensions/ID/test/, depth 1 below extensions/) is left out,
// and an example's (examples/NAME/test/).
function sources(dir: string, depth = 0, extensions = false): string[] {
  if (!existsSync(dir)) return [];
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === "node_modules" || (extensions && depth === 1 && entry.name === "test")) return [];
      return sources(path, depth + 1, extensions);
    }
    return entry.name.endsWith(".ts") ? [path] : [];
  });
}

// oversize: the files under root's runner/src, extensions and examples over their cap.
function oversize(root: string): string[] {
  const grown: string[] = [];
  const paths = [...sources(join(root, "runner", "src")), ...sources(join(root, "extensions"), 0, true),
    ...sources(join(root, "examples"), 0, true)];
  for (const path of paths) {
    const name = relative(root, path).split("\\").join("/");
    const lines = readFileSync(path, "utf8").split("\n").length - 1;
    const cap = OVER[name] ?? LIMIT;
    if (lines > cap) grown.push(`${name}: ${lines} lines (at most ${cap})`);
  }
  return grown;
}

test("no agentd, extension or example source is over 500 lines, and none of those already over it grows", () => {
  assert.deepEqual(oversize(ROOT), []);
});

test("an extension's or an example's tests (ID/test/) are not held to the rule; their sources are, a src/test/ too", () => {
  const root = mkdtempSync(join(tmpdir(), "abox-size-"));
  try {
    const long = "x;\n".repeat(LIMIT + 1);
    for (const name of ["extensions/demo/test/long.test.ts", "extensions/demo/src/test/long.ts", "runner/src/test/long.ts",
      "examples/demo/test/long.test.ts", "examples/demo/long.ts"]) {
      mkdirSync(join(root, name, ".."), { recursive: true });
      writeFileSync(join(root, name), long);
    }
    assert.deepEqual(oversize(root), [
      `runner/src/test/long.ts: ${LIMIT + 1} lines (at most ${LIMIT})`,
      `extensions/demo/src/test/long.ts: ${LIMIT + 1} lines (at most ${LIMIT})`,
      `examples/demo/long.ts: ${LIMIT + 1} lines (at most ${LIMIT})`,
    ]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
