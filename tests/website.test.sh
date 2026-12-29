#!/usr/bin/env bash
# The website (website/): it builds clean, and the page in dist/ keeps its rules. bash tests/website.test.sh
#   the page     links that work, nothing from another origin, its size limits, readable without JavaScript, the theme
#                before the first paint, the social card, no headline that strands a word
#   the figures  as brand/atlas draws them, with their captions; the player stops off screen, in a hidden tab and under
#                reduced motion
#   the facts    commands, limits, systems and the release are the code's; no word of words.deny
# Each check has a planted fault that it must find. Needs node 24 or later, npm, jq and Go (it builds the client to read
# its commands; ABOX_TEST_DIST_PREBUILT=1 takes dist/'s).
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WEBSITE="$REPO/website"
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"

[[ -f "$WEBSITE/package.json" && -f "$WEBSITE/package-lock.json" ]] || fail "no website/ (package.json and package-lock.json)"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-website-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
# shellcheck source=tests/lib/commands.sh
. "$REPO/tests/lib/commands.sh"

cd "$WEBSITE"
bounded 180 "website npm ci" npm ci --prefer-offline --no-audit --no-fund --loglevel=error >/dev/null || fail "npm ci failed"
bounded 180 "website build" npm run build >"$TMP/build.log" 2>&1 || { tail -n 30 "$TMP/build.log" >&2; fail "the website does not build"; }
ok "npm ci and the build (assets.mjs, tsc, vite, the prerender) exit 0"
DIST="$WEBSITE/dist"
exists "$DIST/index.html" "$DIST/favicon.svg"
missing "$WEBSITE/dist-ssr"

# check_dist DIR: the page's rules over a built dist/ (a copy, for the planted faults); prints what breaks them
check_dist() {
  node - "$1" "$WEBSITE/site.config.json" <<'JS'
const { readFileSync, readdirSync, statSync, existsSync } = require("node:fs");
const { join, extname } = require("node:path");
const [dist, configPath] = process.argv.slice(2);
const bad = [];
const html = readFileSync(join(dist, "index.html"), "utf8");
const files = (dir) => readdirSync(dir).flatMap((f) => statSync(join(dir, f)).isDirectory() ? files(join(dir, f)) : [join(dir, f)]);
const foreign = (u) => /^[a-z][a-z0-9+.-]*:/i.test(u) || u.startsWith("//");

// the links: an in-page link has its target; any other is the configuration's, or the site's own licences
const ids = new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((m) => m[1]));
const config = existsSync(configPath) ? JSON.parse(readFileSync(configPath, "utf8")) : { menu: [] };
const allowed = new Set(config.menu.map((m) => m.href).filter(Boolean));
for (const [, href] of html.matchAll(/<a\b[^>]*\shref="([^"]*)"/g)) {
  if (href.startsWith("#")) { if (!ids.has(href.slice(1))) bad.push(`the link ${href} has no target`); }
  else if (!allowed.has(href) && !/^\/licenses\/OFL-[a-z-]+\.txt$/.test(href)) bad.push(`the link ${href} is not in site.config.json`);
}

