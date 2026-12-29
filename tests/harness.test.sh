#!/usr/bin/env bash
# The box's harness, the one of runs that name none: `abox harness default` names it; a
# harness that is not installed is refused, naming its ext add. A second harness is added with its model,
# and the box's stays; the other's alias runs its own sign-in status; the box's is not removed while
# the other is installed; `harness default` switches, then the old one is removed. A bare box comes to run a harness by
# ext add.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-harness-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
HOME="$ROOT/home/tester"
export HOME
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/test-secrets.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# shellcheck disable=SC2046
bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") >"$ROOT/install.out" 2>&1 \
  || { tail -30 "$ROOT/install.out" >&2; fail "install failed"; }
CLI="$ROOT/opt/abox/bin/abox"
CONFIG="$HOME/.abox/config.json"
before=$(cat "$CONFIG")
jq -e '.extensions.opencode' "$CONFIG" >/dev/null || fail "the install's harness is not opencode: $(cat "$CONFIG")"

jq -e '.schema_version == 4 and .harness == "opencode"' "$CONFIG" >/dev/null || fail "the install names no default: $(cat "$CONFIG")"

echo "== harness default names the harness of runs that name none"
out=$("$CLI" harness default) || fail "harness default failed: $out"
[[ "$out" == "Runs that name no harness use OpenCode (opencode)." ]] || fail "harness default said: $out"
"$CLI" harness default opencode >"$ROOT/out" 2>&1 || fail "the same one again failed: $(cat "$ROOT/out")"
grep -qF "Runs that name no harness already use OpenCode (opencode)." "$ROOT/out" || fail "the same one again said: $(cat "$ROOT/out")"
ok "named; the same one again changes nothing"

echo "== a harness that is not installed is refused, naming its ext add"
for word in claude-code claude; do
  if "$CLI" harness default "$word" --yes >"$ROOT/out" 2>&1; then fail "harness default $word ran"; fi
  grep -qF "claude-code is not installed. Run sudo abox ext add claude-code" "$ROOT/out" || fail "$word: $(cat "$ROOT/out")"
done
[[ "$(cat "$CONFIG")" == "$before" ]] || fail "a refused default changed the configuration"
ok "refused by its id and its alias, nothing changed"

echo "== a second harness is added with its model; the box's stays"
"$CLI" ext add claude-code --model anthropic/claude-sonnet-5-5 --yes >"$ROOT/out" 2>&1 \
  || fail "ext add claude-code: $(cat "$ROOT/out")"
jq -e '.harness == "opencode" and (.extensions | has("opencode")) and .extensions["claude-code"].models.default == "anthropic/claude-sonnet-5-5"' \
  "$CONFIG" >/dev/null || fail "after the add: $(cat "$CONFIG")"
out=$("$CLI" harness default) || fail "harness default failed: $out"
[[ "$out" == "Runs that name no harness use OpenCode (opencode)."$'\n'"Claude (claude-code) is installed. Run sudo abox harness default claude-code to use it for them" ]] \
  || fail "harness default said: $out"
# it reaches Claude's own status, which ran (on a box) or exited (the gate has no agents' user to run it as); a refusal
# before it says neither
if ! "$CLI" claude status >"$ROOT/out" 2>&1; then
  grep -qF "Claude's status exited" "$ROOT/out" || fail "the alias: $(cat "$ROOT/out")"
fi
ok "Claude and OpenCode, runs that name none on OpenCode; Claude's alias runs its own status"

echo "== the box's harness stays while another is installed; the switch, then the old one's removal"
if "$CLI" ext remove opencode --yes >"$ROOT/out" 2>&1; then fail "the box's harness was removed while another is installed"; fi
grep -qF "Runs that name no harness use opencode. Run sudo abox harness default claude-code first, then remove opencode" "$ROOT/out" \
  || fail "the refusal: $(cat "$ROOT/out")"
"$CLI" harness default claude-code --yes >"$ROOT/out" 2>&1 || fail "harness default claude-code: $(cat "$ROOT/out")"
out=$("$CLI" harness default) || fail "harness default failed: $out"
# this install gave OpenCode no model (no --option opencode.models.default): the line names model set, not the switch
[[ "$out" == "Runs that name no harness use Claude (claude-code)."$'\n'"OpenCode (opencode) is installed with no model, so it runs nothing. Run sudo abox model set --harness opencode default <provider/model> to give it one" ]] \
  || fail "harness default said: $out"
"$CLI" ext remove opencode --yes >"$ROOT/out" 2>&1 || fail "ext remove opencode: $(cat "$ROOT/out")"
jq -e '.harness == "claude-code" and (.extensions | has("opencode") | not)' "$CONFIG" >/dev/null || fail "after the removal: $(cat "$CONFIG")"
ok "refused while the box's; switched; removed"

echo "== the last harness goes: a bare box; ext add makes the one added the box's"
"$CLI" ext remove claude-code --yes >"$ROOT/out" 2>&1 || fail "ext remove claude-code: $(cat "$ROOT/out")"
jq -e '(has("harness") | not) and (.extensions | has("claude-code") | not)' "$CONFIG" >/dev/null || fail "after the removal: $(cat "$CONFIG")"
out=$("$CLI" harness default) || fail "harness default on a bare box failed: $out"
[[ "$out" == *"This box has no harness."* ]] || fail "a bare box: $out"
"$CLI" ext add opencode --yes >"$ROOT/out" 2>&1 || fail "ext add opencode: $(cat "$ROOT/out")"
jq -e '.harness == "opencode"' "$CONFIG" >/dev/null || fail "after the add: $(cat "$CONFIG")"
out=$("$CLI" harness default) || fail "harness default failed: $out"
[[ "$out" == "Runs that name no harness use OpenCode (opencode)." ]] || fail "harness default said: $out"
ok "removed, then added: runs that name none use OpenCode"
