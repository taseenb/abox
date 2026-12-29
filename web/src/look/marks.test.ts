import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * The favicon is the brand's: brand/marks/gen/favicon.svg, the dark badge, as a data: URI in index.html
 * (web/dist may name only /assets/ files and data: icons). Equal to the file once its comment is dropped and the
 * whitespace between its tags collapsed.
 */

const WEB = join(import.meta.dirname, "..", "..");
const normalised = (svg: string) => svg.replace(/<!--[\s\S]*?-->/g, "").replace(/>\s+</g, "><").trim();

describe("the favicon", () => {
  it("is brand/marks/gen/favicon.svg", () => {
    const html = readFileSync(join(WEB, "index.html"), "utf8");
    const icons = [...html.matchAll(/<link rel="icon" href="([^"]+)"/g)].map((m) => m[1] as string);
    expect(icons).toHaveLength(1);
    const prefix = "data:image/svg+xml,";
    expect((icons[0] as string).startsWith(prefix)).toBe(true);
    const svg = decodeURIComponent((icons[0] as string).slice(prefix.length));
    expect(svg).toBe(normalised(readFileSync(join(WEB, "..", "brand", "marks", "gen", "favicon.svg"), "utf8")));
  });
});
