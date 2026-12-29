#!/usr/bin/env bash
# scripts/build.sh --web builds the web UI from this tree: web/dist holds the app within its sizes, names no origin outside its
# short list and has no inline script; the page of all the boxes is there. Needs node and npm (registry or cache).
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WEB="$REPO/web"
DIST="$WEB/dist"
tmp=$(mktemp -d /tmp/abox-webdist-test.XXXXXX)
trap 'rm -rf "$tmp"' EXIT

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
command -v jq >/dev/null || fail "jq is needed"

# the only URLs a build may hold: loopback, XML namespaces, React's error decoder, the Apache licence, and the exact URLs
# of the fonts' OFL texts. The page's CSP is the real control
ORIGINS='^(http://(127\.0\.0\.1|localhost)(:[0-9]{1,5})?([/?#]|$)|http://www\.w3\.org/|https://react\.dev/errors|http://www\.apache\.org/licenses/|https://github\.com/vercel/geist-font(\.git)?$|http://scripts\.sil\.org/OFL$)'

# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"
bounded 400 "the web UI's build" bash "$REPO/scripts/build.sh" --web >"$tmp/build.log" 2>&1 || { tail -n 40 "$tmp/build.log" >&2; fail "scripts/build.sh --web failed"; }
[[ -f "$DIST/index.html" && -f "$DIST/THIRD_PARTY_LICENSES.txt" ]] || fail "the build wrote no index.html or no THIRD_PARTY_LICENSES.txt"
entry=$(grep -Eo '<script type="module"[^>]* src="/assets/[^"]+\.js"' "$DIST/index.html" | sed -E 's|.* src="/assets/||; s|"$||' || true)
[[ -n "$entry" && "$entry" != *$'\n'* && -f "$DIST/assets/$entry" ]] || fail "dist/index.html should name one entry script in /assets/, not '${entry:0:80}'"
css=$(find "$DIST/assets" -name '*.css' | wc -l | tr -d ' ')
[[ "$css" == 1 ]] || fail "web/dist/assets should hold one stylesheet, not $css (a stale build left files behind?)"
# every script and stylesheet is reached from index.html (bash 3.2 on macOS: no associative arrays)
reached=$'\n'
queue=("$DIST/index.html")
while ((${#queue[@]} > 0)); do
  from=${queue[0]}
  queue=("${queue[@]:1}")
  for name in $(grep -Eao '[A-Za-z0-9_-][A-Za-z0-9_.-]*\.(js|css)' "$from" | LC_ALL=C sort -u); do
    [[ -f "$DIST/assets/$name" && "$reached" != *$'\n'"$name"$'\n'* ]] || continue
    reached+="$name"$'\n'
    queue+=("$DIST/assets/$name")
  done
done
while IFS= read -r file; do
  name=${file##*/}
  [[ "$reached" == *$'\n'"$name"$'\n'* ]] || fail "web/dist/assets/$name is reached from no page: a stale build left it behind?"
done < <(find "$DIST/assets" -type f \( -name '*.js' -o -name '*.css' \))
while IFS= read -r file; do
  size=$(wc -c < "$file" | tr -d ' ')
  ((size <= 500000)) || fail "web/dist/assets/${file##*/} is $size bytes, over the 500 kB Vite warns at: load a heavy view on demand (web/src/routes.tsx)"
done < <(find "$DIST/assets" -type f -name '*.js')
first=$(wc -c < "$DIST/assets/$entry" | tr -d ' ')
for name in $(grep -Eo '<link rel="modulepreload"[^>]* href="/assets/[^"]+\.js"' "$DIST/index.html" | sed -E 's|.* href="/assets/||; s|"$||'); do
  first=$((first + $(wc -c < "$DIST/assets/$name" | tr -d ' ')))
done
((first <= 500000)) || fail "the first load (web/dist's entry and the scripts index.html preloads) is $first bytes, over 500 kB: load a heavy view on demand (web/src/routes.tsx)"
# the figures' player (web/src/components/look/atlas.ts) is a chunk of its own, within the brand's budget for it, and never in the first load
player=$(find "$DIST/assets" -type f -name 'atlas-*.js')
[[ -n "$player" && "$player" != *$'\n'* ]] || fail "web/dist/assets should hold one atlas-*.js, the figures' player loaded on demand (web/src/components/look/lanes.tsx)"
size=$(wc -c < "$player" | tr -d ' ')
((size <= 112000)) || fail "the figures' player (web/dist/assets/${player##*/}) is $size bytes, over its 112 kB (brand/README.md)"
! grep -qF "${player##*/}" "$DIST/index.html" || fail "index.html loads the figures' player: a page with a figure loads it on demand (web/src/components/look/lanes.tsx)"
chunks=$(find "$DIST/assets" -type f -name '*.js' | wc -l | tr -d ' ')
grep -q 'react' "$DIST/THIRD_PARTY_LICENSES.txt" || fail "THIRD_PARTY_LICENSES.txt does not mention React"
# the fonts: Geist and Geist Mono, each the brand's file (its sha256 in brand/fonts/fonts.json),
# reached from the stylesheet, with its OFL text in THIRD_PARTY_LICENSES.txt
fonts=$(find "$DIST/assets" -type f -name '*.woff2' | wc -l | tr -d ' ')
[[ "$fonts" == 2 ]] || fail "web/dist/assets should hold two fonts (Geist, Geist Mono), not $fonts"
for family in geist geist-mono; do
  file=$(find "$DIST/assets" -type f -name "$family-latin-*.woff2")
  [[ -n "$file" && "$file" != *$'\n'* ]] || fail "web/dist/assets has no single $family-latin-*.woff2"
  want=$(jq -r --arg f "$family-latin.woff2" '.families[] | select(.file == $f) | .sha256' "$REPO/brand/fonts/fonts.json")
  have=$( (command -v sha256sum >/dev/null && sha256sum "$file" || shasum -a 256 "$file") | cut -d' ' -f1)
  [[ -n "$want" && "$want" == "$have" ]] || fail "${file##*/} is not brand/fonts/$family-latin.woff2 (sha256 $have, fonts.json $want)"
  grep -qF "/assets/${file##*/}" "$DIST"/assets/*.css || fail "no stylesheet in web/dist names /assets/${file##*/}"
  grep -qF "$(head -n 1 "$REPO/brand/fonts/OFL-$family.txt")" "$DIST/THIRD_PARTY_LICENSES.txt" || fail "THIRD_PARTY_LICENSES.txt lacks the licence of $family (brand/fonts/OFL-$family.txt)"
done
# the stylesheet's faces are those two
faces=$(grep -ohE '@font-face\{[^}]*\}' "$DIST"/assets/*.css | grep -oE 'font-family:[^;}]*' | sed -E 's/^font-family:["'"'"']?//; s/["'"'"']?$//' | LC_ALL=C sort | tr '\n' ',')
[[ "$faces" == "Geist,Geist Mono," ]] || fail "web/dist's stylesheet declares the faces '$faces', not Geist and Geist Mono only"
ok "dist/ holds Geist and Geist Mono, the brand's files, each with its licence"
ok "dist/ holds the app ($entry and $((chunks - 1)) chunks, each under 500 kB, the first load $first bytes, every one reached) and its licences"

# the design reference (/look) is a development page: the build has neither its route nor its view
grep -rqaE '["'"'"'`]/look["'"'"'`]' "$DIST" && fail "web/dist holds the /look route: it is for development builds only (import.meta.env.DEV in web/src/routes.tsx)"
ok "dist/ has no /look route"

# the page of all the boxes, a build of its own that the client serves (cli/internal/cmds/webcmd/all.go)
ALL="$REPO/cli/internal/cmds/webcmd/allpage"
[[ -f "$ALL/index.html" && -f "$ALL/README" ]] || fail "${ALL#"$REPO"/} lacks its index.html, or its committed README"
size=$(wc -c < "$ALL/all.js" | tr -d ' ')
((size <= 112000)) || fail "the script of the page of all the boxes is $size bytes, over the 112 kB of the figures' player (brand/README.md)"
ok "the page of all the boxes is built, its script $size bytes"

# a fresh build is left alone, and a changed source makes it stale
before=$(ls -l "$DIST/index.html" "$ALL/index.html")
bash "$REPO/scripts/build.sh" --web >"$tmp/again.log" 2>&1 || fail "a second build failed: $(cat "$tmp/again.log")"
[[ ! -s "$tmp/again.log" && "$(ls -l "$DIST/index.html" "$ALL/index.html")" == "$before" ]] || fail "an up-to-date web UI was built again: $(cat "$tmp/again.log")"
mkdir -p "$tmp/copy/scripts" "$tmp/copy/web" "$tmp/copy/brand/marks" "$tmp/copy/cli/internal/look" "$tmp/copy/cli/internal/cmds/webcmd" "$tmp/bin"
cp "$REPO/scripts/build.sh" "$tmp/copy/scripts/"
cp -R -p "$WEB/src" "$WEB/public" "$WEB/boxes" "$WEB/scripts" "$WEB/index.html" "$WEB/vite.config.ts" "$WEB/boxes.config.ts" "$WEB/tsconfig.json" \
  "$WEB/package.json" "$WEB/package-lock.json" "$DIST" "$tmp/copy/web/"
cp -R -p "$REPO/brand/parts" "$REPO/brand/gen" "$REPO/brand/atlas" "$REPO/brand/css" "$REPO/brand/fonts" "$REPO/brand/marks" "$REPO/brand/tokens.json" "$tmp/copy/brand/"
cp -p "$REPO/cli/internal/look/tokens.json" "$tmp/copy/cli/internal/look/"
cp -R -p "$ALL" "$tmp/copy/cli/internal/cmds/webcmd/"
# npm that only says it ran: the copy has no packages
printf '#!/bin/sh\necho "npm $*" >> "%s"\nexit 1\n' "$tmp/npm.log" > "$tmp/bin/npm"
chmod +x "$tmp/bin/npm"
builds() { : > "$tmp/npm.log"; PATH="$tmp/bin:$PATH" bash "$tmp/copy/scripts/build.sh" --web >/dev/null 2>&1 || true; [[ -s "$tmp/npm.log" ]]; }
find "$tmp/copy/web" "$tmp/copy/brand" "$tmp/copy/cli" -exec touch -t 200001010000 {} +
touch -t 200101010000 "$tmp/copy/web/dist/index.html"
builds && fail "a build that is newer than every source was built again"
for file in web/src/main.tsx web/public/kit/abox.js web/boxes/index.html web/package-lock.json brand/parts/badge.tsx brand/atlas/scene.ts \
  brand/marks/gen/favicon.svg cli/internal/look/tokens.json; do
  touch "$tmp/copy/$file"
  builds || fail "a newer $file did not make the web UI stale"
  touch -t 200001010000 "$tmp/copy/$file"
done
rm -f "$tmp/copy/web/src/main.tsx"
builds || fail "a deleted source did not make the web UI stale"
ok "an up-to-date web UI is left alone, and a changed or deleted source builds it again"

for target in "$WEB/index.html" "$DIST"; do
  origins=$(grep -rEaiohe '(https?|wss?|ftp)://[^"'"'"' <>)\\,;]+' "$target" 2>/dev/null | sort -u | grep -Ev "$ORIGINS" || true)
  [[ -z "$origins" ]] || fail "${target#"$REPO"/} names an origin that is not on the list above: $(head -n 3 <<<"$origins" | tr '\n' ' ')"
done
grep -Eiq '(src|href)=["'"'"']//' "$WEB/index.html" "$DIST/index.html" && fail "an index.html has a protocol-relative reference"
ok "no foreign origin in web/index.html or web/dist"

inline=$(grep -Eo '<script[^>]*>' "$DIST/index.html" | grep -v ' src="' || true)
[[ -z "$inline" ]] || fail "dist/index.html has an inline script, which the CSP forbids: $inline"
grep -Eqi ' on[a-z]+="' "$DIST/index.html" && fail "dist/index.html has an inline event handler"
while IFS= read -r ref; do
  case "$ref" in
    data:*) continue ;;
    /assets/*) [[ -f "$DIST/${ref#/}" ]] || fail "index.html names $ref, which is not in the build" ;;
    *) fail "index.html names ${ref:0:60}: only /assets/ files and data: icons are allowed" ;;
  esac
done < <(grep -Eo '(src|href)="[^"]+"' "$DIST/index.html" | sed -E 's/^(src|href)="//; s/"$//')
ok "index.html has no inline script and names only its own assets"


# web/dev/login.sh against a stub ssh: the token never rides in an ssh argument
mkdir -p "$tmp/bin"
TOKEN=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde
cat > "$tmp/bin/ssh" <<STUB
#!/usr/bin/env bash
printf '%s\n' "\$*" >> "$tmp/ssh.args"
case "\${STUB_MODE:-ok}" in
  ok) printf '{"tunnel":"ssh -N -L 49381:127.0.0.1:49381 tester@box","url":"http://127.0.0.1:49381/#grant=$TOKEN","expires_at":"2026-11-10T12:05:00Z"}\n' ;;
  password) echo "sudo: a password is required" >&2; exit 1 ;;
  junk) echo "not json" ;;
esac
STUB
chmod +x "$tmp/bin/ssh"
run_login() { PATH="$tmp/bin:$PATH" ABOX_WEB_SSH="-p 2223 tester@127.0.0.1" bash "$WEB/dev/login.sh" "$@"; }
link=$(run_login 2>/dev/null) || fail "login.sh failed against a box that answers"
[[ "$link" == "http://localhost:5173/#grant=$TOKEN" ]] || fail "login.sh printed '$link'"
link=$(run_login http://localhost:5199/ 2>/dev/null)
[[ "$link" == "http://localhost:5199/#grant=$TOKEN" ]] || fail "login.sh did not use the origin it was given: '$link'"
grep -qF -e "$TOKEN" "$tmp/ssh.args" && fail "the token appeared in an ssh argument"
grep -q -- '-p 2223 tester@127.0.0.1 sudo -n abox web --json' "$tmp/ssh.args" || fail "login.sh did not ask the box with sudo -n abox web --json: $(cat "$tmp/ssh.args")"
err=$(STUB_MODE=password run_login 2>&1 >/dev/null) && fail "login.sh succeeded against a box that wants a password"
grep -q 'passwordless sudo' <<<"$err" || fail "login.sh did not explain the sudo password: $err"
STUB_MODE=junk run_login >/dev/null 2>&1 && fail "login.sh accepted an answer that is not a link"
env -u ABOX_WEB_SSH PATH="$tmp/bin:$PATH" bash "$WEB/dev/login.sh" >/dev/null 2>&1 && fail "login.sh ran with no ABOX_WEB_SSH"
ok "login.sh prints the box's link for the Vite origin and reports its failures"

echo "web-dist: all ok"
