import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * The focus and the motion. The focus is the ink: every element's outline is the ring colour (--look-focus), drawn 2 px wide on keyboard focus, and only a
 * container that script focuses may turn it off. Motion is CSS only and stops under prefers-reduced-motion.
 */

const SRC = join(import.meta.dirname, "..");
const index = readFileSync(join(SRC, "index.css"), "utf8");

const sources = (dir: string): string[] =>
  readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : [];
  });
const files = sources(SRC).map((file) => ({ name: relative(SRC, file), text: readFileSync(file, "utf8") }));

describe("the focus ring", () => {
  it("is the ring colour on every element, drawn on keyboard focus", () => {
    expect(index).toContain("--ring: var(--look-focus);");
    expect(index).toMatch(/\* \{\s*@apply border-border outline-ring;\s*\}/);
    expect(index).toMatch(/:focus-visible \{\s*@apply outline-2 outline-offset-2;\s*\}/);
  });

  it("is turned off only on the containers that script focuses (the page's main, a dialog's and a sheet's panel), never on a control", () => {
    const off = files.flatMap(({ name, text }) => [...text.matchAll(/outline-none(?![\w-])/g)].map(() => name));
    expect(off.sort()).toEqual(["components/layout/app-shell.tsx", "components/ui/dialog.tsx", "components/ui/sheet.tsx"]);
  });

  it("is drawn inside a menu item's edge, so the menu's panel does not cut it", () => {
    const overlay = files.find(({ name }) => name === "components/ui/overlay.tsx")?.text ?? "";
    expect(overlay).toContain("focus-visible:-outline-offset-2");
  });
});

describe("motion", () => {
  it("stops under prefers-reduced-motion: every animation and transition, whatever sets it", () => {
    const block = /@media \(prefers-reduced-motion: reduce\) \{([\s\S]*?)\n\}/.exec(index)?.[1] ?? "";
    expect(block).toMatch(/\*,\s*::before,\s*::after \{/);
    for (const rule of ["animation-duration: 0.01ms !important;", "animation-iteration-count: 1 !important;", "transition-duration: 0.01ms !important;", "scroll-behavior: auto !important;"]) {
      expect(block).toContain(rule);
    }
  });

  it("stops what only decorates when the motion switch is off: the breath and the loader's cell", () => {
    expect(index).toMatch(/html\[data-motion="off"\] :is\(\.animate-breath, \.animate-cell\) \{\s*animation: none;\s*\}/);
  });

  it("has the brand's movements only (the breath and the loader's cell), with the skeleton's pulse", () => {
    expect([...index.matchAll(/@keyframes ([\w-]+)/g)].map((match) => match[1]).sort()).toEqual(["breath", "cell"]);
    const used = new Set(files.flatMap(({ text }) => [...text.matchAll(/(?<![\w-])animate-([a-z-]+)/g)].map((match) => match[1])));
    expect([...used].sort()).toEqual(["breath", "cell", "pulse"]);
    expect(files.filter(({ text }) => /(?<![\w-])animate-\[/.test(text)).map(({ name }) => name)).toEqual([]);
  });
});
