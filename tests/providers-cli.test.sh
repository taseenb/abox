#!/usr/bin/env bash
# `abox provider list|login|logout|test`, the unit credential lines and the
# provider-env file. No secret is real.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-providers-cli-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH"
export OPENCODE_BIN_PATH="$STUBS/opencode" OPENCODE_STUB_LOG="$ROOT/opencode.log"
export ABOX_TREE="$REPO"
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$ROOT/etc/abox" "$ROOT/etc" "$ROOT/home/tester"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$ROOT/home/tester" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"

# shellcheck source=/dev/null
source "$REPO/tests/paths.sh"
# shellcheck source=/dev/null
source "$REPO/tests/shims.sh"
# shellcheck source=/dev/null
instance_init tester "$ROOT/home/tester"
CLI=$(abox_cli) || { echo "FAIL: no abox binary for this tree (run tests/run.sh)" >&2; exit 1; }
CRED="$ROOT/etc/credstore.encrypted"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
sum() { sha256sum "$1" | cut -d' ' -f1; }
deploy() { printf '%s' "$1" > "$ABOX_CONFIG_DEPLOYED"; }
reset_creds() { rm -rf "$CRED"; instance_init tester "$ROOT/home/tester"; : > "$TEST_LOG"; }
seal() {
  mkdir -p "$CRED"
  printf 'sealed-by-the-test-stub\n' > "$(cred_file "$1")"
  chmod 0600 "$(cred_file "$1")"
  instance_add_secret "$1" "$(cred_file "$1")" created
}

DEEPSEEK_CFG='{"providers": {"deepseek": {"models": {"deepseek-flash": {"modelID": "deepseek-flash"}}}}, "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash", "small": "groq/openai/gpt-oss-20b"}}}}'

echo "== list: no model, then a configuration"
out=$("$CLI" provider list) || fail "provider list failed with no config"
grep -q 'none: no model is configured' <<<"$out" || fail "an empty box must say so: $out"
deploy "$DEEPSEEK_CFG"
out=$("$CLI" provider list)
grep -E '^  deepseek +key MISSING +default model +\(DEEPSEEK_API_KEY\)' <<<"$out" >/dev/null || fail "deepseek line: $out"
grep -E '^  groq +key MISSING +small model +\(GROQ_API_KEY\)' <<<"$out" >/dev/null || fail "groq line: $out"
grep -q 'Run sudo abox provider login groq to add its key' <<<"$out" || fail "the way out is missing: $out"
ok "providers come from the configuration, their variable names from the catalog"

echo "== login seals a key per provider, probes it, and never prints it"
printf 'provider_deepseek=fake-deepseek-key\n' > "$ROOT/ds.env"
out=$("$CLI" provider login deepseek --secret-file "$ROOT/ds.env" 2>&1) || { echo "$out" >&2; fail "login deepseek failed"; }
exists "$CRED/abox-provider-deepseek.cred"
missing "$CRED/abox-llm-api-key.cred"
grep -q "✓ deepseek's key works · sealed" <<<"$out" || fail "the probe gate did not report: $out"
grep -q 'fake-deepseek-key' <<<"$out" && fail "login printed the key"
jq -e '.secrets.items[] | select(.name == "provider_deepseek") | .provenance == "created"' "$ABOX_INSTANCE" >/dev/null || fail "not recorded"
grep -q -- '--property=LoadCredentialEncrypted=provider_deepseek:' "$TEST_LOG" || fail "the probe did not load provider_deepseek"
out=$("$CLI" provider list)
grep -E '^  deepseek +key sealed' <<<"$out" >/dev/null || fail "list after login: $out"
ok "provider_deepseek sealed through a probe unit that loads only that credential"

