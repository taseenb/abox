# tests/paths.sh: sourced by a suite (bash): the binary the suites run in ABOX_TEST_BIN and ABOX_TEST_HOOKS, the tree's
# test build (tests/hooks.sh: a release reads no test switch, so a suite never runs one), and the box's paths
# (`abox internal paths`), exported. REPO is the suite's tree.
# shellcheck shell=bash
# shellcheck source=hooks.sh
. "$REPO/tests/hooks.sh"
abox_test_hooks "$REPO" || exit 1
ABOX_TEST_BIN=${ABOX_TEST_BIN:-$ABOX_TEST_HOOKS}
export ABOX_TEST_BIN
eval "$("$ABOX_TEST_HOOKS" internal paths)"
ABOX_SRC=$REPO
export ABOX_SRC
