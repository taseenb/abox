#!/usr/bin/env bash
# The user documentation site (site/, Astro Starlight): a clean `npm ci` and build exit 0; the theme carries abox's
# tokens in both themes; Pagefind indexes every page; every page has its Markdown twin and is in llms-full.txt; a
# broken internal link fails the build; the prebuild generates the reference; the third-party page quotes Anthropic's
# claude.ai login policy. The brand: the wordmark as the logo, the badge as the favicon, the fonts and their
# licences from the site's own origin, the home in the new voice; the figures (brand/atlas), each a still for both themes
# with a description, within its budget, and the player only where one plays; the code blocks in the tokens' greys.
# Needs node, npm (registry or cache) and Go.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
SITE="$REPO/site"
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"

[[ -f "$SITE/package.json" && -f "$SITE/package-lock.json" ]] || fail "no site/ (package.json and package-lock.json)"
# Astro's telemetry posts to telemetry.astro.build unless disabled: off here, and in every site script that runs astro
export ASTRO_TELEMETRY_DISABLED=1
bad=$(node -e 'const s=require(process.argv[1]).scripts; for (const [k,v] of Object.entries(s)) if (/\bastro /.test(v) && !/ASTRO_TELEMETRY_DISABLED=1 astro /.test(v)) console.log(k)' "$SITE/package.json")
[[ -z "$bad" ]] || fail "site/package.json runs astro with telemetry on: $bad"
ok "Astro telemetry is off in every site script"
# the third-party page quotes Anthropic's claude.ai login policy, links its source and the allowed sign-in's page
THIRD="$SITE/src/content/docs/security/third-party.md"
[[ -f "$THIRD" ]] || fail "no site/src/content/docs/security/third-party.md"
grep -qF '> Unless previously approved, Anthropic does not allow third party developers to offer claude.ai login or rate limits for their products, including agents built on the Claude Agent SDK.' "$THIRD" \
  || fail "the third-party page does not quote Anthropic's claude.ai login policy"
for link in 'https://code.claude.com/docs/en/agent-sdk/overview' 'https://code.claude.com/docs/en/legal-and-compliance'; do
  grep -qF "]($link)" "$THIRD" || fail "the third-party page does not link $link"
done
ok "the third-party page quotes Anthropic's claude.ai login policy and links its sources"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-site-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

cd "$SITE"
bounded 180 "site npm ci" npm ci --prefer-offline --no-audit --no-fund --loglevel=error >/dev/null || fail "npm ci failed"
bounded 180 "site build" npm run build >"$TMP/build.log" 2>&1 || { tail -n 30 "$TMP/build.log" >&2; fail "the site does not build"; }
ok "npm ci and the build exit 0"
DIST="$SITE/dist"

