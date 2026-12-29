// site-check.mjs DIR: abox's joined site (scripts/site.sh) is whole: every link, picture, script and style of every page
// has its file, in its own part or the other; the parts link each other; no address is a placeholder or another host's
// where the page loads it; and the files that GitHub Pages and the link previews read are there.
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const dir = process.argv[2];
const { siteUrl } = JSON.parse(readFileSync(fileURLToPath(new URL("../website/site.config.json", import.meta.url)), "utf8"));
const bad = new Set();
const files = readdirSync(dir, { recursive: true }).filter((file) => statSync(join(dir, file)).isFile());
const has = new Set(files);

/** Whether GitHub Pages has something at a path of the site. */
const served = (path) => {
  const file = decodeURIComponent(path).replace(/^\//, "");
  return file === "" || file.endsWith("/") ? has.has(`${file}index.html`) : has.has(file) || has.has(`${file}/index.html`);
};
const ids = new Map();
const idsOf = (file) => {
  if (!ids.has(file)) ids.set(file, new Set([...readFileSync(join(dir, file), "utf8").matchAll(/\sid="([^"]+)"/g)].map((m) => m[1])));
  return ids.get(file);
};

let links = 0;
for (const file of files.filter((one) => one.endsWith(".html"))) {
  const html = readFileSync(join(dir, file), "utf8");
  const page = `${siteUrl}/${file.replace(/index\.html$/, "")}`;
  const targets = [...html.matchAll(/\s(href|src|srcset)="([^"]*)"/g)].map(([, kind, to]) => [kind, to.replaceAll("&amp;", "&")]);
  for (const [kind, to] of targets) {
    if (/^(mailto|data):/.test(to)) continue;
    if (!URL.canParse(to, page)) {
      bad.add(`${file}: ${to} is no address`);
      continue;
    }
    const url = new URL(to, page);
    if (url.origin !== siteUrl) {
      if (kind !== "href") bad.add(`${file} loads ${to}`);
      continue;
    }
    links++;
    if (!served(url.pathname)) bad.add(`${file}: nothing is at ${to}`);
    else if (url.hash && (url.pathname.endsWith("/") || url.pathname.endsWith(".html"))) {
      const target = url.pathname.endsWith("/") ? `${url.pathname}index.html` : url.pathname;
      if (!idsOf(target.replace(/^\//, "")).has(decodeURIComponent(url.hash.slice(1)))) bad.add(`${file}: ${to} has no such place`);
    }
  }
}
for (const file of files.filter((one) => /\.(html|xml|txt|md|json)$/.test(one))) {
  if (/abox\.invalid/.test(readFileSync(join(dir, file), "utf8"))) bad.add(`${file} has the placeholder abox.invalid`);
}
const home = readFileSync(join(dir, "index.html"), "utf8");
if (!home.includes('href="/docs/"')) bad.add("the website does not link the docs");
if (!readFileSync(join(dir, "docs", "index.html"), "utf8").includes('<a href="/" ')) bad.add("the docs do not link the website");
if (/<meta name="robots" content="noindex"/.test(home)) bad.add("the website asks search engines to leave it out");
for (const file of ["404.html", ".nojekyll", "CNAME", "robots.txt", "build.json", "docs/sitemap-index.xml", "docs/llms.txt"]) {
  if (!existsSync(join(dir, file))) bad.add(`no ${file}`);
}
// the link preview: a whole address, and the picture is a PNG of 1200 by 630
const card = /<meta property="og:image" content="([^"]+)"/.exec(home)?.[1];
const picture = card?.startsWith(`${siteUrl}/`) ? join(dir, card.slice(siteUrl.length + 1)) : undefined;
if (!picture || !existsSync(picture)) bad.add(`the link preview's picture, ${card}, is not of the site`);
else {
  const png = readFileSync(picture);
  if (png.toString("latin1", 1, 4) !== "PNG" || png.readUInt32BE(16) !== 1200 || png.readUInt32BE(20) !== 630) bad.add(`${card} is not a PNG of 1200 by 630`);
}
const bytes = files.reduce((sum, file) => sum + statSync(join(dir, file)).size, 0);
if (bytes > 100_000_000) bad.add(`the site is ${bytes} bytes, over 100 MB`);
if (bad.size) {
  console.error([...bad].slice(0, 40).join("\n"));
  process.exit(1);
}
console.log(`site: ${files.length} files, ${(bytes / 1e6).toFixed(1)} MB; ${links} links between them resolve`);
