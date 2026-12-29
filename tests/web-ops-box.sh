#!/usr/bin/env bash
# tests/web-ops-box.sh ROOT: a box installed under ROOT with the suites' stubs, for runner/test/web-ops-e2e.test.ts
# (default model deepseek/deepseek-flash with its key, Memory off). The tree's test build (dist/abox-testhooks_*) must exist.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
ROOT=${1:?usage: web-ops-box.sh ROOT}
STUBS="$REPO/tests/stubs"
# the runner's tests point ABOX_INSTANCE away from the host: this box's is under ROOT
unset ABOX_INSTANCE
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
umask 022
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
secrets=$(mktemp "${TMPDIR:-/tmp}/abox-wob.XXXXXX")
trap 'rm -f "$secrets"' EXIT
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-deepseek-key\n' > "$secrets"
bash "$REPO/install.sh" --admin-user tester --non-interactive --model deepseek/deepseek-flash $(bash "$REPO/tests/lib/credential-args.sh" "$secrets") \
  > "$ROOT/install.log" 2>&1 || { tail -30 "$ROOT/install.log" >&2; echo "FAIL: the install under $ROOT failed" >&2; exit 1; }
