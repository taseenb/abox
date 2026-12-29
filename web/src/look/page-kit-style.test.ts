import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * The extension page kit's stylesheet (web/public/kit/abox.css) on the brand, behind its names: every
 * class and variable keeps its name, and the corners, the sizes and the main button follow the web UI's. A kit page
 * cannot import the brand's CSS (its sandboxed origin loads /kit/ only), so the kit carries the brand's radii as its
 * own variables and this test holds them equal.
 */

const SRC = join(import.meta.dirname, "..");
const kit = readFileSync(join(SRC, "..", "public", "kit", "abox.css"), "utf8");
const brand = readFileSync(join(SRC, "..", "..", "brand", "css", "tokens.css"), "utf8");
const declared = (text: string, name: string) => new RegExp(`--${name}:\\s*([^;]+);`).exec(text)?.[1]?.trim();
/** The stylesheet without its comments and without the :root block that defines the variables. */
const rules = kit.replace(/\/\*[\s\S]*?\*\//g, "").replace(/:root\s*\{[^}]*\}/, "");

describe("the page kit's stylesheet", () => {
  it("carries the brand's three corners: a control 3 px, a panel and a frame 4 px", () => {
    for (const [own, part] of [
      ["abox-radius", "control"],
      ["abox-radius-panel", "panel"],
      ["abox-radius-frame", "frame"],
    ] as const) {
      expect(declared(kit, own), `--${own}`).toBe(declared(brand, `brand-radius-${part}`));
    }
  });

  it("rounds every corner with one of them, never a literal", () => {
    const corners = [...rules.matchAll(/border-radius:\s*([^;]+);/g)].map((match) => match[1]?.trim());
    expect(corners.length).toBeGreaterThanOrEqual(10);
    expect(corners.filter((value) => !/^var\(--abox-radius(?:-panel|-frame)?\)$/.test(value ?? ""))).toEqual([]);
  });

  it("makes the bordered blocks panels: a panel, a surface, a list, a description list, a command, an empty state", () => {
    for (const selector of [".panel", ".surface", ".list", ".dl", ".command", ".empty"]) {
      const block = new RegExp(`(?:^|\\n)${selector.replace(".", "\\.")} \\{([^}]*)\\}`).exec(rules)?.[1] ?? "";
      expect(block, selector).toContain("border-radius: var(--abox-radius-panel);");
    }
  });

  it("sizes its text on the scale's variables only (12, 13, 14, 16, 20, 24 px)", () => {
    const sizes = [...rules.matchAll(/font-size:\s*([^;]+);/g)].map((match) => match[1]?.trim());
    expect(sizes.length).toBeGreaterThanOrEqual(10);
    expect(sizes.filter((value) => !/^var\(--abox-text-(?:label|meta|body|title|heading|page)\)$/.test(value ?? ""))).toEqual([]);
  });

  it("draws the main button in the ink, its words in the page's colour, as the web UI's", () => {
    const primary = /button\.primary \{([^}]*)\}/.exec(rules)?.[1] ?? "";
    expect(primary).toContain("background: var(--look-ink);");
    expect(primary).toContain("border-color: var(--look-ink);");
    expect(primary).toContain("color: var(--look-bg);");
  });
});
