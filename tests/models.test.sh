#!/usr/bin/env bash
# `abox model show|set`, the status line, the no-model/no-key warning, the doctor wording, the install wizard.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-models-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-deepseek-key\n' > "$ROOT/with-key.env"
printf 'github_token=fake-gh-token-test\n' > "$ROOT/gh-only.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

CLI="$ROOT/opt/abox/bin/abox"
SRC="$HOME/.abox/config.json"
CRED="$ROOT/etc/credstore.encrypted"

echo "== install with --model: the model is checked, a key is sealed, nothing is asked"
bash "$REPO/install.sh" --admin-user tester --non-interactive -v --model deepseek/deepseek-flash --small-model groq/openai/gpt-oss-20b \
  $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/with-key.env") > "$ROOT/install.log" 2>&1 || { tail -30 "$ROOT/install.log" >&2; fail "install with --model failed"; }
jq -e '.extensions.opencode.models.default == "deepseek/deepseek-flash" and .extensions.opencode.models.small == "groq/openai/gpt-oss-20b"' "$SRC" >/dev/null || fail "the flags did not seed the models"
exists "$CRED/abox-provider-deepseek.cred"
missing "$CRED/abox-provider-groq.cred"
grep -q 'provider groq has no key yet. Run sudo abox provider login groq to seal one' "$ROOT/install.log" || fail "the missing small-model key was not named"
export OPENCODE_BIN_PATH="$STUBS/opencode"
ok "flags seed the default and small model; the provider with no key says how to get one"

echo "== model show"
out=$("$CLI" model show 2>&1)
grep -E '^default +deepseek/deepseek-flash +sealed +0.15/0.6 ' <<<"$out" >/dev/null || fail "default line: $out"
grep -E '^small +groq/openai/gpt-oss-20b +MISSING +0.075/' <<<"$out" >/dev/null || fail "small line: $out"
grep -q '^! groq has no key for small. Run sudo abox provider login groq$' <<<"$out" || fail "the key command is missing: $out"
out=$("$CLI" status -v 2>&1)
grep -q 'Model:      deepseek/deepseek-flash (key sealed)' <<<"$out" || fail "status model line: $out"
grep -qE '^  Models      default   deepseek/deepseek-flash$' <<<"$out" || fail "status models row: $out"
ok "show lists each model with its key state and price; status carries the default model"

echo "== Memory costs are not counted, and the box says so only where Memory is installed"
notice='Memory costs are not included in the totals.'
grep -qF "$notice" "$ROOT/install.log" && fail "the installer talked about Memory costs on a box without Memory"
"$CLI" status -v 2>&1 | grep -qE "^  Memory: +Memory costs" && fail "status must not talk about Memory costs while Memory is off"
ok "the installer, status and model show stay quiet about Memory costs without Memory"

echo "== model set small: checked, the key is asked for, applied"
before=$(sha256sum "$SRC" | cut -d' ' -f1)
out=$("$CLI" model set small groq/nope 2>&1) && fail "an unknown model was accepted"
grep -q 'model nope was not found for provider groq' <<<"$out" || fail "unknown model: $out"
out=$("$CLI" model set small nosuch/x 2>&1) && fail "an unknown provider was accepted"
grep -q "not in the harness's catalog" <<<"$out" || fail "unknown provider: $out"
out=$("$CLI" model set small groq 2>&1) && fail "a malformed model was accepted"
out=$("$CLI" model set default github-copilot/x 2>&1) && fail "a provider that cannot work with one key was accepted"
grep -q 'reserves' <<<"$out" || fail "reserved-variable provider: $out"
[[ "$before" == "$(sha256sum "$SRC" | cut -d' ' -f1)" ]] || fail "a refused model changed the configuration"
printf 'provider_groq=fake-groq-key\n' > "$ROOT/groq.env"
: > "$TEST_LOG"
out=$("$CLI" model set small groq/allam-2-7b --secret-file "$ROOT/groq.env" 2>&1) || { echo "$out" >&2; fail "model set small failed"; }
grep -q '^systemd-run .* probe llm .*--model allam-2-7b' "$TEST_LOG" \
  || fail "the key was not tested on the model being set: $(grep '^systemd-run .* probe llm ' "$TEST_LOG")"
