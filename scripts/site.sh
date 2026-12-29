#!/usr/bin/env bash
# abox's site: the website (website/) at its root and the docs (site/) in docs/, as one folder of static files, which
# GitHub Pages serves at the address in website/site.config.json. Run by hand, or by an assistant; no workflow runs it.
#
#   scripts/site.sh build               build both parts and join them in dist/site
#   scripts/site.sh preview [PORT]      the same, then serve it on 127.0.0.1 (4343) until Ctrl-C; a later build shows at once
#   scripts/site.sh deploy [--from TAG] publish what is on main (or a release, to go back): a clean copy of it is built,
#                                       its tests run, the result replaces the branch gh-pages, and the command ends when the live
#                                       site has it
#   scripts/site.sh status              what is live, and whether main has something newer
#
# deploy never reads the files being edited, never touches a branch but gh-pages, and refuses while the repository is
# private (GitHub Pages needs a public one). gh-pages has always one commit, so a clone of abox stays small.
#
# For the tests: ABOX_SITE_REMOTE (another repository, never asked about on GitHub), ABOX_SITE_URL (where it is live),
# ABOX_SITE_WAIT (seconds to wait for it, 600), ABOX_SITE_SKIP_TESTS=1 (only with ABOX_SITE_REMOTE).
set -euo pipefail
unset CDPATH

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
OUT="$REPO/dist/site"
BRANCH=gh-pages
cd "$REPO"

die() { echo "site: $*" >&2; exit 1; }
say() { echo "site: $*" >&2; }
usage() { sed -n '5,11p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,3\}//'; exit "$1"; }

site_url() { node -p 'require(process.argv[1]).siteUrl' "$REPO/website/site.config.json"; }
live_url() { echo "${ABOX_SITE_URL:-$(site_url)}"; }
# field NAME: a value of the build.json on stdin, empty when there is none
field() { node -e 'let s = ""; process.stdin.on("data", (d) => (s += d)).on("end", () => { try { console.log(JSON.parse(s)[process.argv[1]] ?? ""); } catch { console.log(""); } })' "$1"; }
live_build() { curl -fsS --max-time 15 "$(live_url)/build.json?at=$(date +%s)" 2>/dev/null || true; }

# build_part DIR NAME: one part, its packages first when they are not there
build_part() {
  ( cd "$REPO/$1"
    [[ -d node_modules ]] || npm ci --prefer-offline --no-audit --no-fund --loglevel=error
    npm run build ) > "$REPO/dist/site-$2.log" 2>&1
}

build_parts() {
  mkdir -p "$REPO/dist"
  local w d ok=0
  build_part website website & w=$!
  build_part site docs & d=$!
  wait "$w" || { ok=1; tail -n 30 "$REPO/dist/site-website.log" >&2; say "the website does not build"; }
  wait "$d" || { ok=1; tail -n 30 "$REPO/dist/site-docs.log" >&2; say "the docs do not build"; }
  return "$ok"
}

# join: website/dist and site/dist as one folder, with what GitHub Pages and a search engine read; then its check
join() {
  local url version commit
  url=$(site_url)
  version=$(tr -d '[:space:]' < VERSION)
  commit=${SITE_COMMIT:-$(git rev-parse HEAD)}
  [[ -f website/dist/index.html && -f site/dist/index.html ]] || die "a part is not built: run scripts/site.sh build"
  [[ ! -e website/dist/docs ]] || die "website/dist has a docs folder: it would hide the docs"
  mkdir -p "$OUT"
  # the folder stays, so a preview that serves it sees the new files
  find "$OUT" -mindepth 1 -delete
  cp -R website/dist/. "$OUT/"
  cp -R site/dist "$OUT/docs"
  : > "$OUT/.nojekyll"
  echo "${url#https://}" > "$OUT/CNAME"
  printf 'User-agent: *\nAllow: /\n\nSitemap: %s/docs/sitemap-index.xml\n' "$url" > "$OUT/robots.txt"
  printf '{ "version": "%s", "commit": "%s" }\n' "$version" "$commit" > "$OUT/build.json"
  node scripts/site-check.mjs "$OUT"
}

build() { build_parts || exit 1; join; }

preview() {
  local port=${1:-4343}
  [[ "$port" =~ ^[0-9]+$ ]] || die "not a port: $port"
  build
  exec node scripts/site-serve.mjs "$OUT" "$port"
}

# wait_live COMMIT: until the live site has the build of COMMIT, then a few pages of each part
wait_live() {
  local commit=$1 url bound=${ABOX_SITE_WAIT:-600} start=$SECONDS path code
  url=$(live_url)
  say "waiting for $url to have it (up to $bound s)"
  until [[ "$(live_build | field commit)" == "$commit" ]]; do
    (( SECONDS - start < bound )) || die "$url does not have it after $bound s. The branch $BRANCH does: look at the repository's Settings, Pages"
    sleep "$(( bound < 30 ? 1 : 5 ))"
  done
  for path in / /docs/ /docs/security/ /docs/pagefind/pagefind.js /social-card.png /robots.txt; do
    code=$(curl -sS --max-time 15 -o /dev/null -w '%{http_code}' "$url$path") || code=none
    [[ "$code" == 200 ]] || die "$url$path answers $code"
  done
  code=$(curl -sS --max-time 15 -o /dev/null -w '%{http_code}' "$url/no-such-page") || code=none
  [[ "$code" == 404 ]] || die "$url/no-such-page answers $code, not 404"
}

