#!/usr/bin/env bash
# Credentials: namespaced sealed files, non-interactive acquisition, probes, a recovery that keeps the old value on
# failure. Never prints a secret.
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-auth-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH"
export OPENCODE_BIN_PATH="$STUBS/opencode" OPENCODE_STUB_LOG="$ROOT/opencode.log"
ROOTS=("$ROOT")
trap 'rm -rf "${ROOTS[@]}"' EXIT
mkdir -p "$ROOT/etc/abox" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\n' > "$ROOT/etc/passwd"
printf 'root:x:0:\n' > "$ROOT/etc/group"

# shellcheck source=/dev/null
source "$REPO/tests/paths.sh"
# shellcheck source=/dev/null
source "$REPO/tests/shims.sh"
export ABOX_BIN="$REPO/bin"
abox_cli >/dev/null || { echo "FAIL: no abox binary for this tree (run tests/run.sh)" >&2; exit 1; }
instance_init tester "$ROOT/home/tester"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

SECRET_FILE="$ROOT/secrets.env"
cat > "$SECRET_FILE" <<'EOF'
# not a real credential
github_token=fake-gh-token-one
provider_deepseek=fake-llm-key-one
EOF

echo "== non-interactive acquisition and namespaced files"
secret_load_source "$SECRET_FILE"
secret_acquire_all --non-interactive >/dev/null
# the chassis seals no extension's credential: the installer's --credential does (tests/lib/credential-args.sh)
missing "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
exists "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
missing "$ROOT/etc/credstore.encrypted/abox-llm-api-key.cred"
missing "$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred" # the opencode extension's add generates it
[[ "$(basename "$(cred_file provider_deepseek)")" == "abox-provider-deepseek.cred" ]] \
  || fail "provider_deepseek is not namespaced"
[[ "$(stat -c %a "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred")" == "600" ]] \
  || fail "a sealed credential is not 0600"
[[ "$(basename "$(cred_file opencode_server_password)")" == "abox-opencode-server-password.cred" ]] \
  || fail "the server password is not namespaced"
jq -e '.secrets.items | length == 1' "$ABOX_INSTANCE" >/dev/null || fail "credentials are not recorded"
jq -e '.secrets.items[] | select(.name == "provider_deepseek") | .file | endswith("abox-provider-deepseek.cred")' \
  "$ABOX_INSTANCE" >/dev/null || fail "the record does not point at the namespaced file"
ok "named, sealed, recorded and 0600"

echo "== no plaintext secret reaches a file abox writes"
if grep -R -q 'fake-gh-token-one\|fake-llm-key-one' "$ROOT/etc/credstore.encrypted" "$ROOT/etc/abox" 2>/dev/null; then
  fail "a plaintext secret was written to disk"
fi
ok "the credstore holds only sealed markers"

echo "== functional probes"
out=$(secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash)
grep -q 'llm: ok' <<<"$out" || fail "the llm probe failed"
if grep -q 'fake-llm-key-one' <<<"$out"; then fail "the llm probe printed the key"; fi
ok "llm probe succeeds without disclosure"

echo "== the llm probe checks that every configured model is listed"
list='{"object":"list","data":[{"id":"deepseek-flash"},{"id":"deepseek-pro"}]}'
out=$(CURL_MODELS_BODY="$list" secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash deepseek-pro) \
  || fail "the llm probe rejected models the provider lists"
grep -q 'llm: ok (deepseek-flash, deepseek-pro)' <<<"$out" || fail "the probe did not report the models it checked: $out"
if CURL_MODELS_BODY="$list" secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash deepseek-max > "$ROOT/llm-missing.log" 2>&1; then
  fail "the llm probe accepted a model the provider does not list"
fi
grep -q 'llm: model deepseek-max is not listed by the provider' "$ROOT/llm-missing.log" \
  || fail "the missing model was not named: $(cat "$ROOT/llm-missing.log")"
