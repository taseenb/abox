import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

/**
 * A package is in the bundle when the lockfile does not mark it dev-only (plus IN_OUTPUT). The text is its own LICENSE
 * file from `node_modules`; a runtime package with no licence file stops the build. The fonts the build ships (each
 * `font-family` of `src/look/fonts.css`) follow, each with its licence from `brand/fonts/` as `brand/fonts/fonts.json`
 * names it; a face that file does not describe stops the build.
 */

const LICENSE_FILE = /^(licen[sc]e|copying)(\.|$)/i;
/** Build tools whose output is in the bundle all the same. */
const IN_OUTPUT = ["tailwindcss"];

export function runtimePackages(root) {
  const lock = JSON.parse(readFileSync(join(root, "package-lock.json"), "utf8"));
  const found = [];
  for (const [path, info] of Object.entries(lock.packages)) {
    const name = path.slice(path.lastIndexOf("node_modules/") + "node_modules/".length);
    if (path === "" || info.inBundle || ((info.dev || info.devOptional) && !IN_OUTPUT.includes(name))) continue;
    found.push({ path, name, version: info.version, license: info.license });
  }
  return found.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

export function licenseText(root) {
  const blocks = [];
  for (const pkg of runtimePackages(root)) {
    const dir = join(root, pkg.path);
    if (!existsSync(dir)) throw new Error(`${pkg.name} is in the lockfile but not installed: run npm ci`);
    const file = readdirSync(dir).find((name) => LICENSE_FILE.test(name));
    if (file === undefined) throw new Error(`${pkg.name} ${pkg.version} ships no licence file`);
    const text = readFileSync(join(dir, file), "utf8").trim();
    blocks.push(`${pkg.name} ${pkg.version} (${pkg.license ?? "see below"})\n${"-".repeat(60)}\n${text}\n`);
  }
  blocks.push(...fontBlocks(root));
  return `Third-party software in this build of the abox web UI.\nGenerated from package-lock.json and brand/fonts/fonts.json by scripts/licenses.mjs.\n\n${blocks.join("\n")}`;
}

/** The families `src/look/fonts.css` declares, in its order. */
export function shippedFonts(root) {
  const css = readFileSync(join(root, "src", "look", "fonts.css"), "utf8");
  return [...css.matchAll(/font-family:\s*"([^"]+)"/g)].map((m) => m[1]);
}

function fontBlocks(root) {
  const dir = join(root, "..", "brand", "fonts");
  const catalog = JSON.parse(readFileSync(join(dir, "fonts.json"), "utf8"));
  return shippedFonts(root).map((family) => {
    const font = catalog.families.find((f) => f.family === family);
    if (font === undefined) throw new Error(`the font ${family} (src/look/fonts.css) is not in brand/fonts/fonts.json`);
    const text = readFileSync(join(dir, font.licence), "utf8").trim();
    return `${family} font, ${font.version} (OFL-1.1)\n${"-".repeat(60)}\n${text}\n`;
  });
}
