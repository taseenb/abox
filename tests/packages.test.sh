#!/usr/bin/env bash
# Host packages and the harness's pinned npm package: package provenance, the pin's folder, idempotency. No network, no root.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-packages-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH"
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$ROOT/etc/abox"
printf 'root:x:0:0:root:/root:/bin/bash\n' > "$ROOT/etc/passwd"
printf 'root:x:0:\n' > "$ROOT/etc/group"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# shellcheck source=/dev/null
source "$REPO/tests/paths.sh"
# shellcheck source=/dev/null
source "$REPO/tests/shims.sh"

instance_init tester "$ROOT/home/tester"

echo "== package provenance"
DPKG_INSTALLED="jq rsync" packages_ensure jq rsync fake-tool >/dev/null
jq -e '.packages[] | select(.name == "jq") | .provenance == "pre-existing"' "$ABOX_INSTANCE" >/dev/null \
  || fail "an already-installed package was not recorded as pre-existing"
jq -e '.packages[] | select(.name == "fake-tool") | .provenance == "created"' "$ABOX_INSTANCE" >/dev/null \
  || fail "a package abox installed was not recorded as created"
grep -q 'apt-get install -y -qq fake-tool' "$TEST_LOG" || fail "the missing package was not installed"
ok "created vs pre-existing packages are recorded"


echo "== the harness's pinned binary (the test build's shim; the fetcher's checks: cli/internal/hostpkg/npm_test.go)"
opencode_install >/dev/null
[[ "$("$ABOX_TREE/opencode/bin/opencode" --version)" == "opencode v2.4.1" ]] || fail "the OpenCode shim does not run"
opencode_install | grep -q "already installed" || fail "a second fetch of the same pin was not a no-op"
ok "the pinned binary is in the harness's folder, once"

echo "packages/runtime tests passed"