// the origin: no request leaves the site
for (const file of files(dist).filter((f) => [".html", ".css", ".js"].includes(extname(f)))) {
  const text = readFileSync(file, "utf8"), name = file.slice(dist.length + 1);
  const urls = [
    ...[...text.matchAll(/<(?:img|script|source|iframe|link(?! rel="canonical"))\b[^>]*?\s(?:src|href|srcset)="([^"]*)"/g)].map((m) => m[1]),
    ...[...text.matchAll(/url\(\s*["']?([^)"']*)/g)].map((m) => m[1]),
    ...[...text.matchAll(/@import\s+(?:url\()?\s*["']?([^"');]*)/g)].map((m) => m[1]),
    ...[...text.matchAll(/fetch\(\s*["'`]([^"'`]*)/g)].map((m) => m[1]),
  ];
  for (const u of urls) if (foreign(u)) bad.push(`${name} loads ${u}`);
  if (/<iframe\b/.test(text)) bad.push(`${name} has an iframe`);
}
for (const file of files(dist).filter((f) => [".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif"].includes(extname(f).toLowerCase()) && f !== join(dist, "social-card.png"))) {
  bad.push(`${file.slice(dist.length + 1)} is a raster: every picture is a drawing`);
}
if (!html.includes(`<meta http-equiv="Content-Security-Policy" content="default-src 'self'; base-uri 'none'; form-action 'none'" />`)) bad.push("no CSP <meta>");
if (/\sstyle="/.test(html)) bad.push("index.html has a style attribute, which the CSP blocks");
if (/<style\b/.test(html)) bad.push("index.html has an inline <style>");
for (const [, attrs] of html.matchAll(/<script\b([^>]*)>/g)) if (!/\ssrc="/.test(attrs)) bad.push("index.html has an inline <script>");

// the weight: the first load (the HTML, its stylesheets and scripts, the fonts they name, the hero's drawing), no React.
// The figures' player is a module: it runs after the first paint and has its own limit
const own = (u) => join(dist, u.replace(/^\//, ""));
const css = [...html.matchAll(/<link\b[^>]*rel="stylesheet"[^>]*href="([^"]+)"/g)].map((m) => own(m[1]));
const js = [...html.matchAll(/<script\b[^>]*\ssrc="([^"]+)"/g)].map((m) => own(m[1]));
const fonts = css.flatMap((f) => [...readFileSync(f, "utf8").matchAll(/url\(\s*["']?([^)"']*\.woff2)/g)])
  .map((m) => m[1]).filter((u) => !foreign(u)).map(own); // a foreign one is the origin rule's
const player = js.filter((f) => /\/assets\/figures-[\w-]+\.js$/.test(f));
const hero = join(dist, "figures", "hero-wide-dark.svg");
if (!existsSync(hero)) bad.push("no drawing of the hero in dist/");
const load = [join(dist, "index.html"), ...css, ...js.filter((f) => !player.includes(f)), ...new Set(fonts), hero].filter((f) => existsSync(f)).reduce((n, f) => n + statSync(f).size, 0);
if (load > 250 * 1024) bad.push(`the first load is ${load} bytes, over 250 kB`);
const page = statSync(join(dist, "index.html")).size;
if (page > 80 * 1024) bad.push(`index.html is ${page} bytes, over 80 kB`);
let script = 0;
if (player.length !== 1 || !/<script type="module" src="\/assets\/figures-[\w-]+\.js"><\/script>/.test(html)) bad.push("index.html names no player as a module");
else if ((script = statSync(player[0]).size) > 112_000) bad.push(`the figures' player is ${script} bytes, over 112 kB`);
for (const file of files(dist).filter((f) => extname(f) === ".js" || extname(f) === ".html")) {
  if (/react-dom|Symbol\.for\("react\./.test(readFileSync(file, "utf8"))) bad.push(`${file.slice(dist.length + 1)} holds React`);
}
console.log(`load=${load} page=${page} script=${script}`);
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
JS
}
out=$(check_dist "$DIST") || fail "dist/ breaks the page's rules"
ok "the links resolve, nothing loads from another origin, no raster, the CSP holds; bytes: ${out//=/ }"

# check_player DIR: the figures' player, run with a fake page, keeps its guards: a figure is drawn over its still at
# once and moves only on screen, in a tab that is shown, with no reduced motion (turned on or off during the visit too)
# and while its button does not pause it; the step that plays is marked, and a press on a step goes to it
check_player() {
  node - "$1" <<'JS'
const { readFileSync, readdirSync } = require("node:fs");
const { join } = require("node:path");
const vm = require("node:vm");
const assets = join(process.argv[2], "assets");
const code = readFileSync(join(assets, readdirSync(assets).find((f) => /^figures-[\w-]+\.js$/.test(f))), "utf8");
const events = (o) => Object.assign(o, { on: {}, addEventListener(t, f) { (o.on[t] ??= []).push(f); }, removeEventListener() {}, fire(t, e = {}) { (o.on[t] ?? []).forEach((f) => f(e)); } });
class El {
  constructor(tag) {
    events(this);
    Object.assign(this, { tag, children: [], attrs: {}, dataset: {}, style: {}, className: "", textContent: "", clientHeight: 400, scrolled: 0 });
    const names = new Set();
    this.classList = { add: (n) => names.add(n), remove: (n) => names.delete(n), contains: (n) => names.has(n), toggle: (n, on) => (on ? names.add(n) : names.delete(n)) };
  }
  get firstElementChild() { return this.children[0]; }
  append(...more) { for (const one of more) { if (one instanceof El) one.parent = this; this.children.push(one); } }
  prepend(...more) { this.children.unshift(...more); }
  replaceChildren(...more) { this.children = []; this.append(...more); }
  insertAdjacentHTML() {}
  replaceWith(other) { const at = this.parent.children.indexOf(this); other.parent = this.parent; this.parent.children[at] = other; }
  setAttribute(n, v) { this.attrs[n] = v; }
  removeAttribute(n) { delete this.attrs[n]; }
  getBoundingClientRect() { return { left: 0, top: 0, width: 640, height: 400 }; }
  scrollIntoView() { this.scrolled++; }
  getContext() {
    // what is drawn: the points of the last picture
    const ink = { clearRect: () => { this.ink = ""; }, lineTo: (x, y) => { this.ink += `${x},${y} `; } };
    return new Proxy(ink, { get: (t, k) => (k in t ? t[k] : () => ({ addColorStop() {} })), set: (t, k, v) => ((t[k] = v), true) });
  }
}
const page = ({ reduced = false } = {}) => {
  const still = events({ matches: reduced });
  const frames = new Map();
  let [id, now] = [0, 0];
  const hosts = ["hero", "how"].map((name) => Object.assign(new El("div"), { dataset: { plays: name } }));
  const list = Object.assign(new El("ol"), { dataset: { steps: "Show step" } });
  for (let n = 1; n <= 6; n++) {
    const [li, number] = [new El("li"), Object.assign(new El("span"), { textContent: String(n) })];
    li.append(number);
    list.append(li);
  }
  const views = [];
  const document = events({ hidden: false, documentElement: new El("html"), createElement: (tag) => new El(tag), querySelector: () => list, querySelectorAll: () => hosts });
  vm.runInNewContext(code, {
    document, devicePixelRatio: 1, performance, AbortController, Path2D: class {},
    matchMedia: (q) => (q.includes("prefers-reduced-motion") ? still : events({ matches: false })),
    getComputedStyle: () => ({ getPropertyValue: (n) => (n === "--look-bg" ? "#fff" : "#111") }),
    ResizeObserver: class { constructor(f) { this.f = f; } observe() { this.f(); } disconnect() {} },
    IntersectionObserver: class { constructor(f) { this.f = f; } observe(host) { views.push({ host, see: (on) => this.f([{ target: host, isIntersecting: on }]) }); } disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    requestAnimationFrame: (f) => (frames.set(++id, f), id),
    cancelAnimationFrame: (n) => frames.delete(n),
  });
  const said = (one) => (one instanceof El ? one.textContent + one.children.map(said).join(" ") : one);
  const words = (host) => host.children.find((one) => one.className === "atlas-words")?.children.filter((one) => !one.hidden).map((one) => said(one) + one.style.cssText).join("|") + host.children[0].ink;
  return {
    frames, hosts, list, still, words,
    // a second of frames
    run: () => { for (let n = 0; n < 30; n++) { now += 34; const due = [...frames.values()]; frames.clear(); due.forEach((f) => f(now)); } },
    see: (n, on) => views.filter((one) => one.host === hosts[n]).forEach((one) => one.see(on)),
    flip: (on) => { still.matches = on; still.fire("change"); },
    show: (on) => { document.hidden = !on; document.fire("visibilitychange"); },
    button: (n) => hosts[n].children.find((one) => /atlas-pause/.test(one.className)),
    current: () => list.children.map((one, n) => (one.attrs["aria-current"] === "step" ? n : -1)).filter((n) => n >= 0).join(),
  };
};
const bad = [];
// does the figure still ask for frames after a second?
const plays = (p) => (p.run(), p.frames.size > 0);
const p = page();
if (!p.hosts.every((host) => host.classList.contains("atlas-on") && p.words(host))) bad.push("a figure is not drawn over its still");
if (plays(p)) bad.push("a figure off screen moves");
const first = p.words(p.hosts[1]);
p.see(1, true);
if (!plays(p) || p.words(p.hosts[1]) === first) bad.push("a figure on screen does not move");
if (p.frames.size !== 1) bad.push("a figure off screen moves with the one on screen");
p.see(1, false);
if (plays(p)) bad.push("a figure that left the screen moves");
p.see(1, true); p.show(false);
if (plays(p)) bad.push("a figure in a hidden tab moves");
p.show(true);
if (!plays(p)) bad.push("the tab shown again, a figure does not move");
p.flip(true);
if (plays(p)) bad.push("reduced motion turned on, a figure moves");
p.flip(false);
if (!plays(p)) bad.push("reduced motion turned off, a figure does not move");
const button = p.button(1);
if (button?.ariaLabel !== "Pause") bad.push("a figure has no button to pause it");
else {
  button.fire("click");
  if (plays(p) || button.ariaLabel !== "Play") bad.push("the button does not pause the figure");
  button.fire("click");
  if (!plays(p)) bad.push("the button does not play the figure again");
}
const q = page({ reduced: true });
q.see(1, true);
if (plays(q)) bad.push("loaded under reduced motion, a figure moves");
q.flip(false);
if (!plays(q) || !q.button(1)) bad.push("loaded under reduced motion, then turned off: a figure does not move, or has no button");
// the steps: the builder's step at first; a press marks and shows the step's own moment, also when nothing moves
const r = page({ reduced: true });
if (r.current() !== "2") bad.push(`the figure starts at step ${r.current()}, not at the builder's`);
const told = new Set();
r.list.children.forEach((step, n) => {
  step.fire("click");
  if (r.current() !== String(n)) bad.push(`a press on step ${n + 1} marks "${r.current()}"`);
  told.add(r.words(r.hosts[1]));
  if (step.children[0].tag !== "button" || step.children[0].attrs["aria-label"] !== `Show step ${n + 1}`) bad.push(`step ${n + 1} has no button`);
});
if (told.size !== r.list.children.length) bad.push("two steps show the same moment");
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
JS
}
check_player "$DIST" || fail "the figures' player breaks a guard"
# planted: each guard broken in the built script fails with its own line
plant_player() {
  rm -rf "$TMP/dist" && cp -R "$DIST" "$TMP/dist"
  perl -pi -e "$2" "$TMP"/dist/assets/figures-*.js
  if out=$(check_player "$TMP/dist" 2>&1); then fail "a player $1 passed"; fi
  [[ $out == *"$3"* ]] || fail "a player $1 failed for another reason: $out"
}
plant_player "deaf to reduced motion" 's/prefers-reduced-motion/prefers-reduced-emotion/g' "reduced motion turned on, a figure moves"
plant_player "deaf to reduced motion's change" 's/([`"\x27])change\1/${1}nochange${1}/g' "reduced motion turned off, a figure does not move"
plant_player "blind to the screen" 's/isIntersecting/isSomewhere/g' "a figure on screen does not move"
plant_player "blind to a hidden tab" 's/document\.hidden/document.hides/g' "a figure in a hidden tab moves"
plant_player "with no button" 's/atlas-pause/atlas-none/g' "no button to pause it"
ok "the player keeps its guards: on screen, a shown tab, reduced motion as it changes, the button, the steps; each planted break fails"

# check_shell DIR: the shell and the sections over a built dist/, their words read
# from src/copy.ts and src/copy-sections.ts as React writes them; prints what is missing
check_shell() {
  node --input-type=module - "$1" "$WEBSITE/src" "$WEBSITE/site.config.json" "$REPO/VERSION" "$REPO/brand/roles.json" \
    "$REPO/brand/voice.md" <<'JS'
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
const [dist, src, configPath, versionPath, rolesPath, voicePath] = process.argv.slice(2);
const { copy } = await import(join(src, "copy.ts"));
const words = await import(join(src, "copy-sections.ts"));
const config = JSON.parse(readFileSync(configPath, "utf8"));
const html = readFileSync(join(dist, "index.html"), "utf8");
const bad = [];
const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#x27;");
const re = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const has = (what, text) => { if (!html.includes(text)) bad.push(`no ${what}: ${text}`); };

// the words without JavaScript: the hero's headline (the one <h1>); the eight sections' anchors, each with its name as
// the small label above its headline (the <h2>), or as the headline itself; the FAQ's questions, each the <h3> of a
// <summary>; the problem rows (in "Why now"); each role's name in its colour class; the footer's note on `abox docs`,
// its status line (the chip's words, when shown, then the copy's) and footnote; the status chip with the release
if ((html.match(/<h1\b/g) || []).length !== 1) bad.push("not exactly one <h1>");
if (!new RegExp(`<h1\\b[^>]*>${re(esc(copy.hero.headline))}</h1>`).test(html)) bad.push("no hero headline in the <h1>");
const roles = JSON.parse(readFileSync(rolesPath, "utf8")).roles;
const textOf = (rich) => rich.map((run) => (typeof run === "string" ? run : run.code ?? run.strong ?? roles.find((r) => r.role === run.role)?.name ?? "")).join("");
for (const { id, name } of copy.sections) {
  has(`section ${id}`, `<section id="${id}"`);
  const { label, title } = words[id] ?? {};
  if ((label ?? title) !== name) bad.push(`#${id}: its label or headline is not its name "${name}"`);
  const h2 = `<h2 id="${id}-title"[^>]*>${re(esc(title ?? ""))}</h2>`;
  if (!new RegExp(label ? `>${re(esc(label))}</p>\\s*${h2}` : h2).test(html)) bad.push(`#${id}: no label and headline "${title}"`);
}
// the headlines: every <h2> balanced, at line height 1.1, so that no line strands a word
for (const [tag] of html.matchAll(/<h2\b[^>]*>/g)) {
  const cls = (/\sclass="([^"]*)"/.exec(tag)?.[1] ?? "").split(/\s+/);
  if (!cls.includes("text-balance") || !cls.includes("leading-[1.1]")) bad.push(`an <h2> is not balanced at line height 1.1: ${tag}`);
}
const summaries = [...html.matchAll(/<summary\b[^>]*>\s*<h3\b[^>]*>([^<]*)<\/h3>/g)].map((m) => m[1]);
if (summaries.join("\n") !== words.faq.items.map((i) => esc(i.q)).join("\n")) bad.push(`the FAQ's questions are not the copy's: ${summaries.length} of ${words.faq.items.length}`);
const problems = html.slice(html.indexOf(`<section id="why"`), html.indexOf("</section>", html.indexOf(`<section id="why"`)));
const rows = problems.slice(problems.indexOf("<tbody>")).match(/<tr\b/g) ?? [];
const want = words.why.problems.rows;
if (rows.length !== want.length) bad.push(`${rows.length} problem rows, not ${want.length}`);
for (const row of want) if (!problems.includes(`>${esc(textOf(row[0]))}<`)) bad.push(`no problem row "${textOf(row[0])}"`);
for (const { role, name } of roles) {
  if (!new RegExp(`<span class="abox-role abox-role-${role}\\b[^"]*"><span class="abox-role-square" aria-hidden="true"></span><span class="abox-role-name">${re(esc(name))}</span>`).test(html)) bad.push(`no role ${name} (${role})`);
}
// the harness that the reader chose (parts/harness.tsx): every switch is in a command block, has both, OpenCode first (the
// owner's order), and has a name of its own; and a session's command is alone in its block, as the session holds the terminal
const picks = [...html.matchAll(/<div class="abox-code[^>]*><fieldset class="abox-pick"[^>]*>([\s\S]*?)<\/fieldset>/g)].map((m) => [...m[1].matchAll(/<input type="radio" name="([^"]+)" value="([^"]+)"\/>([^<]+)/g)].map((one) => one.slice(1)));
if (picks.length < 2 || picks.length !== html.split('class="abox-pick"').length - 1 || new Set(picks.map(([one]) => one?.[0])).size !== picks.length) bad.push(`${picks.length} harness switches in a command block, or one outside, or two with one name`);
for (const pick of picks) if (pick.map(([, id, name]) => `${id} ${name}`).join() !== "opencode OpenCode,claude-code Claude") bad.push(`a harness switch has "${pick}"`);
const blocks = [...html.matchAll(/<pre data-for="([^"]+)"[^>]*><code>([^<]*)<\/code>/g)].map((m) => `${m[1]}: ${m[2]}`);
const session = (flags) => [`opencode: abox opencode acme/web${flags}`, `claude-code: abox claude acme/web${flags}`];
if (blocks.length !== 2 * picks.length || blocks.join("\n") !== [...session(""), ...session(" -c"), ...session("")].join("\n")) bad.push(`a session's blocks hold "${blocks.join(" | ")}"`);
if (!/<button\b(?=[^>]*\shidden="")(?=[^>]*\sdata-copy)[^>]*>/.test(html) || /<button\b(?![^>]*\shidden="")[^>]*\sdata-copy/.test(html)) bad.push("a copy button not hidden in the HTML, or none");

// the hero's sub-line is the copy's
if (!html.replace(/<[^>]*>/g, "").includes(esc(textOf(copy.hero.sub)))) bad.push("the hero's sub-line is not copy.hero.sub");

// the social card: og:image is a whole address, the site's, of the picture in dist/, and the SVG it is of carries the card's line,
// the voice guide's line for the social card
const svgCard = join(dist, "social-card.svg");
if (!html.includes(`<meta property="og:image" content="${config.siteUrl}/social-card.png" />`)) bad.push("no og:image naming the social card");
else if (!existsSync(join(dist, "social-card.png")) || !existsSync(svgCard)) bad.push("no social card in dist/");
else if (!readFileSync(svgCard, "utf8").includes(`>${esc(copy.card)}</text>`)) bad.push(`the social card does not say "${copy.card}"`);
const voiced = /^- \*\*(.+?)\*\* [^\n]*\bsocial card\b/m.exec(readFileSync(voicePath, "utf8"))?.[1];
if (voiced !== copy.card) bad.push(`brand/voice.md's line for the social card ("${voiced}") is not copy.card ("${copy.card}")`);
for (const tag of ["og:title", "og:description"]) has(tag, `<meta property="${tag}" content="`);
has("twitter:card", `<meta name="twitter:card" content="summary_large_image" />`);
has("docs note", `<code class="code-run">abox docs</code>`);
has("the page's address", `<link rel="canonical" href="${config.siteUrl}/" />`);
if (/noindex/.test(html)) bad.push("the page asks search engines to leave it out");
const version = readFileSync(versionPath, "utf8").trim().replace(/-dev$/, "");
has("status line", `<p>${esc(config.status.show ? `${config.status.label} · ${version}. ${copy.footer.status}` : copy.footer.status)}</p>`);
has("footnote", `>${esc(copy.footer.footnote)}</p>`);
if (config.status.show) has("status chip", `>${esc(config.status.label)} · ${version}</span>`);

// the landmarks, the skip link first in <body>, the toggle hidden until site.js shows it
for (const tag of ["<header", "<nav", `<main id="main"`, "<footer"]) has("landmark", tag);
if (!/<body>\s*<a href="#main"[^>]*>/.test(html)) bad.push("the skip link is not first in <body>");
if (!/<button\b(?=[^>]*\shidden="")(?=[^>]*\sdata-theme-toggle)[^>]*>/.test(html)) bad.push("no theme toggle hidden in the HTML");

// the scripts: theme.js in the <head> before the first paint (no defer), site.js deferred; both and the licences exist
const head = html.slice(0, html.indexOf("</head>"));
if (!/<script src="\/theme\.js"><\/script>/.test(head)) bad.push("theme.js is not in the <head> without defer");
if (!/<script src="\/site\.js" defer(="")?><\/script>/.test(html)) bad.push("site.js is not deferred");
for (const f of ["theme.js", "site.js"]) if (!existsSync(join(dist, f))) bad.push(`no ${f} in dist/`);
for (const [, href] of html.matchAll(/\shref="(\/licenses\/[^"]+)"/g)) if (!existsSync(join(dist, href))) bad.push(`no ${href} in dist/`);
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
JS
}
check_shell "$DIST" || fail "the page's shell is not whole"
# the wordmark is in the prerendered HTML too
grep -qF 'aria-label="abox"' "$DIST/index.html" || fail "the page has no wordmark"
ok "the page reads without JavaScript: the hero, the eight sections, the FAQ, the roles, the footer, the chip, the toggle and copy buttons hidden, the scripts, the social card"

# the link preview's picture is of the card of now (website/scripts/card.mjs)
card_is_new() { [[ "$(node -e 'console.log(require("node:crypto").createHash("sha256").update(require("node:fs").readFileSync(process.argv[1])).digest("hex"))' "$1")" == "$(<"$WEBSITE/card/social-card.svg.sha256")" ]]; }
card_is_new "$DIST/social-card.svg" || fail "website/card/social-card.png is of an older card: run npm run card in website/ (it needs Chrome), look at it and commit it"
sed 's/pull request/merge/' "$DIST/social-card.svg" > "$TMP/card.svg"
if card_is_new "$TMP/card.svg"; then fail "a changed card passed as its picture's"; fi
ok "the link preview's picture is of the card of now"
# 404.html: the page for an address that the site does not have, with the page's policy, never in a search
for want in 'Content-Security-Policy' 'content="noindex"' '<h1' 'href="/"' 'href="/docs/"'; do
  grep -qF -- "$want" "$DIST/404.html" || fail "404.html has no $want"
done
ok "404.html leads to the home and the docs"

# planted faults: a foreign URL in the CSS, a link with no target, a raster and a heavy script each fail the page's rules; a shown toggle, a
# missing heading, an unbalanced headline, a role under another name, a missing social card, a harness switch's
# tabs swapped and a hero sub-line that is not the copy's each fail the shell
for fault in css anchor raster script toggle heading balance role card order hero; do
  rm -rf "$TMP/dist" && cp -R "$DIST" "$TMP/dist"
  case $fault in
    css) printf '@font-face{font-family:x;src:url(https://fonts.example/x.woff2)}\n' >> "$(ls "$TMP"/dist/assets/*.css | head -1)" ;;
    anchor) sed -i.bak 's|<main|<a href="#nowhere">x</a><main|' "$TMP/dist/index.html" ;;
    raster) printf 'x' > "$TMP/dist/picture.webp" ;;
    script) head -c 52000 /dev/zero | tr '\0' ' ' >> "$(ls "$TMP"/dist/assets/figures-*.js)" ;;
    toggle) sed -i.bak 's|hidden="" data-theme-toggle|data-theme-toggle|' "$TMP/dist/index.html" ;;
    heading) sed -i.bak 's|<h2 id="faq-title"|<h3 id="faq-title"|' "$TMP/dist/index.html" ;;
    balance) perl -0pi -e 's|(<h2 id="why-title" class="[^"]*?)text-balance |$1|' "$TMP/dist/index.html" ;;
    role) sed -i.bak 's|abox-role-name">reviewer<|abox-role-name">checker<|g' "$TMP/dist/index.html" ;;
    card) rm -f "$TMP"/dist/social-card.* ;;
    order) perl -0pi -e 's|(<label><input[^>]*value="opencode"/>OpenCode</label>)(<label><input[^>]*value="claude-code"/>Claude</label>)|$2$1|' "$TMP/dist/index.html" ;;
    hero) sed -i.bak 's|Bring the harness you already use|Bring a harness|' "$TMP/dist/index.html" ;;
  esac
  case $fault in
    css|anchor|raster|script) if check_dist "$TMP/dist" >/dev/null 2>&1; then fail "a planted $fault fault passed the page's rules"; fi ;;
    *) if check_shell "$TMP/dist" >/dev/null 2>&1; then fail "a planted $fault fault passed the shell's check"; fi ;;
  esac
done
ok "a planted foreign URL, broken anchor, raster, heavy script, shown toggle, missing heading, unbalanced headline, renamed role, missing social card, swapped harnesses and other hero each fail"

# check_figures DIR: the figures of src/figures.ts, each once in the page's order with its label; each still's drawings
# (one a theme) are brand/atlas's, drawn again here, under a still's budget; its captions are text in the page; the page
# has no other picture, no style attribute and no SMIL; the CSS shows the drawing of the page's theme; and the steps of
# "How it works" and the run's moments are one to one
check_figures() {
  node --input-type=module - "$1" "$WEBSITE" "$REPO/brand/tokens.json" <<'JS'
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { gzipSync } from "node:zlib";
const [dist, website, tokens] = process.argv.slice(2);
const load = (path) => import(join(website, path));
const [{ drawings }, { FIGURES, STEPS, stepAt, clockOf }, { draw, sizesOf }, { copy }, { autonomous }] =
  await Promise.all(["scripts/assets.mjs", "src/figures.ts", "src/stills.ts", "src/copy.ts", "src/copy-sections.ts"].map(load));
const html = readFileSync(join(dist, "index.html"), "utf8");
const bad = [], sizes = [];
const labels = [...html.matchAll(/<figure data-figure="([^"]+)" aria-label="([^"]*)"/g)].map((m) => `${m[1]}: ${m[2]}`);
const want = Object.entries(copy.figures).map(([name, label]) => `${name}: ${label.replace(/'/g, "&#x27;")}`);
if (labels.join("\n") !== want.join("\n")) bad.push(`the page's figures and labels are not copy.figures: ${labels.map((one) => one.split(":")[0]).join(" ")}`);
const { look } = JSON.parse(readFileSync(tokens, "utf8"));
const pictures = [...html.matchAll(/<img\b[^>]*\ssrc="([^"]+)"/g)].map((m) => m[1]);
const drawn = drawings(look);
if (pictures.join("\n") !== drawn.map(([path]) => path).join("\n")) bad.push("the page's pictures are not its figures' drawings");
for (const [path, svg] of drawn) {
  const file = join(dist, path);
  if (!existsSync(file) || readFileSync(file, "utf8") !== svg) bad.push(`${path} is not brand/atlas's drawing`);
  const packed = gzipSync(svg).length;
  if (svg.length > 60_000 || packed > 12_000) bad.push(`${path} is ${svg.length} bytes, ${packed} gzipped, over 60 kB or 12 kB`);
  if (path.endsWith("-dark.svg")) sizes.push(`${path.slice(9, -9)} ${svg.length}`);
}
for (const name of Object.keys(FIGURES)) {
  for (const [at, size] of sizesOf(name)) {
    const { captions } = draw(name, size);
    if (!captions.startsWith("<") || !captions.includes("</text>") || !html.includes(captions)) bad.push(`the captions of ${name} (${at}) are not in the page`);
  }
}
if (/<image\b|<(animate|animateMotion|animateTransform|set)\b/.test(html)) bad.push("the page holds an <image> or SMIL");
const css = readdirSync(join(dist, "assets")).filter((f) => f.endsWith(".css")).map((f) => readFileSync(join(dist, "assets", f), "utf8")).join("\n").replace(/["']/g, "");
for (const rule of [":root[data-theme=dark] .abox-in-light", ":root[data-theme=dark] .abox-in-dark", ":root:not([data-theme=light]) .abox-in-light", ":root:not([data-theme=light]) .abox-in-dark"]) {
  if (!css.includes(rule)) bad.push(`the CSS has no rule for ${rule}: a drawing does not follow the theme`);
}
if (STEPS.length !== autonomous.steps.length) bad.push(`${STEPS.length} moments for ${autonomous.steps.length} steps`);
STEPS.forEach((step, n) => {
  if (stepAt(clockOf(n)) !== n || stepAt(step.from) !== n) bad.push(`step ${n + 1} is not the one that plays at its moment`);
});
if (!html.includes(` data-steps="${autonomous.show}"`)) bad.push("the steps' list is not marked for the player");
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
console.log(sizes.join(", "));
JS
}
sizes=$(check_figures "$DIST") || fail "the page's figures are not brand/atlas's"
for fault in drawing caption theme; do
  rm -rf "$TMP/dist" && cp -R "$DIST" "$TMP/dist"
  case $fault in
    drawing) sed -i.bak 's|<path class="\([A-Z]\)|<path class="x\1|' "$TMP/dist/figures/how-wide-light.svg" ;;
    caption) sed -i.bak 's|>office-pc</text>|>office-pd</text>|' "$TMP/dist/index.html" ;;
    theme) for f in "$TMP"/dist/assets/*.css; do sed -i.bak 's|abox-in-light|abox-in-dusk|g' "$f"; done ;;
  esac
  if check_figures "$TMP/dist" >/dev/null 2>&1; then fail "a planted $fault fault passed the figures' check"; fi
done
ok "the figures are brand/atlas's, labelled, their captions text, within budget (bytes: $sizes); a changed drawing, caption or theme rule fails"

# the facts gate. The commands: each `abox ...` line of the page's <pre> and <code> (entities
# decoded; `$ `, sudo and a pipe's other side cut as the docs contract cuts them) is the CLI's, the box's or the
# client's, from the client's own registry (tests/lib/commands.sh)
build_client_registry
commands_of > "$TMP/commands"
flag_index > "$TMP/flags"
# check_page_commands DIR: the page's code as Markdown (a <pre> a fenced block, a <code> a span), its `abox ...` lines
# through the docs contract's two checks; prints what is not a command, verb or flag
check_page_commands() {
  node - "$1/index.html" > "$TMP/page-code.md" <<'JS'
const html = require("node:fs").readFileSync(process.argv[2], "utf8");
const text = (s) => s.replace(/<[^>]*>/g, "").replace(/&#x([0-9a-f]+);/gi, (_, h) => String.fromCodePoint(parseInt(h, 16)))
  .replace(/&#(\d+);/g, (_, d) => String.fromCodePoint(+d)).replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
for (const [, pre, code] of html.matchAll(/<pre\b[^>]*>([\s\S]*?)<\/pre>|<code\b[^>]*>([\s\S]*?)<\/code>/g)) {
  console.log(pre !== undefined ? "```\n" + text(pre) + "\n```" : "`" + text(code) + "`");
}
JS
  abox_commands "$TMP/page-code.md" > "$TMP/page.refs"
  [[ -s "$TMP/page.refs" ]] || { echo "the page's code holds no abox line"; return; }
  check_commands "$TMP/commands" "$TMP/flags" "$TMP/page.refs"
  check_client_lines "$TMP/page.refs" "$TMP/client-commands.tsv" "$TMP/flags"
  to_default_box < "$TMP/page.refs" > "$TMP/page-box.refs"
  check_client_lines "$TMP/page-box.refs" "$TMP/client-commands.tsv" "$TMP/flags"
}
bad=$(check_page_commands "$DIST")
[[ -z "$bad" ]] || { printf '%s\n' "$bad" >&2; fail "the page names a command the CLI does not have"; }
ok "the page's $(wc -l < "$TMP/page.refs" | tr -d ' ') abox lines are the CLI's commands, verbs and flags"

# check_facts DIR: the numbers, the release, the words and the motion over a built dist/; prints what is wrong. The
# numbers from the code (each named as $REPO/PATH, so that a change to it selects this suite): the cost
# limits' defaults, the stall window, the supported systems
check_facts() {
  node --input-type=module - "$1" "$REPO/VERSION" "$WEBSITE/words.deny" "$REPO/cli/internal/box/config.go" \
    "$REPO/runner/src/config-limits.ts" "$REPO/cli/internal/sys/platform.go" "$WEBSITE/site.config.json" <<'JS'
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
const [dist, versionPath, denyPath, configGo, limitsTs, platformGo, configPath] = process.argv.slice(2);
const bad = [];
const src = (path, re, what) => {
  const m = re.exec(readFileSync(path, "utf8"));
  if (!m) { console.error(`${path}: no ${what} (the facts gate reads it there)`); process.exit(1); }
  return m;
};
const run = src(configGo, /"max_cost_per_run_usd": (\d+)/, "max_cost_per_run_usd default")[1];
const day = src(configGo, /"max_cost_per_day_usd": (\d+)/, "max_cost_per_day_usd default")[1];
const stall = src(limitsTs, /DEFAULT_STALL_MIN = (\d+);/, "DEFAULT_STALL_MIN")[1];
const sessions = src(limitsTs, /DEFAULT_MAX_SESSIONS = (\d+);/, "DEFAULT_MAX_SESSIONS")[1];
const box = src(limitsTs, /MAX_PARALLEL_RUNS = (\d+);/, "MAX_PARALLEL_RUNS")[1];
const repo = src(configGo, /MaxRepoSlots = (\d+)/, "MaxRepoSlots")[1];
const systems = src(platformGo, /func DistroSupported[\s\S]*?\bcase ((?:"[a-z]+:[0-9.]+"(?:, )?)+):/, "DistroSupported's systems")[1];
const versions = { ubuntu: [], debian: [] };
for (const [, id, v] of systems.matchAll(/"([a-z]+):([0-9.]+)"/g)) (versions[id] ??= []).push(v);
const release = readFileSync(versionPath, "utf8").trim().replace(/-dev$/, "");

// what a reader sees: the <title>, the head's description and its og:* and twitter:* texts (a link's preview),
// the body's text (no script), and the alt, aria-label and data-label texts
const html = readFileSync(join(dist, "index.html"), "utf8");
const decode = (s) => s.replace(/&#x([0-9a-f]+);/gi, (_, h) => String.fromCodePoint(parseInt(h, 16))).replace(/&#(\d+);/g, (_, d) => String.fromCodePoint(+d))
  .replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&nbsp;/g, " ").replace(/&amp;/g, "&");
const body = html.slice(html.indexOf("<body")).replace(/<script\b[\s\S]*?<\/script>/g, " ");
const seen = [
  decode(/<title>([^<]*)<\/title>/.exec(html)?.[1] ?? ""),
  ...[...html.matchAll(/<meta (?:name|property)="(?:description|og:[a-z_:]+|twitter:[a-z_:]+)" content="([^"]*)"/g)].map((m) => decode(m[1])),
  decode(body.replace(/<[^>]*>/g, " ")),
  ...[...html.matchAll(/\s(?:alt|aria-label|data-label(?:-[a-z]+)?)="([^"]*)"/g)].map((m) => decode(m[1])),
].join("\n").replace(/[ \t]+/g, " ");

// the exception to "not the keys" (brand/voice.md): the harness's own key
if (!seen.includes("so the agents can read that one.")) bad.push("the page does not say that the agents can read the model's key");
// the numbers
if (!seen.includes(`${run} and ${day} US dollars`)) bad.push(`the page does not say "${run} and ${day} US dollars" (the cost limits' defaults)`);
for (const [, n] of seen.matchAll(/(\d+(?:\.\d+)?) US dollars/g)) if (n !== run && n !== day) bad.push(`"${n} US dollars": the cost limits' defaults are ${run} and ${day}`);
for (const [, n] of seen.matchAll(/(\d+) per day/g)) if (n !== day) bad.push(`"${n} per day": the daily limit's default is ${day}`);
for (const said of [`at the same time, up to ${box}.`, `one run at a time, or up to ${repo} when`]) if (!seen.includes(said)) bad.push(`the page does not say "${said}" (the parallel runs of a box and of a repository)`);
if (!seen.includes(`over up to ${sessions} sessions.`)) bad.push(`the page does not say "over up to ${sessions} sessions." (the sessions of a task)`);
const stalls = [...seen.matchAll(/silent for (\d+) minutes/g)].map((m) => m[1]);
if (!stalls.length) bad.push("the page does not name the stall window (silent for N minutes)");
for (const n of stalls) if (n !== stall) bad.push(`"silent for ${n} minutes": the stall window's default is ${stall}`);
const named = `Ubuntu ${versions.ubuntu.join(" or ")} or Debian ${versions.debian.join(" or ")}`;
if (!seen.includes(named)) bad.push(`the page does not name the supported systems: "${named}"`);
for (const [, v] of seen.matchAll(/\b(\d\d\.04)\b/g)) if (!versions.ubuntu.includes(v)) bad.push(`Ubuntu ${v} is not supported (${versions.ubuntu.join(", ")})`);
for (const [, v] of seen.matchAll(/\bDebian (\d+)\b/g)) if (!versions.debian.includes(v)) bad.push(`Debian ${v} is not supported (${versions.debian.join(", ")})`);

// the release: any --release (the quickstart needs none: the install takes the client's own), and the status's (" · X.Y.Z") in the chip and the footer when it is shown
const releases = [...seen.matchAll(/--release (\S+)/g)].map((m) => m[1]);
for (const r of releases) if (r !== release) bad.push(`--release ${r}: the release is ${release}`);
const statuses = [...seen.matchAll(/ · (\d+(?:\.\d+)+)/g)].map((m) => m[1]);
const shown = JSON.parse(readFileSync(configPath, "utf8")).status.show;
if (statuses.length !== (shown ? 2 : 0)) bad.push(`the page names a release after " · " ${statuses.length} times, not ${shown ? "twice (the chip and the footer)" : "never (the status is not shown)"}`);
for (const r of statuses) if (r !== release) bad.push(`"· ${r}": the release is ${release}`);

// the words: whole, in any case, or in their own case after "="
for (const raw of readFileSync(denyPath, "utf8").split("\n")) {
  const rule = raw.trim();
  if (!rule || rule.startsWith("#")) continue;
  const exact = rule.startsWith("="), word = exact ? rule.slice(1) : rule;
  const body = word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&").replace(/ /g, "\\s+");
  const m = new RegExp(`(?<![\\p{L}\\p{N}])${body}(?![\\p{L}\\p{N}])`, exact ? "u" : "iu").exec(seen);
  if (m) bad.push(`the page says "${m[0]}" (words.deny: ${rule}): …${seen.slice(Math.max(0, m.index - 40), m.index + 40).replace(/\n/g, " ")}…`);
}

// the motion: under reduced motion, nothing moves: * and its ::before and ::after have no animation and no transition
const css = readdirSync(join(dist, "assets")).filter((f) => f.endsWith(".css")).map((f) => readFileSync(join(dist, "assets", f), "utf8")).join("\n");
const squash = (s) => s.replace(/\s+/g, "").replace(/::/g, ":");
const stops = [...css.matchAll(/@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)\s*\{([^{}]*)\{([^{}]*)\}/g)].some(([, sel, decl]) => {
  const sels = squash(sel).split(","), decls = squash(decl).split(";");
  return ["*", ":before", ":after"].every((x) => sels.includes(x)) && ["animation:none!important", "transition:none!important"].every((x) => decls.includes(x));
});
if (!stops) bad.push("the CSS has no reduced-motion rule that sets animation and transition to none !important on *, ::before and ::after");
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
JS
}
check_facts "$DIST" || fail "the page's facts are not the code's"
ok "the page's numbers (the cost limits, the stall window, the systems), its release and its words are the code's; nothing moves under reduced motion"

# planted faults: a command that is not one, a limit the code does not set, another release (the quickstart's or the
# footer's), a denied word (in the body, or in the head's description), and the CSS without its reduced-motion rule
# each fail
for fault in command keys number parallel sessions release status word robot description motion; do
  rm -rf "$TMP/dist" && cp -R "$DIST" "$TMP/dist"
  case $fault in
    command) sed -i.bak 's|abox standby off|abox standbi off|' "$TMP/dist/index.html" ;;
    keys) sed -i.bak 's|so the agents can read that one||' "$TMP/dist/index.html" ;;
    number) sed -i.bak 's|2 and 15 US dollars|2 and 20 US dollars|' "$TMP/dist/index.html" ;;
    parallel) sed -i.bak 's|up to 16|up to 32|' "$TMP/dist/index.html" ;;
    sessions) sed -i.bak 's|up to 50 sessions|up to 40 sessions|' "$TMP/dist/index.html" ;;
    release) sed -i.bak 's|abox install you@your-box|& --release 0.0.1|' "$TMP/dist/index.html" ;;
    status) sed -i.bak 's|[0-9][0-9.]*[0-9]\. Self-hosted|0.0.1. Self-hosted|' "$TMP/dist/index.html" ;;
    word) sed -i.bak 's|<main id="main"|<p>The dashboard.</p><main id="main"|' "$TMP/dist/index.html" ;;
    robot) sed -i.bak 's|<main id="main"|<p>The robot.</p><main id="main"|' "$TMP/dist/index.html" ;;
    description) sed -i.bak 's|<meta name="description" content="|<meta name="description" content="Seamless. |' "$TMP/dist/index.html" ;;
    motion) for f in "$TMP"/dist/assets/*.css; do sed -i.bak 's|@media (prefers-reduced-motion:reduce)|@media (prefers-reduced-motion:no-preference)|g' "$f"; done ;;
  esac
  cmp -s "$TMP/dist/index.html" "$DIST/index.html" && [[ $fault != motion ]] && fail "the planted $fault fault changed nothing"
  if [[ $fault == command ]]; then
    [[ -n "$(check_page_commands "$TMP/dist")" ]] || fail "a planted wrong command passed the facts gate"
  elif check_facts "$TMP/dist" >/dev/null 2>&1; then
    fail "a planted $fault fault passed the facts gate"
  fi
done
ok "a planted wrong command, missing word on the model's key, wrong limit, other release (the quickstart's or the footer's), denied word (body, a robot, or description) and motion without its stop each fail"

echo "website: all ok ($(du -sk "$DIST" | cut -f1) kB in dist/)"
