# shellcheck shell=bash
# tests/lib/blocks.sh: sourced (bash) by tests/run.sh and tests/fast.sh after tests/bounded.sh, with REPO set: the
# runner's test files and the one way to run them.

# runner_unit_files: runner/test/*.test.ts except the e2e files, then each extension's own tests
# (extensions/ID/test/*.test.ts: the page tests are vitest's, web/vite.config.ts) and each example's
# (examples/NAME/test/*.test.ts), relative to runner/
runner_unit_files() {
  local f
  for f in "$REPO"/extensions/*/test/*.test.ts "$REPO"/examples/*/test/*.test.ts; do
    [[ -f "$f" ]] && printf '%s\n' "../${f#"$REPO"/}"
  done
  for f in "$REPO"/runner/test/*.test.ts; do
    case "${f##*/}" in e2e.test.ts | e2e-*) ;; *) printf '%s\n' "test/${f##*/}" ;; esac
  done
}

# e2e_files: runner/test/e2e.test.ts and runner/test/e2e-*.test.ts, relative to runner/
e2e_files() {
  local f
  for f in "$REPO"/runner/test/e2e.test.ts "$REPO"/runner/test/e2e-*.test.ts; do
    [[ -f "$f" ]] && printf '%s\n' "test/${f##*/}"
  done
  return 0
}

# runner_tsx FILE...: node's test runner over FILE... (relative to runner/), with RUNNER_TEST_ARGS (tests/bounded.sh)
runner_tsx() {
  ( cd "$REPO/runner" && ./node_modules/.bin/tsx --test "${RUNNER_TEST_ARGS[@]}" "$@" )
}
