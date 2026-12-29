// prerender.mjs: renders the bundle `vite build --ssr` made (dist-ssr/) into dist/index.html, the page and the head's
// title, description and social card (the PNG assets.mjs left in dist/), and into dist/404.html. It names the
// enhancement script (the build's assets/figures-HASH.js, a module from the page's own origin), adds the page's
// Content-Security-Policy, then removes the bundle. It never loads a .tsx: from brand/parts Node could not resolve
// react. The policy is a <meta> in the built page only: Vite's development server injects <style> tags, which it would
// block.
import { existsSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";

export const CSP = "default-src 'self'; base-uri 'none'; form-action 'none'";

const at = (path) => new URL(`../${path}`, import.meta.url);
const { render, head, renderMissing, missingHead } = await import(at("dist-ssr/entry-server.js").href);
let html = readFileSync(at("dist/index.html"), "utf8");
const charset = '<meta charset="UTF-8" />';
for (const marker of ["<!--head-->", "<!--page-->", "<!--figures-->", charset]) {
  if (!html.includes(marker)) throw new Error(`dist/index.html has no ${marker}`);
}
const player = readdirSync(at("dist/assets")).filter((f) => /^figures-[\w-]+\.js$/.test(f));
if (player.length !== 1) throw new Error(`dist/assets/ holds ${player.length} players, not one`);
if (!existsSync(at("dist/social-card.png"))) throw new Error("dist/ has no social-card.png");
html = html.replace(charset, `${charset}\n    <meta http-equiv="Content-Security-Policy" content="${CSP}" />`);
const missing = html.replace("<!--head-->", missingHead).replace("<!--figures-->\n", "").replace("<!--page-->", renderMissing);
html = html
  .replace("<!--head-->", () => head("/social-card.png"))
  .replace("<!--figures-->", () => `    <script type="module" src="/assets/${player[0]}"></script>`)
  .replace("<!--page-->", () => render()); // functions: a "$&" or "$'" in the page is text, not a replacement pattern
writeFileSync(at("dist/index.html"), html);
writeFileSync(at("dist/404.html"), missing);
rmSync(at("dist-ssr"), { recursive: true, force: true });
console.log("prerender: dist/index.html, dist/404.html");
