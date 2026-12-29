#!/usr/bin/env bash
# brand/ (the one source of abox's look): its tokens, that every generated file is the build of it (node
# brand/build.mjs --check), its parts and its drawings. Runs brand/*.test.mjs; needs node.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

command -v node >/dev/null || fail "brand: node is not installed"
exists "$REPO/brand/tokens.json" "$REPO/brand/build.mjs"
node --test "$REPO"/brand/*.test.mjs >"${TMPDIR:-/tmp}/abox-brand-test.$$.log" 2>&1 || {
  cat "${TMPDIR:-/tmp}/abox-brand-test.$$.log" >&2
  rm -f "${TMPDIR:-/tmp}/abox-brand-test.$$.log"
  fail "brand/*.test.mjs"
}
rm -f "${TMPDIR:-/tmp}/abox-brand-test.$$.log"
ok "brand/*.test.mjs: the tokens, the build, the parts, the drawings"
