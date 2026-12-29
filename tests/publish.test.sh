#!/usr/bin/env bash
# scripts/site.sh, the site's one script, against a throwaway repository and a local "live" site (scripts/site-serve.mjs, which a hook
# of that repository feeds as GitHub Pages would): the joined site is whole and each planted fault fails its check
# (scripts/site-check.mjs); a deploy publishes main, or a release with --from, as the one commit of gh-pages, touches no
# other branch, and ends only when the live site has it; it refuses a private repository, a repository that GitHub does not know,
# a development version and a release from before the script, with nothing published. Works in a copy of the tree, so it can
# run beside the other suites.
# Needs node, npm (registry or cache), git, curl and Go (the docs' build).
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-publish-test.XXXXXX")
SERVER=""
trap '[[ -z "$SERVER" ]] || kill "$SERVER" 2>/dev/null || true; rm -rf "$TMP"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

# the tree of now, committed or not, as a repository of its own: main is a release, v9.9.8 the one before
mkdir -p "$TMP/repo" "$TMP/live" "$TMP/bin"
(cd "$REPO" && { git ls-files -z --cached --others --exclude-standard -- . ':!runner/test' | while IFS= read -r -d '' f; do [[ ! -f "$f" ]] || printf '%s\0' "$f"; done; } | tar --null -T - -cf -) | tar -xf - -C "$TMP/repo"
cd "$TMP/repo"
git init -q -b main && git config user.name test && git config user.email test@abox.invalid && git config commit.gpgsign false
echo 9.9.8 > VERSION && git add -A && git commit -q -m "release: 9.9.8" && git tag v9.9.8
echo 9.9.9 > VERSION && git commit -q -am "release: 9.9.9"
git init -q --bare -b main "$TMP/remote.git"
git push -q "$TMP/remote.git" main v9.9.8
main=$(git rev-parse HEAD) before=$(git rev-parse v9.9.8)
pages() { git -C "$TMP/remote.git" "$@"; }

node scripts/site-serve.mjs "$TMP/live" 0 > "$TMP/server" & SERVER=$!
for _ in $(seq 50); do [[ ! -s "$TMP/server" ]] || break; sleep 0.1; done
URL=$(sed 's|/$||' "$TMP/server")
[[ -n "$URL" ]] || fail "the local site does not start"
export ABOX_SITE_URL=$URL
[[ "$(bash scripts/site.sh status)" == "nothing is live at $URL" ]] || fail "status of a site that is not there"

