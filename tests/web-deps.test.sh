#!/usr/bin/env bash
# The supply-chain guard of web/, site/ and website/: dependencies are an allow-list (DIR/ALLOWED_DEPS, in the same
# change), versions exact, the lockfile agrees and uses the public registry only, nothing runs at install time.
set -euo pipefail
# byte order for sort and comm: in a UTF-8 locale glibc's collation of @scoped/names makes comm refuse what sort wrote
export LC_ALL=C

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
RUNTIME_TREE_MAX=65

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

command -v jq >/dev/null || fail "jq is needed"

WEB_LISTED='(.dependencies // {})'
SITE_LISTED='[(.dependencies // {}), (.devDependencies // {})] | add'
EXACT='^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'

# unlisted PKG LISTED ALLOWED: the names in PKG's LISTED sections (a jq expression) that ALLOWED does not name
unlisted() {
  jq -r "$2 | keys[]" "$1" | sort -u | comm -23 - <(grep -Ev '^[[:space:]]*(#|$)' "$3" | sed -E 's/[[:space:]]+$//' | sort -u)
}
# inexact PKG: NAME@VERSION for every version that is not exact
inexact() {
  jq -r --arg re "$EXACT" '[(.dependencies // {}), (.devDependencies // {})] | add | to_entries[] | select(.value | test($re) | not) | "\(.key)@\(.value)"' "$1"
}

# check DIR LISTED: the guard over DIR (web, site or website), its allow-list covering the LISTED sections
check() {
  local dir=$1 listed=$2 pkg lock extra loose hooks section want have foreign unhashed count
  pkg=$REPO/$dir/package.json lock=$REPO/$dir/package-lock.json
  [[ -f "$pkg" && -f "$lock" && -f "$REPO/$dir/ALLOWED_DEPS" ]] || fail "$dir/package.json, $dir/package-lock.json and $dir/ALLOWED_DEPS must all exist"
  { jq -e . "$pkg" && jq -e . "$lock"; } >/dev/null || fail "$dir: package.json or package-lock.json is not valid JSON"

  extra=$(unlisted "$pkg" "$listed" "$REPO/$dir/ALLOWED_DEPS")
  [[ -z "$extra" ]] || fail "$dir: dependencies that are not on $dir/ALLOWED_DEPS: $(tr '\n' ' ' <<<"$extra")(adding one is a decision: name it in $dir/ALLOWED_DEPS, say why, run npm audit)"
  ok "$dir: every dependency it must list is on the allow-list"

  loose=$(inexact "$pkg")
  [[ -z "$loose" ]] || fail "$dir: versions that are not exact: $(tr '\n' ' ' <<<"$loose")"
  ok "$dir: every version is exact"

  hooks=$(jq -r '(.scripts // {}) | keys[] | select(. == "preinstall" or . == "install" or . == "postinstall" or . == "prepare" or . == "prepublish")' "$pkg")
  [[ -z "$hooks" ]] || fail "$dir: package.json runs a script at install time: $hooks"
  grep -qx 'ignore-scripts=true' "$REPO/$dir/.npmrc" || fail "$dir/.npmrc must set ignore-scripts=true"
  grep -qx 'save-exact=true' "$REPO/$dir/.npmrc" || fail "$dir/.npmrc must set save-exact=true"
  ok "$dir: no install-time script, and .npmrc turns third-party ones off"

  for section in dependencies devDependencies; do
    want=$(jq -S ".${section} // {}" "$pkg")
    have=$(jq -S ".packages[\"\"].${section} // {}" "$lock")
    [[ "$want" == "$have" ]] || fail "$dir: package-lock.json does not match package.json ($section): run npm install --package-lock-only"
  done
  ok "$dir: the lockfile matches package.json"

  foreign=$(jq -r '.packages | to_entries[] | select(.key != "" and (.value.inBundle // false | not)) | select((.value.resolved // "") | startswith("https://registry.npmjs.org/") | not) | "\(.key) -> \(.value.resolved // "none")"' "$lock")
  [[ -z "$foreign" ]] || fail "$dir: packages that do not resolve from https://registry.npmjs.org/: $(head -n 3 <<<"$foreign" | tr '\n' ';')"
  unhashed=$(jq -r '.packages | to_entries[] | select(.key != "" and (.value.inBundle // false | not)) | select((.value.integrity // "") == "") | .key' "$lock")
  [[ -z "$unhashed" ]] || fail "$dir: locked packages with no integrity hash: $(head -n 3 <<<"$unhashed" | tr '\n' ' ')"
  ok "$dir: the lockfile resolves from the public registry only, with integrity hashes"
}

check web "$WEB_LISTED"
count=$(jq '[.packages | to_entries[] | select(.key != "" and (.value.dev // false | not) and (.value.devOptional // false | not) and (.value.inBundle // false | not))] | length' "$REPO/web/package-lock.json")
(( count <= RUNTIME_TREE_MAX )) || fail "web: the runtime tree has $count packages (the lean set is at most $RUNTIME_TREE_MAX)"
ok "web: the runtime tree is $count packages (at most $RUNTIME_TREE_MAX)"
check site "$SITE_LISTED"
check website "$SITE_LISTED"

tmp=$(mktemp -d /tmp/abox-webdeps-test.XXXXXX)
trap 'rm -rf "$tmp"' EXIT
jq '.dependencies["left-pad"] = "1.3.0"' "$REPO/web/package.json" > "$tmp/pkg.json"
[[ "$(unlisted "$tmp/pkg.json" "$WEB_LISTED" "$REPO/web/ALLOWED_DEPS")" == "left-pad" ]] || fail "the allow-list check did not catch an added web dependency"
jq '.devDependencies["left-pad"] = "1.3.0"' "$REPO/site/package.json" > "$tmp/pkg.json"
[[ "$(unlisted "$tmp/pkg.json" "$SITE_LISTED" "$REPO/site/ALLOWED_DEPS")" == "left-pad" ]] || fail "the allow-list check did not catch an added site dependency"
jq '.devDependencies["left-pad"] = "1.3.0"' "$REPO/website/package.json" > "$tmp/pkg.json"
[[ "$(unlisted "$tmp/pkg.json" "$SITE_LISTED" "$REPO/website/ALLOWED_DEPS")" == "left-pad" ]] || fail "the allow-list check did not catch an added website dependency"
jq '.dependencies.react = "^19.3.1"' "$REPO/web/package.json" > "$tmp/pkg.json"
[[ "$(inexact "$tmp/pkg.json")" == "react@^19.3.1" ]] || fail "the exact-version check did not catch a caret range"
ok "the checks catch an added dependency (web, site and website) and a caret range"

echo "web-deps: all ok"