grep -q 'groq/allam-2-7b has no price; its cost counts as \$0 and the cost limits do not apply' <<<"$out" || fail "the unpriced warning: $out"
grep -q 'groq/allam-2-7b reports no tool use' <<<"$out" || fail "the no-tools warning: $out"
jq -e '.extensions.opencode.models.small == "groq/allam-2-7b"' "$SRC" >/dev/null || fail "the admin config was not updated"
jq -e '.extensions.opencode.models.small == "groq/allam-2-7b"' "$ROOT/etc/abox/config.json" >/dev/null || fail "the deployed config was not updated by the apply"
exists "$CRED/abox-provider-groq.cred"
grep -q 'LoadCredentialEncrypted=provider_groq:' "$ROOT/etc/systemd/system/abox-opencode.service" || fail "the server unit does not load the new provider's key"
grep -q 'GROQ_API_KEY provider_groq' "$ROOT/etc/abox/provider-env" || fail "provider-env does not map the new provider's key"
[[ "$(stat -c %a "$SRC")" == "600" ]] || fail "the admin config lost its mode"
ok "refused models change nothing; a good one is applied with its key, units and variable map"

echo "== a model newer than the catalog bundled with OpenCode is accepted from the current catalog"
out=$("$CLI" model set small groq/openai/gpt-oss-120b 2>&1) || { echo "$out" >&2; fail "a model only the current catalog knows was refused"; }
jq -e '.extensions.opencode.models.small == "groq/openai/gpt-oss-120b"' "$SRC" >/dev/null || fail "the newer model was not set"
"$CLI" model set small groq/allam-2-7b >/dev/null 2>&1 || fail "restoring the small model failed"
ok "the offline miss is retried against the current catalog before refusing"

echo "== model set on a provider whose key is sealed sends the model one test request: no balance is a warning"
bal='{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}'
: > "$TEST_LOG"
out=$(CURL_CHAT_CODE=429 CURL_CHAT_BODY="$bal" "$CLI" model set small groq/openai/gpt-oss-20b 2>&1) \
  || { echo "$out" >&2; fail "an account with no balance made model set fail: the model is valid and is set"; }
grep -q '^! model openai/gpt-oss-20b: the provider refused a test request for lack of balance (HTTP 429: Insufficient balance or no resource package. Please recharge.)' <<<"$out" \
  || fail "no balance warning at model set: $out"
out=$(CURL_CHAT_CODE=429 CURL_CHAT_BODY="$bal" "$CLI" model set small groq/openai/gpt-oss-20b -v 2>&1) || fail "model set -v failed"
grep -q 'llm: WARNING model openai/gpt-oss-20b: the provider refused a test request for lack of balance' <<<"$out" \
  || fail "no probe line under -v: $out"
jq -e '.extensions.opencode.models.small == "groq/openai/gpt-oss-20b"' "$SRC" >/dev/null || fail "the model was not set"
: > "$TEST_LOG"
out=$(CURL_CHAT_CODE=429 CURL_CHAT_BODY="$bal" "$CLI" model set small groq/allam-2-7b --no-test 2>&1) || fail "model set --no-test failed"
grep -q '^systemd-run .* probe llm ' "$TEST_LOG" && fail "--no-test still ran a probe"
grep -q 'lack of balance' <<<"$out" && fail "--no-test must not warn about balance: $out"
out=$("$CLI" model set small groq/allam-2-7b 2>&1) || fail "model set failed"
grep -q 'lack of balance' <<<"$out" && fail "a model that answers got a warning: $out"
grep -q '^systemd-run .* probe llm ' "$TEST_LOG" || fail "model set did not test the provider"
ok "model set warns about a missing balance (the model is still set), and --no-test skips the request"

echo "== model set default and --clear"
out=$("$CLI" model set default groq/openai/gpt-oss-20b 2>&1) || { echo "$out" >&2; fail "model set default failed"; }
jq -e '.extensions.opencode.models.default == "groq/openai/gpt-oss-20b"' "$ROOT/etc/abox/config.json" >/dev/null || fail "default not applied"
"$CLI" model set small --clear >/dev/null 2>&1 || fail "--clear failed"
jq -e '.extensions.opencode.models | has("small") | not' "$SRC" >/dev/null || fail "--clear left the small model"
out=$("$CLI" model set default --clear 2>&1) && fail "the default model must not be clearable"
grep -q "only the small model, the abox model and a role's model can be cleared" <<<"$out" || fail "default --clear message: $out"
"$CLI" model set default deepseek/deepseek-flash >/dev/null 2>&1 || fail "restoring the default failed"
ok "default replaced, small cleared, default never cleared"

