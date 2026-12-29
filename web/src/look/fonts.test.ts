import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * The web UI's faces (look/fonts.css) are the brand's (brand/css/fonts.css, generated from
 * brand/fonts/fonts.json): each block equal but its url(), which names the same file through @brand. Geist Mono, the brand's
 * display face, sets only code here. index.css names them first in the font stacks.
 */

const SRC = join(import.meta.dirname, "..");
const read = (...path: string[]) => readFileSync(join(SRC, ...path), "utf8");
const ours = read("look", "fonts.css");
const brands = read("..", "..", "brand", "css", "fonts.css");

/** The `@font-face` blocks of a stylesheet by family, each with its url() taken out and the file it names. */
function faces(css: string): Map<string, { body: string; file: string }> {
  const found = new Map<string, { body: string; file: string }>();
  for (const [, body] of css.matchAll(/@font-face\s*\{([^}]*)\}/g)) {
    const family = /font-family:\s*"([^"]+)"/.exec(body as string)?.[1];
    const url = /url\("([^"]+)"\)/.exec(body as string)?.[1];
    expect(family, "a face names its family").toBeDefined();
    expect(url, `${family} names its file`).toBeDefined();
    found.set(family as string, { body: (body as string).replace(/url\("[^"]+"\)/, "url()").trim(), file: (url as string).replace(/^.*\//, "") });
  }
  return found;
}

describe("the web UI's fonts", () => {
  const web = faces(ours);
  const brand = faces(brands);

  it("are Geist and Geist Mono", () => {
    expect([...web.keys()]).toEqual(["Geist", "Geist Mono"]);
  });

  it("are the brand's faces, each through @brand", () => {
    for (const [family, face] of web) {
      expect(brand.get(family), `${family} in brand/css/fonts.css`).toEqual(face);
      expect(ours).toContain(`url("@brand/fonts/${face.file}")`);
    }
  });

  it("come first in index.css's font stacks", () => {
    const index = read("index.css");
    expect(index).toContain('@import "./look/fonts.css";');
    expect(/--font-sans:\s*"Geist",/.test(index), "--font-sans starts with Geist").toBe(true);
    expect(/--font-mono:\s*"Geist Mono",/.test(index), "--font-mono starts with Geist Mono").toBe(true);
  });
});

/** Code reads as typed: Geist Mono's ligatures off in code, pre, kbd, samp and the mono utility, as the
 * website (website/src/styles.css) and the docs site (site/src/styles/fonts.css) have them. */
describe("the code face", () => {
  it("draws no ligature: != and -> stay two characters", () => {
    const index = read("index.css");
    expect(index).toMatch(/code,\s*pre,\s*kbd,\s*samp,\s*\.font-mono\s*\{\s*font-variant-ligatures:\s*none;\s*\}/);
  });
});
