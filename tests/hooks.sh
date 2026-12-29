# tests/hooks.sh: sourced (bash). abox_test_hooks REPO sets ABOX_TEST_HOOKS to REPO's test build (tag aboxtesthooks:
# the test switches and hidden `internal` operations), rebuilt on every call since it embeds data files too (Go's cache
# keeps it short). An exported ABOX_TEST_HOOKS that runs is kept.
# shellcheck shell=bash
abox_test_hooks() {
  local repo=$1 version pin os arch bin out
  if [[ -n "${ABOX_TEST_HOOKS:-}" && -x "$ABOX_TEST_HOOKS" ]]; then
    export ABOX_TEST_HOOKS
    return 0
  fi
  command -v go >/dev/null 2>&1 || { echo "FAIL: the test build needs Go (tests/hooks.sh)" >&2; return 1; }
  version=$(tr -d '[:space:]' < "$repo/VERSION")
  pin=$(awk '$1 == "go" { print $2; exit }' "$repo/cli/go.mod")
  os=$(GOTOOLCHAIN="go$pin" go env GOOS) && arch=$(GOTOOLCHAIN="go$pin" go env GOARCH) || return 1
  bin="$repo/dist/abox-testhooks_${version}_${os}_${arch}"
  out=$(bash "$repo/scripts/build.sh" --testhooks --out "$repo/dist" 2>&1) \
    || { printf '%s\n' "$out" >&2; echo "FAIL: the test build of $repo did not build" >&2; return 1; }
  ABOX_TEST_HOOKS=$bin
  export ABOX_TEST_HOOKS
}