echo "== model set --role: one role's model, set, applied, shown, answered in JSON, cleared"
out=$("$CLI" model set --role lead groq/openai/gpt-oss-20b --no-test 2>&1) || { echo "$out" >&2; fail "model set --role lead failed"; }
grep -q '^✓ lead → groq/openai/gpt-oss-20b  \$0.075 in / ' <<<"$out" || fail "the role's line: $out"
jq -e '.extensions.opencode.models.roles.lead == "groq/openai/gpt-oss-20b"' "$SRC" >/dev/null || fail "the role was not written: $(jq -c .extensions.opencode.models "$SRC")"
jq -e '.extensions.opencode.models.roles.lead == "groq/openai/gpt-oss-20b"' "$ROOT/etc/abox/config.json" >/dev/null || fail "the role was not applied"
out=$("$CLI" model show 2>&1)
grep -qE '^lead +groq/openai/gpt-oss-20b +sealed +0.075/' <<<"$out" || fail "model show does not list the role: $out"
out=$("$CLI" model set --role builder deepseek/deepseek-flash#high --no-test --json 2>/dev/null) || fail "model set --role --json failed"
jq -e '.target == "role" and .role == "builder" and .ref == "deepseek/deepseek-flash#high" and .found and .key_sealed and .applied' <<<"$out" >/dev/null \
  || fail "model set --role --json: $out"
before=$(sha256sum "$SRC" | cut -d' ' -f1)
out=$("$CLI" model set --role boss deepseek/deepseek-flash 2>&1) && fail "an unknown role was accepted"
grep -q -- '--role is one of triage, lead, builder, reviewer' <<<"$out" || fail "unknown role: $out"
out=$("$CLI" model set default --role lead deepseek/deepseek-flash 2>&1) && fail "default and --role together were accepted"
out=$("$CLI" model set --role lead deepseek/deepseek-flash#nope 2>&1) && fail "an unknown variant was accepted for a role"
grep -q 'has no variant nope' <<<"$out" || fail "a role's unknown variant: $out"
[[ "$before" == "$(sha256sum "$SRC" | cut -d' ' -f1)" ]] || fail "a refused role changed the configuration"
"$CLI" model set --role lead --clear >/dev/null 2>&1 || fail "--role lead --clear failed"
jq -e '.extensions.opencode.models.roles == {"builder": "deepseek/deepseek-flash#high"}' "$SRC" >/dev/null || fail "clearing lead: $(jq -c .extensions.opencode.models "$SRC")"
"$CLI" model set --role builder --clear >/dev/null 2>&1 || fail "--role builder --clear failed"
jq -e '.extensions.opencode.models | has("roles") | not' "$SRC" >/dev/null || fail "clearing the last role left roles: $(jq -c .extensions.opencode.models "$SRC")"
jq -e '.extensions.opencode.models | has("roles") | not' "$ROOT/etc/abox/config.json" >/dev/null || fail "the cleared roles were not applied"
ok "a role's model is set, applied, shown and cleared (roles goes with the last); a bad role, a pair or a bad variant change nothing"

echo "== model list (the harness's answer, kept for root by hostcall; --search, paged)"
export OPENCODE_STUB_LOG="$ROOT/stub.log"
: > "$OPENCODE_STUB_LOG"
out=$("$CLI" model list 2>&1) || { echo "$out" >&2; fail "model list failed"; }
grep -qE '^MODEL +\$ IN/OUT +CONTEXT +KEY +VARIANTS' <<<"$out" || fail "the catalog's header: $out"
grep -qE '^deepseek/deepseek-flash +0.15/0.6 +1M +sealed +none, low, high, max$' <<<"$out" || fail "the catalog's deepseek line: $out"
grep -qE '^groq/allam-2-7b +no price +4K +sealed +low, high$' <<<"$out" || fail "the catalog's allam line: $out"
grep -q '^9 models of 6 providers (the harness.s bundled catalog, built ' <<<"$out" || fail "the catalog's summary: $out"
grep -q '^opencode api model.list set=.*DEEPSEEK_API_KEY.*ZHIPU_API_KEY.* foreign=$' "$OPENCODE_STUB_LOG" || fail "model.list was not asked with every key variable: $(cat "$OPENCODE_STUB_LOG")"
[[ ! -e "$ROOT/var/lib/abox/catalog" ]] || fail "a catalog file was kept outside the harness's answers"
: > "$OPENCODE_STUB_LOG"
out=$("$CLI" model list --provider groq 2>&1) || fail "model list --provider failed"
[[ "$(grep -c '^groq/' <<<"$out")" == 2 ]] && ! grep -q '^deepseek/' <<<"$out" || fail "--provider groq: $out"
grep -q '^2 models of 1 provider (' <<<"$out" || fail "--provider groq's summary: $out"
json=$("$CLI" model list --json 2>/dev/null) || fail "model list --json failed"
jq -e '(.models | length) == 9 and .source == "bundled"
  and (.providers[] | select(.id == "deepseek") | .key_sealed and .testable and (.used_by | index("default model")))
  and (.providers[] | select(.id == "anthropic") | .testable | not)
  and (.providers[] | select(.id == "github-copilot") | .one_key | not)' <<<"$json" >/dev/null || fail "model list --json: $(head -c 600 <<<"$json")"
out=$("$CLI" model list --provider nosuch 2>&1) && fail "an unknown provider's catalog was answered"
grep -q 'provider nosuch is not in the harness.s catalog' <<<"$out" || fail "--provider nosuch: $out"
out=$("$CLI" model list --search FLASH 2>&1) || fail "model list --search failed"
[[ "$(grep -c '/' <<<"$out")" -ge 1 ]] && ! grep -q '^groq/' <<<"$out" && grep -q '^deepseek/deepseek-flash ' <<<"$out" || fail "--search FLASH: $out"
out=$("$CLI" model </dev/null 2>&1) || fail "model with no terminal failed: $out"
grep -q '^deepseek/deepseek-flash ' <<<"$out" && grep -q 'There is no terminal for the picker. Run sudo abox model set default|small|abox|--role ROLE' <<<"$out" \
  || fail "model with no terminal: $out"
unset OPENCODE_STUB_LOG
ok "model list lists every model with its price, context, key and variants; one provider; --search; --json"

echo "== model set never writes a configuration that would not validate"
cp "$SRC" "$ROOT/config.keep"
jq '.limits.max_fix_loops = "not-a-number"' "$ROOT/config.keep" > "$ROOT/config.bad"
cat "$ROOT/config.bad" > "$SRC"
bad_sum=$(sha256sum "$SRC" | cut -d' ' -f1)
out=$("$CLI" model set small groq/allam-2-7b --secret-file "$ROOT/groq.env" 2>&1) && fail "a model was written into an invalid configuration"
grep -q 'would not be valid with that model, so nothing was changed' <<<"$out" || fail "the refusal was not explained: $out"
[[ "$bad_sum" == "$(sha256sum "$SRC" | cut -d' ' -f1)" ]] || fail "the refused model changed the file"
cat "$ROOT/config.keep" > "$SRC"
ok "an invalid configuration is left as it was, with the reason"

echo "== a model with no price is named where the model is shown"
"$CLI" model set default groq/allam-2-7b >/dev/null 2>&1 || fail "model set default (unpriced) failed"
out=$("$CLI" status -v 2>&1)
grep -q 'warning: groq/allam-2-7b has no price; its cost counts as \$0 and the cost limits do not apply.' <<<"$out" || fail "status does not warn about the unpriced model: $out"
grep -qF 'Spend       unlimited · groq/allam-2-7b has no price' <<<"$out" || fail "status does not say the spend is unlimited: $out"
"$CLI" model set default deepseek/deepseek-flash >/dev/null 2>&1 || fail "restoring the default failed"
ok "status carries the unpriced-model warning"

echo "== model variants: checked against the catalog, kept in the reference, shown"
out=$("$CLI" model set default deepseek/deepseek-flash#max 2>&1) || { echo "$out" >&2; fail "model set default with a variant failed"; }
grep -q '^✓ default → deepseek/deepseek-flash #max  \$0.15 in / \$0.6 out per 1M$' <<<"$out" || fail "the variant's model was not priced: $out"
jq -e '.extensions.opencode.models.default == "deepseek/deepseek-flash#max"' "$SRC" >/dev/null || fail "the variant was not written: $(jq -c .extensions.opencode.models "$SRC")"
jq -e '.extensions.opencode.models.default == "deepseek/deepseek-flash#max"' "$ROOT/etc/abox/config.json" >/dev/null || fail "the variant was not applied"
out=$("$CLI" model show 2>&1)
grep -E '^default +deepseek/deepseek-flash#max +sealed +0.15/0.6 ' <<<"$out" >/dev/null || fail "model show's default line: $out"
grep -qE '^default .* none, low, high, max$' <<<"$out" || fail "model show does not list the variants: $out"
"$CLI" model show --json | jq -e '.models[] | select(.kind == "default") | .variants == ["none","low","high","max"] and .context == 1000000' >/dev/null || fail "model show --json: no variants or context"
before=$(sha256sum "$SRC" | cut -d' ' -f1)
out=$("$CLI" model set default deepseek/deepseek-flash#nope 2>&1) && fail "an unknown variant was accepted"
grep -q 'model deepseek/deepseek-flash has no variant nope (its variants: none, low, high, max)' <<<"$out" || fail "unknown variant: $out"
grep -q 'per 1M tokens' <<<"$out" && fail "an unknown variant's model was priced before the refusal: $out"
out=$("$CLI" model set default deepseek/deepseek-flash# 2>&1) && fail "an empty variant was accepted"
grep -q 'is not a model reference. Use provider/model or provider/model#variant' <<<"$out" || fail "empty variant: $out"
[[ "$before" == "$(sha256sum "$SRC" | cut -d' ' -f1)" ]] || fail "a refused variant changed the configuration"
out=$("$CLI" model set default deepseek/deepseek-v4-pro#max 2>&1) || { echo "$out" >&2; fail "a variant the catalog cannot list was refused"; }
grep -q 'variant max of deepseek/deepseek-v4-pro could not be checked against the harness.s catalog. The box checks it when the server starts' <<<"$out" || fail "the unchecked variant was not said: $out"
out=$("$CLI" model set default groq/allam-2-7b#high 2>&1) || { echo "$out" >&2; fail "an unpriced model's variant was refused"; }
grep -q 'groq/allam-2-7b#high has no price' <<<"$out" || fail "the unpriced variant's warning does not name the reference: $out"
jq '.extensions.opencode.models.default = "deepseek/deepseek-flash#nope"' "$ROOT/etc/abox/config.json" > "$ROOT/deployed.json"
cat "$ROOT/deployed.json" > "$ROOT/etc/abox/config.json"
out=$("$CLI" model show 2>&1)
grep -q '^! model deepseek/deepseek-flash has no variant nope (its variants: none, low, high, max)$' <<<"$out" || fail "model show does not name the unknown variant: $out"
"$CLI" model set default deepseek/deepseek-flash >/dev/null 2>&1 || fail "restoring the default failed"
ok "a listed variant is set and shown, an unknown or empty one refused, one the catalog cannot list said, an unpriced one warned"

echo "== a box with no model: stays up, warns everywhere, says what to do"
ROOT2=$(mktemp -d /tmp/abox-models-test2.XXXXXX)
trap 'rm -rf "$ROOT" "$ROOT2"' EXIT
export ABOX_ROOT="$ROOT2" TEST_LOG="$ROOT2/test.log" HOME="$ROOT2/home/tester"
unset OPENCODE_BIN_PATH
mkdir -p "$HOME" "$ROOT2/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT2/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT2/etc/group"
CLI="$ROOT2/opt/abox/bin/abox"; SRC="$HOME/.abox/config.json"; CRED="$ROOT2/etc/credstore.encrypted"
bash "$REPO/install.sh" --admin-user tester --non-interactive $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/gh-only.env") > "$ROOT2/install.log" 2>&1 \
  || { tail -30 "$ROOT2/install.log" >&2; fail "install with no model failed"; }
grep -q 'no default model was given' "$ROOT2/install.log" || fail "the installer did not warn about the missing model"
jq -e '(.extensions.opencode.models.default // "") == ""' "$SRC" >/dev/null || fail "a model appeared from nowhere"
export OPENCODE_BIN_PATH="$STUBS/opencode"
out=$("$CLI" status -v 2>&1)
grep -q 'Model:      not set (sudo abox model set default <provider/model>)' <<<"$out" || fail "status must say the model is not set: $out"
grep -qF '✗ No default model is set. Run sudo abox model set default <provider/model>' <<<"$out" || fail "status must name the problem: $out"
for c in "status" "config show" "repos list" "provider list" "model show" "auth status" "history"; do
  err=$("$CLI" $c 2>&1 >/dev/null || true)
  grep -q 'no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>' <<<"$err" \
    || fail "'abox $c' did not warn about the missing model: $err"
done
out=$("$CLI" doctor 2>&1) || { echo "$out"; fail "doctor must not fail a box that only has no model"; }
grep -q 'no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>' <<<"$out" || fail "doctor wording: $out"
out=$("$CLI" model show 2>&1)
grep -q '^No model is configured, so no work will start.$' <<<"$out" || fail "show with no model: $out"
ok "install warns; status, doctor and every command say the box has no model and name the command"

echo "== model set on a box with no model, for a provider whose API abox cannot test"
printf 'provider_anthropic=fake-anthropic-key\n' > "$ROOT2/an.env"
out=$("$CLI" model set default anthropic/claude-haiku-5-5 --secret-file "$ROOT2/an.env" 2>&1) || { echo "$out" >&2; fail "model set default failed"; }
grep -q "^✓ anthropic's key is sealed. abox cannot test its API$" <<<"$out" || fail "the untested notice: $out"
exists "$CRED/abox-provider-anthropic.cred"
err=$("$CLI" status 2>&1 >/dev/null)
grep -q 'nothing will start work' <<<"$err" && fail "a box with a model and a key must not warn: $err"
out=$("$CLI" status -v 2>&1)
grep -q 'Model:      anthropic/claude-haiku-5-5 (key sealed)' <<<"$out" || fail "status after set: $out"
ok "the first model is accepted, its key sealed untested, the warnings are gone"

echo "== a model whose provider has no key warns with the login command"
out=$("$CLI" model set default groq/openai/gpt-oss-20b 2>&1) || { echo "$out" >&2; fail "set without a key and without a TTY failed"; }
grep -q 'provider groq has no key yet, so the box cannot use groq/openai/gpt-oss-20b. Run sudo abox provider login groq' <<<"$out" || fail "no-key message: $out"
err=$("$CLI" status 2>&1 >/dev/null)
grep -q 'the default model.s provider groq has no key, so nothing will start work. Seal one with sudo abox provider login groq' <<<"$err" || fail "the every-command warning for a missing key: $err"
ok "no key, no TTY: applied, with the exact command; every command warns"

echo "== the wizard, through the installer"
ROOT3=$(mktemp -d /tmp/abox-models-test3.XXXXXX)
trap 'rm -rf "$ROOT" "$ROOT2" "$ROOT3"' EXIT
export ABOX_ROOT="$ROOT3" TEST_LOG="$ROOT3/test.log" HOME="$ROOT3/home/tester"
unset OPENCODE_BIN_PATH
mkdir -p "$HOME" "$ROOT3/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT3/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT3/etc/group"
SRC="$HOME/.abox/config.json"; CRED="$ROOT3/etc/credstore.encrypted"
printf 'not-a-model\ndeepseek/deepseek-flash\n\nfake-key-from-the-prompt\n' > "$ROOT3/prompts"
ABOX_TEST_PROMPTS="$ROOT3/prompts" bash "$REPO/install.sh" --admin-user tester -v $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/gh-only.env") > "$ROOT3/install.log" 2>&1 \
  || { tail -30 "$ROOT3/install.log" >&2; fail "install with the wizard failed"; }
grep -q 'needed before any work can start' "$ROOT3/install.log" || fail "the wizard did not explain the models"
grep -q "is not a model reference" "$ROOT3/install.log" || fail "the malformed answer was not explained"
jq -e '.extensions.opencode.models.default == "deepseek/deepseek-flash" and (.extensions.opencode.models | has("small") | not)' "$SRC" >/dev/null || fail "the answers did not become the configuration: $(jq -c .extensions.opencode.models "$SRC")"
exists "$CRED/abox-provider-deepseek.cred"
[[ ! -s "$ROOT3/prompts" ]] || fail "the wizard left answers unread: $(cat "$ROOT3/prompts")"
if grep -q 'fake-key-from-the-prompt' "$ROOT3/install.log"; then fail "the typed key reached the install log"; fi
ok "the wizard asked for the default model (re-asking a bad one), the small model (skipped) and the key, without echoing it"

echo "models: all passed"
