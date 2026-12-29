#!/usr/bin/env bash
# The replays' masks (scripts/golden/lib.sh golden_standing): each per-run value becomes its placeholder.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=scripts/golden/lib.sh
. "$REPO/scripts/golden/lib.sh"
GOLDEN_VERSION=9.9.9

masked() {
  local got
  got=$(printf '%s\n' "$1" | golden_standing)
  [[ "$got" == "$2" ]] || fail "mask: $1 gave $got, want $2"
  ok "$1"
}

masked "abox-hook-x_up-123-4.service" "abox-hook-x_up-<PID>-4.service"
masked "abox-exports-x_123-4.service" "abox-exports-x_<PID>-4.service"
masked "unit abox-check-x_1-123-" "unit abox-check-x_1-<PID>-"
masked "abox-check-git-hub_12-4567.service" "abox-check-git-hub_12-<PID>.service"
masked "abox 9.9.9 ABOX_ARCH=arm64" "abox <VERSION> ABOX_ARCH=<ARCH>"
masked "\"key_sha256\": \"$(printf 'ab%.0s' {1..32})\"," '"key_sha256": "<SHA256>",'

# golden_reached_github: api.github.com or a 401 is the real GitHub's answer, but install/gh-rejected's own fake's 401
GOLDEN=$(mktemp -d "${TMPDIR:-/tmp}/abox-golden-test.XXXXXX")
trap 'rm -rf "$GOLDEN"' EXIT
mkdir -p "$GOLDEN/install/install" "$GOLDEN/diag"
echo '"error": "GitHub rejected the token (HTTP 401)"' > "$GOLDEN/install/install/gh-rejected.txt"
echo 'ok' > "$GOLDEN/diag/clean.txt"
[[ -z "$(golden_reached_github install diag)" ]] || fail "gh-rejected's loopback 401 read as the real GitHub: $(golden_reached_github install diag)"
ok "gh-rejected's 401 is its own fake's"
echo '"error": "GitHub rejected the token (HTTP 401)"' > "$GOLDEN/diag/other.txt"
echo 'GET https://api.github.com/user' > "$GOLDEN/install/install/net.txt"
got=$(golden_reached_github install diag | tr '\n' ' ')
[[ "$got" == "diag/other.txt install/install/net.txt " ]] || fail "the recordings that reached GitHub: $got"
ok "another 401 and api.github.com reached GitHub"
