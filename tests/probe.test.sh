#!/usr/bin/env bash
# `abox probe llm` against the frozen recordings in cli/testdata/golden/box-secrets/probe (stdout and exit
# code; stderr is the Go CLI's wording, so only its message is compared). The LLM key reaches curl on stdin, never as an
# argument.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
GOLDEN="$REPO/cli/testdata/golden/box-secrets/probe"
ROOT=$(mktemp -d /tmp/abox-probe-test.XXXXXX)
export ABOX_TEST=1 TEST_LOG="$ROOT/test.log" PATH="$STUBS:$PATH" LC_ALL=C
trap 'rm -rf "$ROOT"' EXIT

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

if [[ -n "${ABOX_TEST_BIN:-}" ]]; then
  CLI=$ABOX_TEST_BIN
else
  # shellcheck source=/dev/null
  CLI=$(source "$REPO/tests/paths.sh" >/dev/null && printf '%s' "$ABOX_TEST_BIN") || fail "no abox binary for this tree (run tests/run.sh, or set ABOX_TEST_BIN)"
fi

CRED="$ROOT/creds"
mkdir -p "$CRED" "$ROOT/creds-empty"
printf 'fake-llm-key' > "$CRED/provider_deepseek"

normalize() {
  sed -E -e "s#$ROOT#<ROOT>#g"
}
section() { awk -v want="$2" '/^--- /{on = ($0 == "--- " want); next} on' "$1"; }

replay() {
  local name=$1 code=0 want_code err
  shift
  set +e
  CREDENTIALS_DIRECTORY="$CRED" "$CLI" probe "$@" > "$ROOT/out" 2> "$ROOT/err"
  code=$?
  set -e
  want_code=$(sed -n 's/^# exit: //p' "$GOLDEN/$name.txt")
  [[ "$code" == "$want_code" ]] || fail "$name: exit $code, recorded $want_code ($(cat "$ROOT/err"))"
  diff <(normalize < "$ROOT/out") <(section "$GOLDEN/$name.txt" stdout) > "$ROOT/diff" \
    || fail "$name: standard output differs from the recording:
$(cat "$ROOT/diff")"
  err=$(section "$GOLDEN/$name.txt" stderr)
  if [[ -n "$err" && "$want_code" != 2 ]]; then
    grep -qF "abox: $(normalize <<<"$err")" <(normalize < "$ROOT/err") || fail "$name: stderr $(cat "$ROOT/err"), recorded $err"
  fi
}

echo "== llm"
replay llm llm --credential provider_deepseek --base-url https://api.deepseek.com
CURL_MODELS_BODY='{"object":"list","data":[{"id":"deepseek-flash"},{"id":"deepseek-pro"}]}' \
  replay llm-models-ok llm --credential provider_deepseek --base-url https://api.deepseek.com --model deepseek-flash --model deepseek-pro
CURL_MODELS_BODY='{"object":"list","data":[{"id":"deepseek-flash"}]}' \
  replay llm-model-missing llm --credential provider_deepseek --base-url https://api.deepseek.com --model deepseek-max
CURL_CHAT_CODE=429 CURL_CHAT_BODY='{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}' \
  replay llm-balance llm --credential provider_deepseek --base-url https://api.deepseek.com --model deepseek-flash
CURL_CHAT_CODE=429 CURL_CHAT_BODY='{"error":{"message":"Insufficient balance for key fake-llm-key"}}' \
  replay llm-key-echo llm --credential provider_deepseek --base-url https://api.deepseek.com --model deepseek-flash
replay llm-missing-cred llm --credential no_such_key --base-url https://api.deepseek.com
replay llm-bad-option llm --credential provider_deepseek --bogus
ok "the model list, the per-model request, the balance warning, a key a provider echoes back, the refusals"

echo "== no server probe (the doctor asks the harness on agent-harness@1)"
set +e
CREDENTIALS_DIRECTORY="$CRED" "$CLI" probe server > "$ROOT/out" 2> "$ROOT/err"
code=$?
set -e
[[ "$code" == 2 ]] || fail "probe server: exit $code, want 2 ($(cat "$ROOT/err"))"
ok "probe server is gone"

echo "== outside a unit"
set +e
env -u CREDENTIALS_DIRECTORY "$CLI" probe llm --credential provider_deepseek > "$ROOT/out" 2> "$ROOT/err"
code=$?
set -e
[[ "$code" == 1 && ! -s "$ROOT/out" ]] && grep -q 'probe: CREDENTIALS_DIRECTORY is not set. Run the probe from a unit' "$ROOT/err" \
  || fail "outside a unit: exit $code $(cat "$ROOT/err")"
ok "refused, as cred-probe did"

echo "== no secret on a command line; the LLM key stays in the probe's own requests (no curl)"
: > "$TEST_LOG"
CURL_MODELS_BODY='{"object":"list","data":[{"id":"m1"}]}' CREDENTIALS_DIRECTORY="$CRED" \
  "$CLI" probe llm --credential provider_deepseek --base-url https://p.test --model m1 >/dev/null
grep -qx 'http GET https://p.test/models (bearer)' "$TEST_LOG" || fail "the model list was not asked with a key: $(cat "$TEST_LOG")"
grep -qx 'http POST https://p.test/chat/completions (bearer)' "$TEST_LOG" || fail "the model was not tried with a key: $(cat "$TEST_LOG")"
grep -q '^curl' "$TEST_LOG" && fail "curl ran: $(grep '^curl' "$TEST_LOG")"
grep -q 'fake-' "$TEST_LOG" && fail "a secret reached a command line: $(grep 'fake-' "$TEST_LOG")"
ok "the requests carry a key the stub never sees; no key in any argv"

echo "probe: all passed"
