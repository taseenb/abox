#!/usr/bin/env bash
# The web UI's own tests: in web/, `npm ci` when node_modules is missing or older than the lock
# file, then the typecheck (`npm run typecheck`, tsc --noEmit), eslint (`npm run lint`, an error fails it) and
# vitest (`npm test`): the views' and components' tests, the extensions' and the examples' page tests
# (extensions/ID/test/*.test.tsx, examples/NAME/test/*.test.tsx) and the golden of the page `abox ext init --page`
# writes (web/vite.config.ts, test.include). A change selects it for web/src, web/public, web/kit, web's package and
# build files, an extension's web/ or page test, examples/ and that golden (tests/select.sh). Needs
# the Node that web/package.json's engines names (26 or later) and npm (registry or cache); no Go build.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"

cd "$REPO/web"
[[ -f package.json && -f package-lock.json ]] || fail "no web/package.json and package-lock.json"
want=$(jq -r '.engines.node // ""' package.json | sed -nE 's/^>=([0-9]+).*/\1/p')
have=$(node --version 2>/dev/null | sed -nE 's/^v([0-9]+).*/\1/p') || true
[[ -n "$have" ]] || fail "no node on PATH"
[[ -z "$want" ]] || (( have >= want )) || fail "web/ wants node $want or later (package.json engines), this is $(node --version)"
ok "node $(node --version)"

if [[ ! -f node_modules/.package-lock.json || package-lock.json -nt node_modules/.package-lock.json ]]; then
  bounded 300 "web npm ci" npm ci --prefer-offline --no-audit --no-fund --loglevel=error >/dev/null || fail "npm ci failed"
  ok "npm ci"
else
  ok "node_modules is the lock file's (no npm ci)"
fi

TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-web-unit.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
bounded 300 "web typecheck" npm run --silent typecheck >"$TMP/tsc.log" 2>&1 || { tail -n 40 "$TMP/tsc.log" >&2; fail "the web UI does not typecheck"; }
ok "the typecheck (tsc --noEmit)"
bounded 300 "web eslint" npm run --silent lint >"$TMP/eslint.log" 2>&1 || { tail -n 40 "$TMP/eslint.log" >&2; fail "eslint finds errors in web/"; }
ok "eslint (npm run lint)"
# no colour (a gate's environment may force it), and any escape left is stripped before the summary is read
NO_COLOR=1 FORCE_COLOR=0 bounded 600 "web vitest" npm test --silent >"$TMP/vitest.raw" 2>&1 || { tail -n 60 "$TMP/vitest.raw" >&2; fail "vitest failed"; }
esc=$'\033'
sed -E "s/${esc}\[[0-9;]*[A-Za-z]//g" "$TMP/vitest.raw" > "$TMP/vitest.log"
summary=$(sed -nE 's/^ *Tests +([0-9]+ passed.*)$/\1/p' "$TMP/vitest.log" | tail -n 1)
files=$(sed -nE 's/^ *Test Files +([0-9]+ passed.*)$/\1/p' "$TMP/vitest.log" | tail -n 1)
[[ -n "$summary" ]] || { tail -n 30 "$TMP/vitest.log" >&2; fail "vitest printed no summary"; }
ok "vitest: $summary in $files files"