# what stops a deploy before it builds: each with its reason, and nothing published
refused() { # refused WHAT WANT ENV... -- ARGS...
  local what=$1 want=$2 env=(); shift 2
  while [[ $1 != -- ]]; do env+=("$1"); shift; done; shift
  if env ${env[@]+"${env[@]}"} bash scripts/site.sh deploy "$@" > "$TMP/refused" 2>&1; then fail "deployed: $what"; fi
  grep -qF -- "$want" "$TMP/refused" || { cat "$TMP/refused" >&2; fail "$what: no \"$want\""; }
  [[ -z "$(pages branch --list gh-pages)" ]] || fail "$what published something"
}
git remote add origin https://github.com/acme/abox.git
printf '#!/bin/sh\n[ "$*" = "api repos/acme/abox --jq .private" ] && echo true\n' > "$TMP/bin/gh"
printf '#!/bin/sh\nexit 1\n' > "$TMP/bin/gh-out"
chmod +x "$TMP"/bin/*
refused "a private repository" "acme/abox is private" "PATH=$TMP/bin:$PATH" --
mv "$TMP/bin/gh-out" "$TMP/bin/gh"
refused "a repository GitHub does not show" "GitHub does not say whether acme/abox is public" "PATH=$TMP/bin:$PATH" --
refused "a release that is not there" "no release v1.2.3" "ABOX_SITE_REMOTE=$TMP/remote.git" -- --from v1.2.3
git switch -q -c old && git rm -q scripts/site.sh && git commit -q -m old && git tag v0.1.0 && git push -q "$TMP/remote.git" v0.1.0 && git switch -q main
refused "a release from before the script" "v0.1.0 is from before the site had this script" "ABOX_SITE_REMOTE=$TMP/remote.git" -- --from v0.1.0
echo 9.9.10-dev > VERSION && git commit -q -am dev && git push -q "$TMP/remote.git" main
refused "a development version" "main is 9.9.10-dev, not a release" "ABOX_SITE_REMOTE=$TMP/remote.git" --
git reset -q --hard "$main" && git push -q --force "$TMP/remote.git" main
ok "a private repository, one GitHub does not show, no such release, one from before the script and a development version publish nothing"

# a deploy whose site never comes up says so, and says where to look; the files being edited are not read
export ABOX_SITE_REMOTE=$TMP/remote.git ABOX_SITE_SKIP_TESTS=1
echo "not to be published" > website/public/draft.txt
if ABOX_SITE_WAIT=2 bounded 240 "deploy" bash scripts/site.sh deploy > "$TMP/first" 2>&1; then fail "a deploy ended well with nothing live"; fi
grep -qF "$URL does not have it after 2 s" "$TMP/first" || { tail -n 30 "$TMP/first" >&2; fail "the deploy failed, but not on the live site"; }
[[ "$(pages rev-list --count gh-pages)" == 1 && "$(pages log -1 --format='%s %ae' gh-pages)" == "site: 9.9.9 (${main:0:12}) site@abox.invalid" ]] || fail "gh-pages is not the one commit of 9.9.9"
[[ "$(pages rev-parse main)" == "$main" ]] || fail "the deploy moved main"
pages show gh-pages:build.json | grep -qF "\"version\": \"9.9.9\", \"commit\": \"$main\"" || fail "build.json does not name its commit"
[[ "$(pages show gh-pages:CNAME)" == "$(node -p 'new URL(require("./website/site.config.json").siteUrl).host')" ]] || fail "CNAME is not the site's address"
if pages show gh-pages:draft.txt >/dev/null 2>&1; then fail "a file that is not committed was published"; fi
ok "a deploy publishes main as gh-pages' one commit, and fails when the site does not come up"

# the joined site: whole as it is, and each planted fault fails
mkdir "$TMP/whole" && pages archive gh-pages | tar -xf - -C "$TMP/whole"
out=$(node scripts/site-check.mjs "$TMP/whole") || fail "the published site is not whole"
for fault in link place foreign placeholder noindex docs-link home-link cname missing card; do
  rm -rf "$TMP/planted" && cp -R "$TMP/whole" "$TMP/planted"
  home="$TMP/planted/index.html" docs="$TMP/planted/docs/index.html"
  case $fault in
    link) perl -pi -e 's|</body>|<a href="/docs/nowhere/">x</a></body>|' "$home"; want="nothing is at /docs/nowhere/" ;;
    place) perl -pi -e 's|</body>|<a href="/docs/security/#nowhere">x</a></body>|' "$home"; want="has no such place" ;;
    foreign) perl -pi -e 's|</body>|<img src="https://pictures.example/x.png"></body>|' "$docs"; want="loads https://pictures.example/x.png" ;;
    placeholder) echo 'https://abox.invalid/' >> "$TMP/planted/docs/llms.txt"; want="the placeholder abox.invalid" ;;
    noindex) perl -pi -e 's|<head>|<head><meta name="robots" content="noindex" />|' "$home"; want="leave it out" ;;
    docs-link) perl -pi -e 's|href="/docs/"|href="/docs/security/"|g' "$home"; want="does not link the docs" ;;
    home-link) perl -pi -e 's|<a href="/" |<a href="/docs/" |g' "$docs"; want="do not link the website" ;;
    cname) rm "$TMP/planted/CNAME"; want="no CNAME" ;;
    missing) rm "$TMP/planted/404.html"; want="no 404.html" ;;
    card) printf '\211PNG small, and long enough to be read' > "$TMP/planted/social-card.png"; want="is not a PNG of 1200 by 630" ;;
  esac
  if node scripts/site-check.mjs "$TMP/planted" > "$TMP/check" 2>&1; then fail "a planted $fault fault passed"; fi
  grep -qF -- "$want" "$TMP/check" || { head -5 "$TMP/check" >&2; fail "the planted $fault fault failed on something else"; }
done
ok "the joined site is whole (${out#site: }); ten planted faults each fail"

# with the live site fed by the branch: back to the release before, then status tells that main is newer
cat > "$TMP/remote.git/hooks/post-receive" <<HOOK
#!/bin/sh
unset GIT_DIR GIT_QUARANTINE_PATH
find "$TMP/live" -mindepth 1 -delete
git --git-dir="$TMP/remote.git" archive gh-pages | tar -xf - -C "$TMP/live"
HOOK
chmod +x "$TMP/remote.git/hooks/post-receive"
ABOX_SITE_WAIT=30 bounded 240 "deploy --from" bash scripts/site.sh deploy --from v9.9.8 > "$TMP/second" 2>&1 || { tail -n 30 "$TMP/second" >&2; fail "the deploy of a release failed"; }
grep -qF "live: $URL has 9.9.8 (${before:0:12})" "$TMP/second" || fail "the deploy does not say what is live"
[[ "$(pages rev-list --count gh-pages)" == 1 ]] || fail "gh-pages keeps the deploy before"
status=$(bash scripts/site.sh status)
[[ "$status" == "live at $URL: 9.9.8 "*"is newer: scripts/site.sh deploy publishes it" ]] || fail "status: $status"
ok "deploy --from goes back to a release and ends when it is live; status says that main is newer"

# the local server answers as GitHub Pages does
code() { curl -s -o /dev/null -w '%{http_code} %{redirect_url}' --path-as-is "$URL$1"; }
[[ "$(code /docs/)" == "200 " && "$(code /docs)" == "301 $URL/docs/" && "$(code /no-such-page)" == "404 " ]] || fail "the local site: $(code /docs/), $(code /docs), $(code /no-such-page)"
echo secret > "$TMP/secret.txt"
[[ "$(code /../secret.txt)" == "404 " && "$(code /%2e%2e/secret.txt)" == "404 " && "$(code /..%2fsecret.txt)" == "404 " ]] || fail "the local site serves a file outside its folder"
ok "the preview serves its folder only, with 404.html for the rest"

echo "publish: all ok"
