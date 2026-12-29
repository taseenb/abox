# shellcheck shell=bash
# The suites' assertions, sourced by tests/*.test.sh: `fail MESSAGE` stops the suite, `ok MESSAGE` prints a passed
# check, `exists PATH...` and `missing PATH...` fail unless every PATH is there (is gone).
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { printf '  ok - %s\n' "$*"; }
exists() { local f; for f; do [[ -e "$f" ]] || fail "expected $f to exist"; done; }
missing() { local f; for f; do [[ ! -e "$f" ]] || fail "expected $f to be gone"; done; }