if grep -q 'fake-llm-key-one' "$ROOT/llm-missing.log"; then fail "the llm probe printed the key"; fi
out=$(CURL_MODELS_BODY='{"models":["deepseek-flash"]}' secret_probe_llm provider_deepseek https://api.deepseek.com nothing-listed) \
  || fail "a list in another shape failed the probe"
out=$(CURL_MODELS_BODY='<html>no</html>' secret_probe_llm provider_deepseek https://api.deepseek.com nothing-listed) \
  || fail "an unparseable list failed the probe"
out=$(CURL_MODELS_BODY='{"object":"list","data":[]}' secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash) \
  || fail "an empty list failed the probe"
ok "a listed model passes, an unlisted one fails by name, and an unreadable list is not a failure"

echo "== the llm probe sends each model one test request: no balance is a warning, a partial list is not a failure"
bal='{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}'
out=$(CURL_CHAT_CODE=429 CURL_CHAT_BODY="$bal" secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash) \
  || fail "a balance refusal failed the probe: the key is good and must still be sealed"
grep -q 'llm: WARNING model deepseek-flash: the provider refused a test request for lack of balance (HTTP 429: Insufficient balance or no resource package. Please recharge.)' <<<"$out" \
  || fail "the balance warning is missing or wrong: $out"
grep -q 'Runs on this model are blocked until the account has credit' <<<"$out" || fail "the warning does not say what it means: $out"
grep -q 'llm: ok (deepseek-flash)' <<<"$out" || fail "the key's result was lost behind the warning: $out"
out=$(CURL_CHAT_CODE=402 CURL_CHAT_BODY='{"error":{"message":"Insufficient Balance"}}' secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash) \
  || fail "an HTTP 402 failed the probe"
grep -q 'llm: WARNING model deepseek-flash: .*(HTTP 402: Insufficient Balance)' <<<"$out" || fail "a 402 is a balance warning: $out"
out=$(CURL_MODELS_BODY="$list" CURL_CHAT_CODE=200 secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash deepseek-pro)
grep -q 'WARNING' <<<"$out" && fail "a model that answers got a warning: $out"
out=$(CURL_MODELS_BODY="$list" CURL_CHAT_CODE=200 secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash deepseek-max) \
  || fail "a model that is missing from a partial list but answers failed the probe"
grep -q 'not listed' <<<"$out" && fail "a model that answers must not be called unlisted: $out"
out=$(CURL_MODELS_BODY="$list" CURL_CHAT_CODE=429 CURL_CHAT_BODY="$bal" secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-max) \
  || fail "an unlisted model refused for balance failed the probe"
grep -q 'llm: WARNING model deepseek-max' <<<"$out" || fail "unlisted + no balance is a warning: $out"
CURL_MODELS_BODY="$list" secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-max > "$ROOT/llm-unknown.log" 2>&1 && fail "an unknown model passed"
grep -q 'llm: model deepseek-max is not listed by the provider' "$ROOT/llm-unknown.log" || fail "unknown model: $(cat "$ROOT/llm-unknown.log")"
out=$(CURL_MODELS_BODY="$list" CURL_CHAT_CODE=429 CURL_CHAT_BODY='{"error":{"message":"The service may be temporarily overloaded, please try again later"}}' \
  secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash) || fail "an overloaded provider failed a good key"
grep -q 'llm: note model deepseek-flash: a test request got HTTP 429' <<<"$out" || fail "an unsettled test request is a note: $out"
grep -q 'WARNING' <<<"$out" && fail "overload is not a balance warning: $out"
# The key never reaches the output, even when a provider echoes it.
out=$(CURL_CHAT_CODE=429 CURL_CHAT_BODY='{"error":{"message":"Insufficient balance for key fake-provider-key"}}' secret_probe_llm provider_deepseek https://api.deepseek.com deepseek-flash)
grep -q 'fake-provider-key' <<<"$out" && fail "the probe printed the key a provider echoed: $out"
grep -q 'WARNING model deepseek-flash' <<<"$out" || fail "the echoed-key answer is still a balance warning: $out"
ok "balance is a warning that names the model, a partial list is not a failure, an unknown model still fails, the key stays out"

echo "== an acquisition records the sealing key mode"
jq 'del(.secrets.key)' "$ABOX_INSTANCE" > "$ABOX_INSTANCE.tmp" \
  && mv "$ABOX_INSTANCE.tmp" "$ABOX_INSTANCE"
jq -e '.secrets.key == null' "$ABOX_INSTANCE" >/dev/null || fail "could not clear the key mode"
rm -f "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
printf 'provider_deepseek=fake-llm-key-two\n' > "$ROOT/rotate.env"
secret_load_source "$ROOT/rotate.env"
secret_acquire_all --non-interactive >/dev/null
jq -e '.secrets.key == "host"' "$ABOX_INSTANCE" >/dev/null \
  || fail "the acquisition did not record the host sealing key mode"
ok "an acquisition records the sealing key mode"

echo "== TPM2 is preferred and recorded"
rm -f "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
printf 'provider_deepseek=fake-llm-key-three\n' > "$ROOT/tpm2.env"
secret_load_source "$ROOT/tpm2.env"
SECRET_KEY_MODE="" SYSTEMD_CREDS_TPM2=1 secret_acquire_all --non-interactive >/dev/null
jq -e '.secrets.key == "tpm2"' "$ABOX_INSTANCE" >/dev/null || fail "the TPM2 key mode was not recorded"
ok "the sealing key mode is recorded"

echo "== no provider key (a box with no usable model)"
new_root() {
  ROOT=$(mktemp -d /tmp/abox-auth-test.XXXXXX)
  ROOTS+=("$ROOT")
  export ABOX_ROOT="$ROOT" TEST_LOG="$ROOT/test.log"
  mkdir -p "$ROOT/etc/abox" "$ROOT/etc" "$ROOT/etc/credstore.encrypted"
  printf 'root:x:0:0:root:/root:/bin/bash\n' > "$ROOT/etc/passwd"
  printf 'root:x:0:\n' > "$ROOT/etc/group"
  ABOX_ETC=$ROOT/etc/abox
  export ABOX_CREDSTORE=$ROOT/etc/credstore.encrypted
  ABOX_INSTANCE=$ABOX_ETC/instance.json
  export ABOX_HOME=$ROOT/home/abox
  export ABOX_CONFIG_DEPLOYED=$ABOX_ETC/config.json
  export ABOX_STATE_DIR=$ROOT/var/lib/abox
  instance_init tester "$ROOT/home/tester"
}
new_root
printf 'github_token=fake-gh-token-four\n' > "$ROOT/only-gh.env"
secret_load_source "$ROOT/only-gh.env"
secret_acquire_all --non-interactive >/dev/null
missing "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
missing "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
missing "$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred"
ok "a missing provider key installs without a usable model"

echo "auth/secrets tests passed"
