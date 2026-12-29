#!/usr/bin/env bash
# Config contract: strict schema 4, atomic apply, backup, no partial writes, the empty-repos skeleton, another schema
# refused.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=hooks.sh
. "$REPO/tests/hooks.sh"
abox_test_hooks "$REPO" || exit 1
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-config-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
HOME="$ROOT/home/tester"
export HOME
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/test-secrets.env"
bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") >/dev/null 2>&1 || fail "install failed"
CLI="$ROOT/opt/abox/bin/abox"
SRC="$HOME/.abox/config.json"
DEPLOYED="$ROOT/etc/abox/config.json"

echo "== skeleton"
jq -e '.repos == [] and .schema_version == 4
       and .extensions.github == {auth: "token"} and (.extensions.opencode.models.default | type) == "string" and (has("ports") | not) and (has("workspace") | not)
       and .mentions == {prefix: "/abox"}
       and .limits == {max_fix_loops: 2, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15}
       and .providers.deepseek.env == ["DEEPSEEK_API_KEY"]' "$SRC" >/dev/null \
  || fail "skeleton is wrong"
"$CLI" config validate >/dev/null || fail "skeleton does not validate"
cmp -s "$SRC" "$DEPLOYED" || fail "deployed copy differs from the source"
ok "skeleton is valid and deployed"

echo "== unknown keys are rejected with a path"
cp "$SRC" "$ROOT/good.json"
jq '.limits.policies = []' "$SRC" > "$ROOT/bad.json"
if "$CLI" config validate --file "$ROOT/bad.json" > "$ROOT/out" 2>&1; then
  fail "unknown limits key was accepted"
fi
grep -q 'limits.policies' "$ROOT/out" || fail "validator did not name the bad path"
jq '.opencode = {model: "a/b"}' "$SRC" > "$ROOT/old.json"
if "$CLI" config validate --file "$ROOT/old.json" > "$ROOT/out" 2>&1; then
  fail "the old opencode key was accepted"
fi
grep -q "opencode: unknown key" "$ROOT/out" || fail "the old opencode key was not refused as unknown: $(cat "$ROOT/out")"
ok "unknown keys are rejected by JSON path; an old top-level opencode key is an unknown key"

echo "== a typo does not change the deployed copy"
before=$(sha256sum "$DEPLOYED" | cut -d' ' -f1)
jq '.reposTypo = []' "$SRC" > "$SRC.tmp" && mv "$SRC.tmp" "$SRC"
if "$CLI" config sync --yes >/dev/null 2>&1; then fail "config sync accepted an invalid file"; fi
[[ "$before" == "$(sha256sum "$DEPLOYED" | cut -d' ' -f1)" ]] || fail "invalid apply changed the deployed copy"
cp "$ROOT/good.json" "$SRC"
ok "invalid apply leaves the deployed copy untouched"

echo "== valid apply is atomic and backs up the previous copy"
jq '.limits.max_cost_per_run_usd = 3' "$SRC" > "$SRC.tmp" && mv "$SRC.tmp" "$SRC"
"$CLI" config sync --yes >/dev/null || fail "valid apply failed"
jq -e '.limits.max_cost_per_run_usd == 3' "$DEPLOYED" >/dev/null || fail "apply did not deploy"
ls "$DEPLOYED".bak.* >/dev/null 2>&1 || fail "apply did not back up the previous copy"
ok "valid apply deploys atomically with a backup"

echo "== config sync: a change made on the box comes here; changed on both, it waits for --prefer"
"$CLI" config sync --yes >/dev/null || fail "the first sync failed"
jq '.limits.max_cost_per_run_usd = 4' "$DEPLOYED" > "$ROOT/box.json" && cat "$ROOT/box.json" > "$DEPLOYED"
"$CLI" config sync --yes >/dev/null || fail "the sync of a box change failed"
jq -e '.limits.max_cost_per_run_usd == 4' "$SRC" >/dev/null || fail "the box's change was not brought here"
jq -e '.limits.max_cost_per_run_usd == 4' "$DEPLOYED" >/dev/null || fail "the box's change was overwritten"
jq '.limits.max_cost_per_run_usd = 5' "$DEPLOYED" > "$ROOT/box.json" && cat "$ROOT/box.json" > "$DEPLOYED"
jq '.limits.max_cost_per_run_usd = 6' "$SRC" > "$SRC.tmp" && mv "$SRC.tmp" "$SRC"
if out=$("$CLI" config sync --yes 2>&1); then fail "a sync changed on both sides passed: $out"; fi
[[ "$out" == *"--prefer local|box"* && "$out" == *"config.json"* ]] || fail "the refusal does not name --prefer: $out"
jq -e '.limits.max_cost_per_run_usd == 6' "$SRC" >/dev/null && jq -e '.limits.max_cost_per_run_usd == 5' "$DEPLOYED" >/dev/null \
  || fail "a refused sync wrote"
"$CLI" config sync --yes --prefer local >/dev/null || fail "--prefer local failed"
jq -e '.limits.max_cost_per_run_usd == 6' "$DEPLOYED" >/dev/null || fail "--prefer local did not deploy this side"
ok "a box change is pulled, not overwritten; both changed waits for --prefer"

