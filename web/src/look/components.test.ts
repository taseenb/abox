import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * The views on the shared components: where the kit draws a thing, a view takes the kit's and does not
 * write its own copy of the classes, so a change of the look is one edit.
 */

const SRC = join(import.meta.dirname, "..");
const files = readdirSync(SRC, { withFileTypes: true, recursive: true })
  .filter((entry) => entry.isFile() && /\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name))
  .map((entry) => {
    const path = join(entry.parentPath, entry.name);
    return { name: relative(SRC, path), text: readFileSync(path, "utf8") };
  });
const holding = (pattern: RegExp) => files.filter(({ text }) => pattern.test(text)).map(({ name }) => name);

describe("the views on the shared components", () => {
  it("draw a log's lines in LogPane alone", () => {
    expect(holding(/\bh-pane min-h-64 overflow-auto py-1 font-mono\b/)).toEqual(["components/ui/code.tsx"]);
  });

  it("draw a bordered block of code with CodeBlock alone", () => {
    const bordered = files.flatMap(({ name, text }) =>
      [...text.matchAll(/<pre\b[^>]*?className=\{?(?:cn\()?"([^"]*)"/g)].filter((match) => /(?<![\w-])border(?![\w-])/.test(match[1] ?? "")).map(() => name),
    );
    expect(bordered).toEqual(["components/ui/code.tsx"]);
  });

  it("put code on one ground, the raised one: no faint ground on a block of code or a read-only text", () => {
    const faint = files.flatMap(({ name, text }) =>
      [...text.matchAll(/<(?:pre|Textarea)\b[^>]*?className=\{?(?:cn\()?"([^"]*)"/g)].filter((match) => /\bbg-muted\/\d+/.test(match[1] ?? "")).map(() => name),
    );
    expect(faint).toEqual([]);
    expect(files.find(({ name }) => name === "components/ui/fields.tsx")?.text).toMatch(/function Textarea[^]*?"[^"]*\bread-only:bg-muted\b/);
  });

  it("draw an icon-only button with IconButton", () => {
    expect(holding(/<Button\b[^>]*\bsize="icon/).filter((name) => !name.startsWith("components/ui/"))).toEqual([]);
  });

  it("draw a list of rows with List, ordered or not", () => {
    // in a class string, not a comment's mention
    expect(holding(/"[^"\n]*(?<![\w-])kit-list(?![\w-])[^"\n]*"/)).toEqual(["components/ui/list.tsx"]);
  });

  it("draw a bordered block with kit-bordered, but for the box switcher's panel and the look's theme panels", () => {
    const kit = ["components/ui/", "components/charts/", "components/look/"];
    const own = holding(/\brounded-xl border\b/).filter((name) => !kit.some((dir) => name.startsWith(dir)));
    expect(own.sort()).toEqual(["components/layout/box-switcher.tsx", "views/look.tsx"]);
  });
});
