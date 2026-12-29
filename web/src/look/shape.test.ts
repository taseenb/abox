import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * The web UI's corners are the brand's: index.css takes `--brand-radius-*` from brand/css/tokens.css
 * (imported through @brand) for the shadcn radii, so a change of the brand's shape is one edit of brand/tokens.json.
 */

const SRC = join(import.meta.dirname, "..");
const index = readFileSync(join(SRC, "index.css"), "utf8");
const brand = readFileSync(join(SRC, "..", "..", "brand", "css", "tokens.css"), "utf8");

const declared = (text: string, name: string) => new RegExp(`--${name}:\\s*([^;]+);`).exec(text)?.[1]?.trim();

describe("the web UI's shape", () => {
  it("imports the brand's tokens and its parts' classes", () => {
    expect(index).toContain('@import "@brand/css/tokens.css";');
    expect(index).toContain('@import "@brand/css/parts.css";');
    expect(index.indexOf('@import "@brand/css/tokens.css";')).toBeLessThan(index.indexOf('@import "./look/tokens.css";'));
  });

  it("takes every radius from the brand's: controls 3 px, panels and frames 4 px", () => {
    expect(declared(brand, "brand-radius-control")).toBe("3px");
    expect(declared(brand, "brand-radius-panel")).toBe("4px");
    expect(declared(brand, "brand-radius-frame")).toBe("4px");
    expect(declared(index, "radius")).toBe("var(--brand-radius-control)");
    const want: Record<string, string> = { xs: "control", sm: "control", md: "control", lg: "control", xl: "panel", "2xl": "frame" };
    for (const [size, part] of Object.entries(want)) expect(declared(index, `radius-${size}`), `--radius-${size}`).toBe(`var(--brand-radius-${part})`);
  });
});

/** The string literals of the sources (the class names live there), tests aside. */
const sources = (dir: string): string[] =>
  readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : [];
  });
const files = sources(SRC).map((file) => ({ name: relative(SRC, file), text: readFileSync(file, "utf8") }));
const literals = (text: string): string[] => text.match(/"(?:[^"\\\n]|\\.)*"|`(?:[^`\\]|\\.)*`/g) ?? [];
const text = (name: string) => files.find((file) => file.name === name)?.text ?? "";

describe("the corners in use", () => {
  it("are the brand's: no bare `rounded`, which is Tailwind's own 4 px", () => {
    const bare = files.flatMap(({ name, text }) => literals(text).filter((literal) => /(?<![\w-])rounded(?![\w-])/.test(literal)).map((literal) => `${name}: ${literal}`));
    expect(bare).toEqual([]);
  });

  it("make the floating menus, the tooltip and the box switcher panels (4 px)", () => {
    expect(text("components/ui/overlay.tsx")).toMatch(/const FLOATING = "[^"]*\brounded-xl\b/);
    expect(text("components/ui/overlay.tsx")).toMatch(/data-tooltip=""[^>]*className="[^"]*\brounded-xl\b/);
    expect(text("components/layout/box-switcher.tsx")).toMatch(/id="box-switcher"[^>]*className="[^"]*\brounded-xl\b/);
  });

  it("make a bordered block of code, and the chart's table of values, a panel (4 px)", () => {
    const blocks = files.flatMap(({ name, text }) =>
      [...text.matchAll(/<pre\b[^>]*?className=\{?(?:cn\()?"([^"]*)"/g)].map((match) => ({ name, classes: match[1] ?? "" })),
    );
    const bordered = blocks.filter(({ classes }) => /(?<![\w-])border(?![\w-])/.test(classes));
    // CodeBlock is the one (look/components.test.ts holds that)
    expect(bordered.length).toBeGreaterThanOrEqual(1);
    expect(bordered.filter(({ classes }) => !/\brounded-xl\b/.test(classes))).toEqual([]);
    expect(text("components/charts/chart-frame.tsx")).toMatch(/overflow-auto rounded-xl border/);
  });

  it("make the dialog a frame (4 px)", () => {
    expect(text("components/ui/dialog.tsx")).toMatch(/"relative w-full space-y-4 rounded-2xl\b/);
  });
});