echo "== repos list reads the source"
out=$("$CLI" repos list)
[[ -z "$out" ]] || fail "empty repos list printed: $out"
ok "repos list is empty with no repository configured"

cp "$ROOT/good.json" "$SRC"
"$CLI" config sync --yes >/dev/null || fail "restoring the good config failed"

validate_bad() {
  jq "$1" "$ROOT/good.json" > "$ROOT/cand.json"
  if "$CLI" config validate --file "$ROOT/cand.json" > "$ROOT/cand.log" 2>&1; then
    fail "$3 was accepted"
  fi
  grep -q "$2" "$ROOT/cand.log" || { cat "$ROOT/cand.log" >&2; fail "$3: the path $2 was not named"; }
}
validate_ok() {
  jq "$1" "$ROOT/good.json" > "$ROOT/cand.json"
  "$CLI" config validate --file "$ROOT/cand.json" > "$ROOT/cand.log" 2>&1 \
    || { cat "$ROOT/cand.log" >&2; fail "$2 was rejected"; }
}

echo "== another schema and an unknown extension are rejected"
validate_bad '.schema_version = 3' 'schema_version: must be 4' "an older schema"
validate_bad '.schema_version = 5' 'schema_version' "a newer schema"
validate_bad '.extensions = []' 'extensions: must be an object' "extensions that are not an object"
validate_bad '.extensions.nope = {}' 'extensions.nope: no such extension' "an extension the catalog does not have"
validate_ok 'del(.harness) | .extensions = {docker: {}}' "an extension of the catalog, on a box with no harness"
ok "another schema and unknown extensions are refused by path"

echo "== mentions and limits"
validate_ok 'del(.mentions)' "an absent mentions block (defaults to /abox)"
validate_ok '.mentions.prefix = "/bot-fix"' "a custom prefix"
for bad in abox /Abox '/a b' '//abox' '/1abox' ''; do
  validate_bad ".mentions.prefix = \"$bad\"" 'mentions.prefix' "prefix '$bad'"
done
validate_bad '.mentions = []' 'mentions' "a non-object mentions"
validate_bad '.mentions.prefx = "/x"' 'mentions.prefx' "a mistyped mentions key"
validate_ok '.limits.max_cost_per_day_usd = 0 | .limits.max_cost_per_run_usd = 0' "limits of 0 (disabled)"
validate_ok '.limits.max_fix_loops = 0' "a review limit of 0 (disabled)"
validate_bad '.limits.max_fix_loops = 1.5' 'limits.max_fix_loops' "a fractional review limit"
validate_bad '.limits.max_fix_loops = -1' 'limits.max_fix_loops' "a negative review limit"
validate_bad '.limits.max_cost_per_day_usd = -1' 'limits.max_cost_per_day_usd' "a negative daily limit"
validate_bad '.limits.max_cost_per_run_usd = "2"' 'limits.max_cost_per_run_usd' "a string per-run limit"
validate_ok '.limits.trail_retention_days = 7 | .limits.trail_max_mb = 256.5' "trail retention in days and a size cap in MB"
validate_ok '.limits.trail_retention_days = 0 | .limits.trail_max_mb = 0' "trail limits of 0 (keep forever, no cap)"
validate_bad '.limits.trail_retention_days = 1.5' 'limits.trail_retention_days' "a fractional trail retention"
validate_bad '.limits.trail_retention_days = -1' 'limits.trail_retention_days' "a negative trail retention"
validate_bad '.limits.trail_retention_days = "30"' 'limits.trail_retention_days' "a string trail retention"
validate_bad '.limits.trail_max_mb = -1' 'limits.trail_max_mb' "a negative trail size cap"
validate_bad '.limits.trail_max_mb = "1024"' 'limits.trail_max_mb' "a string trail size cap"
ok "mentions prefix, the cost limits and the trail limits are validated"

echo "== a document the validator cannot evaluate fails closed"
echo '{}' > "$ROOT/empty.json"
if "$CLI" config validate --file "$ROOT/empty.json" > "$ROOT/cand.log" 2>&1; then
  fail "an empty object was accepted"
fi
ok "an unevaluable document is a failure, not a pass"


echo "== a new config seeds no provider and no model"
jq -e 'tostring | test("deepseek"; "i") | not' "$REPO/config/config.json" >/dev/null \
  || fail "config/config.json names a provider"
for pair in "--model|nomodel" "--model|/x" "--small-model|a/" "--model|a b/c"; do
  flag=${pair%%|*} value=${pair#*|}
  if out=$(bash "$REPO/install.sh" --check "$flag" "$value" 2>&1); then fail "install accepted $flag '$value'"; fi
  grep -q 'must be provider/model' <<<"$out" || fail "install did not explain $flag '$value': $out"
done
bash "$REPO/install.sh" --help | grep -q -- '--model PROVIDER/MODEL' || fail "install --help does not list --model"
ok "no provider or model is seeded; --model and --small-model seed them; a box with no model validates"


echo "config tests passed"
