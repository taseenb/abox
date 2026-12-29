import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { outcomeTone } from "./tones";

/** An input's, a select's or an outline button's edge must be 3:1 against what it sits on (WCAG 1.4.11), read from
 * the stylesheets. Only opaque `oklch(L C h)` is accepted: a translucent token has no contrast of its own. */

// not `?raw`: the test runner turns every stylesheet import into an empty string
const read = (...path: string[]) => readFileSync(join(import.meta.dirname, "..", ...path), "utf8");
const index = read("index.css");
const tokens = read("look", "tokens.css");

function block(text: string, header: string, where: string): string {
  const start = text.indexOf(header);
  expect(start, `${JSON.stringify(header)} block in ${where}`).toBeGreaterThanOrEqual(0);
  return text.slice(start, text.indexOf("}", start));
}

const MAPPING = block(index, ":root,\n.light,\n.dark {", "index.css");
const THEMES = { light: block(tokens, ":root,\n.light {", "look/tokens.css"), dark: block(tokens, ".dark {", "look/tokens.css") };

function declared(text: string, name: string, where: string): string {
  const match = new RegExp(`--${name}:\\s*([^;]+);`).exec(text);
  expect(match, `--${name} in ${where}`).not.toBeNull();
  return (match as RegExpExecArray)[1]?.trim() ?? "";
}

function colour(theme: keyof typeof THEMES, name: string): string {
  const value = declared(MAPPING, name, "index.css");
  const reference = /^var\(--(look-[a-z]+)\)$/.exec(value);
  return reference === null ? value : declared(THEMES[theme], reference[1] as string, `look/tokens.css (${theme})`);
}

function luminance(value: string): number {
  const match = /^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s*\)$/.exec(value);
  if (!match) throw new Error(`not an opaque oklch() colour: ${value}`);
  const [L, C, h] = [Number(match[1]), Number(match[2]), (Number(match[3]) * Math.PI) / 180];
  const a = C * Math.cos(h);
  const b = C * Math.sin(h);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const clamp = (x: number) => Math.min(1, Math.max(0, x));
  const r = clamp(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s);
  const g = clamp(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s);
  const bl = clamp(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s);
  return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
}

function contrast(a: string, b: string): number {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

describe("the contrast checker", () => {
  it("knows black on white is 21:1, and the old control border was not enough", () => {
    expect(contrast("oklch(0 0 0)", "oklch(1 0 0)")).toBeCloseTo(21, 0);
    expect(contrast("oklch(0.929 0.013 255.508)", "oklch(1 0 0)")).toBeLessThan(1.3);
  });
  it("refuses a translucent colour instead of guessing", () => {
    expect(() => luminance("oklch(1 0 0 / 16%)")).toThrow(/opaque/);
  });
  it("follows a component colour to its token in each theme", () => {
    expect(colour("light", "input")).toBe(declared(THEMES.light, "look-edge", "light"));
    expect(colour("dark", "input")).toBe(declared(THEMES.dark, "look-edge", "dark"));
    expect(colour("light", "input")).not.toBe(colour("dark", "input"));
  });
});

describe.each(["light", "dark"] as const)("control borders (%s)", (theme) => {
  it.each(["background", "card"])("--input is at least 3:1 against --%s", (surface) => {
    expect(contrast(colour(theme, "input"), colour(theme, surface))).toBeGreaterThanOrEqual(3);
  });
});

/** The charts' series: tokens, never a literal or a role's colour (a role's colour is for its role
 * only), each a graphic at 3:1 on what it is drawn on (WCAG 1.4.11); blocked in its tone's colour. */
describe("the charts' colours", () => {
  it.each(["chart-1", "chart-2", "chart-3"])("--%s is one of the tokens' neutrals or statuses", (name) => {
    expect(declared(MAPPING, name, "index.css")).toMatch(/^var\(--look-(ink|muted|edge|ok|warn|error)\)$/);
  });
  it("draws blocked in the error tone's colour, as its badge (lib/tones.ts)", () => {
    expect(outcomeTone("blocked")).toBe("error");
    expect(declared(MAPPING, "chart-3", "index.css")).toBe(declared(MAPPING, "destructive", "index.css"));
  });
  it("is declared once, for both themes: no theme block of its own", () => {
    expect(index.match(/--chart-\d:/g)).toHaveLength(3);
  });
  describe.each(["light", "dark"] as const)("%s", (theme) => {
    it.each(["chart-1", "chart-2", "chart-3"].flatMap((series) => ["background", "card"].map((surface) => [series, surface])))("--%s is at least 3:1 against --%s", (series, surface) => {
      expect(contrast(colour(theme, series), colour(theme, surface))).toBeGreaterThanOrEqual(3);
    });
  });
});

/** The main button is the ink with the page's colour for its words, as the
 * website's: the words at 4.5:1 on it in both themes. */
describe("the main button", () => {
  it("is the ink, its words the page's colour", () => {
    expect(declared(MAPPING, "primary", "index.css")).toBe("var(--look-ink)");
    expect(declared(MAPPING, "primary-foreground", "index.css")).toBe("var(--look-bg)");
  });
  it.each(["light", "dark"] as const)("has words at least 4.5:1 on it (%s)", (theme) => {
    expect(contrast(colour(theme, "primary-foreground"), colour(theme, "primary"))).toBeGreaterThanOrEqual(4.5);
  });
});