echo "== a provider whose API abox cannot test is stored untested, and said so"
printf 'provider_groq=fake-groq-key\n' > "$ROOT/groq.env"
deploy '{"extensions": {"opencode": {"models": {"default": "anthropic/claude-x", "small": "deepseek/deepseek-flash"}}}}'
printf 'provider_anthropic=fake-anthropic-key\n' > "$ROOT/an.env"
out=$("$CLI" provider login anthropic --secret-file "$ROOT/an.env" 2>&1) || { echo "$out" >&2; fail "login anthropic failed"; }
exists "$CRED/abox-provider-anthropic.cred"
grep -q "anthropic's key is sealed. abox cannot test its API" <<<"$out" || fail "untested storage was not announced: $out"
ok "an Anthropic-style key is sealed without a probe, with a notice"

echo "== login refuses what cannot work, by reason"
deploy "$DEEPSEEK_CFG"
out=$("$CLI" provider login nosuch --secret-file "$ROOT/ds.env" 2>&1) && fail "unknown provider accepted"
grep -q "unknown provider 'nosuch'" <<<"$out" || fail "unknown: $out"
out=$("$CLI" provider login github-copilot --secret-file "$ROOT/ds.env" 2>&1) && fail "a reserved variable accepted"
grep -q 'reserves' <<<"$out" || fail "reserved: $out"
out=$("$CLI" provider login azure --secret-file "$ROOT/ds.env" 2>&1) && fail "azure accepted"
grep -q 'more than an API key' <<<"$out" || fail "extra values: $out"
out=$("$CLI" provider login 'Bad_Id' --secret-file "$ROOT/ds.env" 2>&1) && fail "a bad id accepted"
grep -q 'is not a provider id' <<<"$out" || fail "bad id: $out"
missing "$CRED/abox-provider-nosuch.cred"
missing "$CRED/abox-provider-github-copilot.cred"
ok "unknown, reserved-variable, several-values and malformed ids are refused with the reason"

echo "== a failed probe keeps the old key; a good one replaces it"
before=$(sum "$CRED/abox-provider-deepseek.cred")
printf 'provider_deepseek=fake-deepseek-key-2\n' > "$ROOT/ds2.env"
out=$(SYSTEMD_RUN_FAIL=1 "$CLI" provider login deepseek --secret-file "$ROOT/ds2.env" 2>&1) && fail "a failing probe replaced the key"
grep -q 'previous key is still active' <<<"$out" || fail "failure not explained: $out"
[[ "$before" == "$(sum "$CRED/abox-provider-deepseek.cred")" ]] || fail "a failed replacement changed the live credential"
touch -d '@0' "$CRED/abox-provider-deepseek.cred"
"$CLI" provider login deepseek --secret-file "$ROOT/ds2.env" >/dev/null 2>&1 || fail "a good replacement failed"
[[ "$(stat -c %Y "$CRED/abox-provider-deepseek.cred")" -gt 0 ]] || fail "a good replacement did not replace"
ok "login is probe-gated both ways"

echo "== --no-test stores without the probe"
: > "$TEST_LOG"
printf 'provider_groq=fake-groq-key\n' > "$ROOT/groq.env"
"$CLI" provider login groq --no-test --secret-file "$ROOT/groq.env" >/dev/null 2>&1 || fail "--no-test failed"
exists "$CRED/abox-provider-groq.cred"
grep -q '^systemd-run .* probe llm ' "$TEST_LOG" && fail "--no-test still ran a probe"
ok "--no-test"

echo "== test probes every referenced provider that has a key"
deploy "$DEEPSEEK_CFG"
out=$("$CLI" -v provider test 2>&1) || fail "provider test failed: $out"
grep -q 'llm: ok (deepseek-flash)' <<<"$out" || fail "the deepseek probe did not run: $out"
grep -q 'llm: ok (openai/gpt-oss-20b)' <<<"$out" || fail "the groq probe did not check its model: $out"
out=$("$CLI" provider test nokey 2>&1) && fail "testing a provider with no key must fail"
out=$(SYSTEMD_RUN_FAIL=1 "$CLI" provider test deepseek 2>&1) && fail "a failing probe must fail the test"
ok "pass/fail per provider; a named provider with no key fails"