# the prebuild generated the reference (cli/cmd/abox-docs): the CLI's groups, the manifest, a card per extension
REF="$SITE/src/content/docs/reference"
exists "$REF/cli/index.md" "$REF/cli/ext.md" "$REF/manifest.md" "$REF/extensions/index.md"
for m in "$REPO"/extensions/*/extension.json; do
  id=$(basename "$(dirname "$m")")
  exists "$REF/extensions/$id.md" "$DIST/reference/extensions/$id/index.html"
done
exists "$DIST/reference/cli/ext/index.html" "$DIST/reference/manifest/index.html"
ok "the prebuild generated the reference and the site built it"

sources=$(cd src/content/docs && find . -name '*.md' | sed 's|^\./||' | sort)
count=$(wc -l <<<"$sources" | tr -d ' ')
(( count >= 8 )) || fail "only $count pages under site/src/content/docs"

css=$(grep -o '/docs/_astro/[^"]*\.css' "$DIST/index.html" | sort -u | sed "s|^/docs|$DIST|")
[[ -n "$css" ]] || fail "dist/index.html links no stylesheet"
# shellcheck disable=SC2086 # one path per word
grep -q -- '--sl-color-black:var(--look-bg)' $css || fail "Starlight's colours are not abox's tokens"
# shellcheck disable=SC2086
grep -q "data-theme=light\]{--look-bg:\|data-theme='light'\]{--look-bg:\|data-theme=\"light\"\]{--look-bg:" $css || fail "no light theme of the tokens"
# shellcheck disable=SC2086
grep -q ':root{--look-bg:' $css || fail "no dark (default) theme of the tokens"
grep -q 'href="/docs/favicon.svg"' "$DIST/index.html" || fail "no favicon"
ok "the theme carries abox's tokens, dark and light"
# the body text is ink, 7:1 on the ground in both themes (muted stays the sidebar's)
# shellcheck disable=SC2086 # one path per word
(( $(cat $css | grep -o -- '--sl-color-text:var(--look-ink)' | wc -l) >= 2 )) || fail "the body text is not ink in both themes"
node --input-type=module - "$REPO" <<'JS' || fail "the body text is under 7:1"
import { readFileSync } from "node:fs";
const [repo] = process.argv.slice(2);
const { SOURCE, hex } = await import(`${repo}/web/scripts/tokens.mjs`);
const t = JSON.parse(readFileSync(SOURCE, "utf8"));
const lum = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16) / 255)
  .map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4))
  .reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0);
const bad = [];
for (const theme of ["dark", "light"]) {
  const [a, b] = [lum(hex(t.themes[theme].ink)), lum(hex(t.themes[theme].bg))];
  const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
  if (ratio < 7) bad.push(`${theme}: ink on bg ${ratio.toFixed(2)}:1`);
}
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
JS
ok "the body text is ink, 7:1 or more in both themes"

# the brand's copies, made at the build from brand/ (site/src/theme.mjs): the wordmark per theme, the badge, the fonts
# with fonts.json's hashes and their licences; nothing in the built CSS from another origin
BRAND="$REPO/brand"
for theme in light dark; do
  logo=$(grep -o "src=\"/docs/_astro/wordmark-$theme\.[^\"]*\.svg\"" "$DIST/index.html" | head -1 | sed 's/^src="//; s/"$//')
  [[ -n "$logo" ]] || fail "index.html has no $theme wordmark as its logo"
  cmp -s "$DIST${logo#/docs}" "$BRAND/marks/gen/wordmark-$theme.svg" || fail "the $theme logo is not brand/marks/gen/wordmark-$theme.svg"
done
cmp -s "$DIST/favicon.svg" "$BRAND/marks/gen/favicon.svg" || fail "the favicon is not the badge (brand/marks/gen/favicon.svg)"
ok "the logo is the wordmark in each theme, the favicon the badge"
# shellcheck disable=SC2086 # one path per word
node - "$BRAND/fonts" "$DIST" $css <<'JS' || fail "the fonts are not the brand's"
const { readFileSync } = require("node:fs");
const { createHash } = require("node:crypto");
const [fonts, dist, ...css] = process.argv.slice(2);
const built = css.map((f) => readFileSync(f, "utf8")).join("\n");
const bad = [];
for (const f of JSON.parse(readFileSync(`${fonts}/fonts.json`, "utf8")).families) {
  const sum = createHash("sha256").update(readFileSync(`${dist}/fonts/${f.file}`)).digest("hex");
  if (sum !== f.sha256) bad.push(`dist/fonts/${f.file} is not fonts.json's`);
  if (!readFileSync(`${dist}/licenses/${f.licence}`).equals(readFileSync(`${fonts}/${f.licence}`))) bad.push(`dist/licenses/${f.licence}`);
  if (!built.includes(`url(/docs/fonts/${f.file})`)) bad.push(`no @font-face for ${f.family}`);
}
if (!/--sl-font:"?Geist"?,/.test(built)) bad.push("--sl-font is not Geist");
for (const [, u] of built.matchAll(/url\(\s*["']?([^)"']*)/g)) {
  if (/^[a-z][a-z0-9+.-]*:/i.test(u) && !u.startsWith("data:") || u.startsWith("//")) bad.push(`the CSS loads ${u}`);
}
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
JS
grep -qF 'SIL Open Font License 1.1' "$THIRD" || fail "the third-party page has no line for the fonts"
ok "the fonts are the brand's, from the site's own origin, with their licences in dist/licenses"

# the home: the copy study's words
grep -qE '<h1 id="_top"[^>]*>Give your agents a box\.</h1>' "$DIST/index.html" || fail "the home is not titled in the new voice"
if grep -qF 'On this page' "$DIST/index.html"; then fail "the home has a table of contents for one paragraph"; fi
ok "the home is in the new voice"

# the figures (site/src/figures.ts, drawn by brand/atlas): each is on a page, a still for each theme and width in that
# theme's fixed colours, of 60 kB at most and 12 kB gzipped, that loads nothing; its captions never touch
# at any width it is shown at, and say that its data is an example; the page has both themes with one description, and the Markdown one plain image. The player, with the
# stories it plays, is 112 kB at most, from the site's own origin, and only on the pages with a figure that plays
node --input-type=module - "$REPO" "$DIST" <<'JS' || fail "the figures are not whole"
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { gzipSync } from "node:zlib";
const [repo, dist] = process.argv.slice(2);
const { artOf, FIGURES, NARROW, playsOf } = await import(`${repo}/site/src/figures.ts`);
const { figureSvg } = await import(`${repo}/site/src/theme.mjs`);
const { withFigures } = await import(`${repo}/site/src/figures-html.ts`);
const { areasOf, pictureOf, platesOf } = await import(`${repo}/brand/atlas/index.ts`);
const { SOURCE, hex } = await import(`${repo}/web/scripts/tokens.mjs`);
const look = JSON.parse(readFileSync(SOURCE, "utf8"));
const bad = [];
/** The page's text at the first window over NARROW: the sidebar and the margins take 332 px (seen in a browser). */
const WIDE_FROM = Number(/([\d.]+)rem/.exec(NARROW)?.[1]) * 16 - 332;
/** The first two captions that touch, if two do. */
const touching = (plates) => {
  const areas = plates.flatMap((plate) => areasOf(plate).map((area) => ({ ...area, id: plate.id })));
  for (const [n, a] of areas.entries()) for (const b of areas.slice(n + 1)) if (a.id !== b.id && a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h) return `${a.id} and ${b.id}`;
};
const files = new Set();
for (const [name, figure] of Object.entries(FIGURES)) {
  for (const narrow of [false, true]) {
    const size = narrow ? figure.sizes.narrow : figure.sizes.wide;
    if (!size) continue;
    for (const theme of ["light", "dark"]) {
      const file = artOf(name, theme, narrow);
      files.add(file);
      const svg = readFileSync(join(dist, "art", file), "utf8");
      if (svg !== figureSvg(figure, size, theme)) bad.push(`${file} is not its figure`);
      const [bytes, packed] = [Buffer.byteLength(svg), gzipSync(svg).length];
      if (bytes > 60_000 || packed > 12_000) bad.push(`${file}: ${bytes} bytes, ${packed} gzipped`);
      if (!svg.includes(`.h{fill:rgba(${[1, 3, 5].map((i) => parseInt(hex(look.themes[theme].ink).slice(i, i + 2), 16)).join(",")},1);`)) bad.push(`${file} is not in the ${theme} theme's ink`);
      if (/@media|<image|<script|<animate|href|data:|url\((?!#)/.test(svg)) bad.push(`${file} has a second theme, or loads or moves something`);
    }
    // One that plays fills the page's text, which is narrower beside the sidebar: from where the wide one is shown, too.
    const [w, h] = size;
    const plays = playsOf(figure);
    const widths = !narrow && plays && figure.sizes.narrow ? [WIDE_FROM, (WIDE_FROM + w) / 2, w] : [w];
    for (const width of widths) {
      for (let clock = figure.still; clock <= figure.still + (plays ? 80 : 0); clock += 1.3) {
        const { scene, projection } = pictureOf(figure, width, Math.round((h * width) / w), clock);
        const plates = platesOf(scene, projection);
        const where = `${name}${narrow ? ", narrow" : ""} at ${width} px, ${clock.toFixed(1)}`;
        if (touching(plates)) bad.push(`${where}: ${touching(plates)} touch`);
        for (const id of ["status", "example"]) if (!plates.some((one) => one.id === id)) bad.push(`${where}: no ${id}`);
      }
    }
  }
}
for (const file of readdirSync(join(dist, "art"))) if (!files.has(file)) bad.push(`dist/art/${file} is no figure`);
if (!readFileSync(join(repo, "site/src/styles/global.css"), "utf8").includes(`@media ${NARROW}`)) bad.push(`global.css has no ${NARROW}`);

const shown = new Set();
const players = new Set();
for (const at of readdirSync(dist, { recursive: true }).filter((file) => file.endsWith(".html"))) {
  const html = readFileSync(join(dist, at), "utf8");
  let plays = false;
  for (const [figure] of html.matchAll(/<span class="atlas figure.*?<\/span>/gs)) {
    const images = [...figure.matchAll(/<img src="\/docs\/art\/([^"]+)-(light|dark)\.svg"[^>]* alt="([^"]*)"/g)];
    const [one, two] = images;
    if (images.length !== 2 || one[1] !== two[1] || one[2] === two[2] || one[3].length < 20 || one[3] !== two[3]) bad.push(`${at}: a figure without both themes and one description`);
    shown.add(one?.[1]);
    const own = FIGURES[one?.[1]];
    if (own && playsOf(own)) plays = true;
    if (own && playsOf(own) !== figure.includes("data-plays=")) bad.push(`${at}: ${one?.[1]} plays, or does not, against figures.ts`);
  }
  const player = /src="\/docs(\/_astro\/Player\.[^"]+\.js)"/.exec(html)?.[1];
  if (player) players.add(player);
  if (Boolean(player) !== plays) bad.push(`${at}: ${plays ? "no player for its figure" : "a player and no figure that plays"}`);
  const twin = join(dist, at.replace(/\.html$/, ".md"));
  if (existsSync(twin) && /!\[\]|<(img|picture|span)\b/.test(readFileSync(twin, "utf8").replace(/```.*?```|`[^`]*`/gs, ""))) bad.push(`${at}: its Markdown has an image with no description, or HTML`);
}
for (const name of Object.keys(FIGURES)) if (!shown.has(name)) bad.push(`${name} is on no page`);
if (players.size !== 1) bad.push(`${players.size} players`);
for (const file of players) {
  const js = readFileSync(join(dist, file));
  if (js.length > 112_000) bad.push(`the player is ${js.length} bytes`);
  if (/https?:\/\/(?!www\.w3\.org)|\bimport\b|fetch\(/.test(js.toString())) bad.push("the player loads something");
}
// a figure with no description, or of no name, fails the build
for (const img of ['<img src="/docs/art/box-light.svg" alt="">', '<img src="/docs/art/nothing-light.svg" alt="A figure of nothing.">', '<img src="/docs/art/box-dark.svg" alt="A box of one theme.">']) {
  try {
    withFigures(img);
    bad.push(`the build takes ${img}`);
  } catch {}
}
if (bad.length) { console.error([...new Set(bad)].join("\n")); process.exit(1); }
JS
ok "every figure is a still for both themes with a description, within its budget; the player is on the pages that play one; dist/ is $(du -sk "$DIST" | cut -f1) kB"

# the code blocks: every colour of the syntax is a grey of the tokens, or a state's in a diff, with 4.5:1 or more on the
# block's ground; the built pages use no other
node --input-type=module - "$REPO" "$DIST" <<'JS' || fail "the code blocks are not in the tokens' greys"
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
const [repo, dist] = process.argv.slice(2);
const { expressiveCode, GROUND } = await import(`${repo}/site/src/code-theme.mjs`);
const { SOURCE, hex } = await import(`${repo}/web/scripts/tokens.mjs`);
const { themes } = JSON.parse(readFileSync(SOURCE, "utf8"));
const lum = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16) / 255)
  .map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4))
  .reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0);
const bad = [];
const known = new Set();
for (const { type, settings } of expressiveCode.themes) {
  const ground = lum(hex(themes[type][GROUND[type]]));
  const states = [hex(themes[type].ok), hex(themes[type].error)];
  for (const { scope, settings: { foreground } } of settings) {
    known.add(foreground);
    const [a, b] = [lum(foreground), ground];
    const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    if (ratio < 4.5) bad.push(`${type}: ${foreground} has ${ratio.toFixed(2)}:1`);
    const grey = foreground.slice(1, 3) === foreground.slice(3, 5) && foreground.slice(3, 5) === foreground.slice(5);
    if (!grey && !(states.includes(foreground) && scope.every((one) => one.startsWith("markup.")))) bad.push(`${type}: ${foreground} is no grey`);
  }
}
let blocks = 0;
for (const at of readdirSync(dist, { recursive: true }).filter((file) => file.endsWith(".html"))) {
  for (const [, colour] of readFileSync(join(dist, at), "utf8").matchAll(/--[01]:(#[0-9a-fA-F]{3,8})\b/g)) {
    blocks++;
    const long = colour.length === 4 ? `#${[1, 2, 3].map((i) => colour.charAt(i).repeat(2)).join("")}` : colour;
    if (!known.has(long.toLowerCase())) bad.push(`${at}: ${colour} is not in code-theme.mjs`);
  }
}
if (blocks === 0) bad.push("no colour found in the built code blocks: read how they are written again here");
if (bad.length) { console.error([...new Set(bad)].slice(0, 20).join("\n")); process.exit(1); }
JS
ok "the code blocks are in the tokens' greys, 4.5:1 or more"

exists "$DIST/pagefind/pagefind.js"
indexed=$(find "$DIST/pagefind" -path '*/fragment/*' -type f | wc -l | tr -d ' ')
(( indexed >= count )) || fail "pagefind indexes $indexed pages, the site has $count"
ok "pagefind indexes every page ($indexed)"

while IFS= read -r page; do
  rel=${page%.md}
  [[ $rel == index || $rel == */index ]] && twin="$rel.md" || twin="$rel/index.md"
  html="${twin%.md}.html"
  exists "$DIST/$html" "$DIST/$twin"
  cmp -s "src/content/docs/$page" "$DIST/$twin" || fail "dist/$twin is not its page's source"
  grep -q "href=\"/docs/$twin\"" "$DIST/$html" || fail "dist/$html does not link its Markdown twin"
  title=$(awk -F': ' '/^title:/ { print $2; exit }' "src/content/docs/$page")
  grep -qF "$title" "$DIST/llms-full.txt" || fail "llms-full.txt lacks $page ($title)"
done <<<"$sources"
exists "$DIST/llms.txt"
ok "every page has its Markdown twin, linked, and is in llms-full.txt ($count)"

# a planted broken link fails the build (starlight-links-validator); the page is removed again on any exit
PLANT="$SITE/src/content/docs/how-to/zz-site-test-broken.md"
trap 'rm -rf "$TMP" "$PLANT"' EXIT
printf -- '---\ntitle: Broken\ndescription: "A planted broken link."\n---\n\nSee [nowhere](/docs/no-such-page/).\n' > "$PLANT"
if bounded 120 "site broken-link build" npx astro build --outDir "$TMP/broken" >"$TMP/broken.log" 2>&1; then
  fail "a broken internal link did not fail the build"
fi
rm -f "$PLANT"
grep -q 'no-such-page' "$TMP/broken.log" || { tail -n 20 "$TMP/broken.log" >&2; fail "the build failed, but not on the planted link"; }
ok "a broken internal link fails the build"

echo "site: all ok"
