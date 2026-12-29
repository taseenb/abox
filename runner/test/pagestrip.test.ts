import assert from "node:assert/strict";
import { stripTypeScriptTypes } from "node:module";
import { test } from "node:test";

// The guard of the page kit: the engine strips a page's .ts with the box's Node through
// module.stripTypeScriptTypes, still experimental on Node 26 (ext.PageStripJS, cli/internal/ext/pages.go). This fails
// when Node changes what that script relies on: the function, strip mode's output (types become spaces, so lines and
// columns stay), the refusal of syntax that is not erasable, and the error's stack (":LINE", the line, a caret).

test("stripTypeScriptTypes strips to the expected text and keeps the positions", () => {
  assert.equal(typeof stripTypeScriptTypes, "function");
  const source = 'import type { X } from "./x.ts";\nconst n: number = 1;\nexport function f(a: string): void {}\n';
  assert.equal(stripTypeScriptTypes(source, { mode: "strip" }),
    '                                \nconst n         = 1;\nexport function f(a        )       {}\n');
});

test("a non-erasable enum is refused, the error's stack locating it", () => {
  for (const [source, code, line, column] of [
    ["const a = 1;\n\nenum E { A }\n", "ERR_UNSUPPORTED_TYPESCRIPT_SYNTAX", "3", 1],
    ["const a = 1;\nlet b = <<;\n", "ERR_INVALID_TYPESCRIPT_SYNTAX", "2", 11],
  ] as const) {
    assert.throws(() => stripTypeScriptTypes(source, { mode: "strip" }), (error: Error & { code?: string }) => {
      assert.equal(error.code, code);
      const lines = String(error.stack).split("\n");
      assert.equal(lines[0], `:${line}`);
      const caret = lines.findIndex((t, i) => i > 0 && /^\s*\^+\s*$/.test(t));
      assert.ok(caret > 1, String(error.stack));
      assert.equal((lines[caret] ?? "").indexOf("^") + 1, column);
      return true;
    });
  }
});