echo "== logout is refused while something uses the provider"
out=$("$CLI" provider logout deepseek 2>&1) && fail "logout of the default model's provider accepted"
grep -q 'still used by default model' <<<"$out" || fail "logout refusal: $out"
out=$("$CLI" provider logout groq 2>&1) && fail "logout of the small model's provider accepted"
grep -q 'small model' <<<"$out" || fail "logout refusal (small): $out"
deploy '{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}'
"$CLI" provider logout groq >/dev/null 2>&1 || fail "logout of an unused provider failed"
missing "$CRED/abox-provider-groq.cred"
jq -e '[.secrets.items[].name] | index("provider_groq") == null' "$ABOX_INSTANCE" >/dev/null || fail "the manifest still records the key"
ok "a used provider cannot be removed; an unused one can"

echo "== units load the credentials of the referenced providers"
reset_creds
seal provider_deepseek
seal provider_groq
seal provider_unused
deploy "$DEEPSEEK_CFG"
# shellcheck disable=SC2034 # read by units_render_file
ABOX_USER=abox ABOX_GROUP=abox
# the core's agentd (the harness's unit takes the same list: RenderInput.HarnessKeys, cli/internal/ext's render tests)
unit=$(units_render_file "$REPO/systemd/abox-agentd.service")
grep -q "^LoadCredentialEncrypted=provider_deepseek:$CRED/abox-provider-deepseek.cred$" <<<"$unit" || fail "deepseek credential line"
grep -q "^LoadCredentialEncrypted=provider_groq:$CRED/abox-provider-groq.cred$" <<<"$unit" || fail "groq credential line"
grep -q 'provider_unused' <<<"$unit" && fail "a provider no model uses reached the unit"
grep -q '__ABOX_' <<<"$unit" && fail "an unreplaced placeholder is left in agentd's unit"
agentd=$(units_render_file "$REPO/systemd/abox-agentd.service")
grep -q "^LoadCredentialEncrypted=provider_deepseek:" <<<"$agentd" || fail "agentd does not load the provider key for redaction"
deploy '{"extensions": {"opencode": {"models": {"default": "openai/x"}}}}'
unit=$(units_render_file "$REPO/systemd/abox-agentd.service")
grep -q 'LoadCredentialEncrypted=provider_' <<<"$unit" && fail "a provider with no sealed key must add no line (systemd would refuse to start)"
ok "referenced and sealed only; none when nothing is sealed"

echo "== an unprivileged caller cannot look inside the credential store: the manifest answers"
reset_creds
seal provider_deepseek
seal provider_groq
deploy "$DEEPSEEK_CFG"
chmod 0600 "$CRED"   # no search bit: what an unprivileged user sees of /etc/credstore.encrypted (mode 0700, root)
out=$("$CLI" provider list 2>&1)
grep -E '^  deepseek +key sealed' <<<"$out" >/dev/null || { chmod 0755 "$CRED"; fail "provider list reports a sealed key as missing: $out"; }
grep -E '^  groq +key sealed' <<<"$out" >/dev/null || { chmod 0755 "$CRED"; fail "provider list (second provider): $out"; }
grep -q 'nothing will start work' <<<"$out" && { chmod 0755 "$CRED"; fail "a box with its keys must not warn that nothing can start: $out"; }
"$CLI" model show 2>&1 | grep -q 'MISSING' && { chmod 0755 "$CRED"; fail "model show reports a sealed key as missing"; }
out=$("$CLI" provider test nosuch 2>&1) && { chmod 0755 "$CRED"; fail "a provider that was never sealed must still be reported missing"; }
chmod 0755 "$CRED"
ok "keys the manifest records show as sealed to a caller who cannot search the store; an unknown one is still missing"

echo "providers-cli: all passed"