deploy() {
  local from="" remote ref commit version work slug private old
  while [[ $# -gt 0 ]]; do
    case $1 in
      --from) [[ $# -ge 2 ]] || die "--from needs a tag, as v0.43.0"; from=$2; shift ;;
      *) die "unknown option: $1" ;;
    esac
    shift
  done
  remote=${ABOX_SITE_REMOTE:-$(git remote get-url origin)}
  if [[ -z "${ABOX_SITE_REMOTE:-}" ]]; then
    slug=$(sed -E 's#^(https://github\.com/|git@github\.com:)##; s#\.git$##' <<<"$remote")
    private=$(gh api "repos/$slug" --jq .private) || die "GitHub does not say whether $slug is public: is gh signed in?"
    [[ "$private" == false ]] || die "$slug is private, and GitHub Pages needs a public repository. Nothing was published"
  fi
  if [[ -n "$from" ]]; then
    git fetch -q "$remote" "refs/tags/$from" || die "no release $from"
  else
    git fetch -q "$remote" refs/heads/main || die "no branch main on $remote"
  fi
  ref=$(git rev-parse 'FETCH_HEAD^{commit}')

  work=$(mktemp -d "${TMPDIR:-/tmp}/abox-site.XXXXXX")
  # shellcheck disable=SC2064 # the folder of now
  trap "rm -rf '$work'" EXIT
  git clone -q --shared --no-checkout "$REPO" "$work/abox"
  git -C "$work/abox" checkout -q --detach "$ref"
  [[ -f "$work/abox/scripts/site.sh" ]] || die "${from:-main} is from before the site had this script"
  version=$(tr -d '[:space:]' < "$work/abox/VERSION")
  [[ "$version" != *-dev ]] || die "main is $version, not a release: the site would tell of what nobody can install"
  commit=$(git rev-parse --short=12 "$ref")
  say "building ${from:-main}: $version ($commit)"

  # each part's own tests build it from its lock file; they run together
  if [[ -n "${ABOX_SITE_REMOTE:-}" && "${ABOX_SITE_SKIP_TESTS:-0}" == 1 ]]; then
    (cd "$work/abox" && SITE_COMMIT=$ref bash scripts/site.sh build) || die "the site does not build. Nothing was published"
  else
    local w d ok=0
    (cd "$work/abox" && bash tests/website.test.sh) > "$work/website.log" 2>&1 & w=$!
    (cd "$work/abox" && bash tests/site.test.sh) > "$work/docs.log" 2>&1 & d=$!
    wait "$w" || { ok=1; tail -n 20 "$work/website.log" >&2; say "the website's tests failed"; }
    wait "$d" || { ok=1; tail -n 20 "$work/docs.log" >&2; say "the docs' tests failed"; }
    (( ok == 0 )) || die "nothing was published"
    (cd "$work/abox" && SITE_COMMIT=$ref bash scripts/site.sh join) || die "the joined site is not whole. Nothing was published"
  fi

  # one commit with no parent, in place of the branch's; the lease refuses when another deploy came in between
  old=$(git ls-remote "$remote" "refs/heads/$BRANCH" | cut -f1)
  local site="$work/abox/dist/site"
  git -C "$site" init -q
  git -C "$site" add -A
  git -C "$site" -c user.name="abox site" -c user.email=site@abox.invalid -c commit.gpgsign=false \
    commit -q -m "site: $version ($commit)"
  git -C "$site" push -q --force-with-lease="refs/heads/$BRANCH:$old" "$remote" "HEAD:refs/heads/$BRANCH" \
    || die "the push to $BRANCH was refused. The live site is as it was"
  wait_live "$ref"
  say "live: $(live_url) has $version ($commit)"
}

status() {
  local live main version
  live=$(live_build)
  [[ -n "$live" ]] || { echo "nothing is live at $(live_url)"; return 0; }
  version=$(field version <<<"$live")
  live=$(field commit <<<"$live")
  git fetch -q "${ABOX_SITE_REMOTE:-origin}" refs/heads/main || die "cannot read main"
  main=$(git rev-parse 'FETCH_HEAD^{commit}')
  echo "live at $(live_url): $version (${live:0:12})"
  if [[ "$live" == "$main" ]]; then
    echo "main has nothing newer"
  elif git cat-file -e "$live^{commit}" 2>/dev/null && git diff --quiet "$live" "$main" -- website site brand cli extensions VERSION; then
    echo "main is newer, with no change to the site"
  else
    echo "main (${main:0:12}) is newer: scripts/site.sh deploy publishes it"
  fi
}

cmd=${1:-}
[[ $# -eq 0 ]] || shift
case $cmd in
  build) [[ $# -eq 0 ]] || usage 2; build; say "built in dist/site" ;;
  join) join ;; # for deploy: both parts are built
  preview) preview "$@" ;;
  deploy) deploy "$@" ;;
  status) status ;;
  -h|--help) usage 0 ;;
  *) usage 2 ;;
esac
