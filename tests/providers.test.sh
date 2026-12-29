#!/usr/bin/env bash
# The shims' side of the provider and model rules (the rules are Go's): stdin in, stdout and exit status out, the catalog
# (tests/stubs/opencode) asked once per question; the model wizard and the doctor's checks.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-providers-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH"
export OPENCODE_BIN_PATH="$STUBS/opencode" OPENCODE_STUB_LOG="$ROOT/opencode.log"
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$ROOT/etc/abox" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\n' > "$ROOT/etc/passwd"
printf 'root:x:0:\n' > "$ROOT/etc/group"

# shellcheck source=/dev/null
source "$REPO/tests/paths.sh"
# shellcheck source=/dev/null
source "$REPO/tests/shims.sh"
instance_init tester "$ROOT/home/tester"
abox_cli >/dev/null || { echo "FAIL: no abox binary for this tree (run tests/run.sh)" >&2; exit 1; }

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
seal() {
  mkdir -p "$ABOX_CREDSTORE"
  printf 'sealed-by-the-test-stub\n' > "$(cred_file "$1")"
  chmod 0600 "$(cred_file "$1")"
  instance_add_secret "$1" "$(cred_file "$1")" created
}

echo "== the binary's internal operations answer on stdout and by exit status"
cfg='{"extensions": {"opencode": {"models": {"default": "deepseek/flash", "small": "groq/s", "roles": {"builder": "moonshotai/k"}}}}}'
[[ "$(provider_default_id <<<"$cfg")" == "deepseek" && -z "$(provider_default_id <<<'{}')" ]] || fail "default provider"
provider_has_key deepseek && fail "no key yet"
seal provider_deepseek
provider_has_key deepseek || fail "deepseek's key"
[[ "$(_creds providers cred-name deepseek)" == provider_deepseek && "$(_creds providers cred-name groq)" == provider_groq ]] || fail "credential names"
seal provider_groq
[[ "$(_creds providers env-body <<<"$cfg")" == $'DEEPSEEK_API_KEY provider_deepseek\nGROQ_API_KEY provider_groq' ]] || fail "env body: $(_creds providers env-body <<<"$cfg")"
[[ "$(_creds providers credential-lines <<<"$cfg")" == "LoadCredentialEncrypted=provider_deepseek:$ABOX_CREDSTORE/abox-provider-deepseek.cred
LoadCredentialEncrypted=provider_groq:$ABOX_CREDSTORE/abox-provider-groq.cred" ]] || fail "credential lines: $(_creds providers credential-lines <<<"$cfg")"
[[ "$(_creds providers credential-pairs <<<"$cfg" | cut -f1 | paste -sd,)" == "provider_deepseek,provider_groq" ]] || fail "credential pairs"
# the catalog is the harness's: a configuration naming one with no model (with none there is no catalog)
oc='{"extensions": {"opencode": {}}}'
_creds providers model-info deepseek/deepseek-flash <<<"$oc" | jq -e '.found and .priced and .input == 0.15' >/dev/null || fail "model info"
[[ "$(_creds providers model-info groq/allam-2-7b <<<"$oc" | _creds providers model-notes groq/allam-2-7b | wc -l)" == 2 ]] || fail "model notes"
[[ "$(_creds providers models-configured <<<"$cfg" | paste -sd,)" == $'default\tdeepseek/flash,small\tgroq/s,role builder\tmoonshotai/k' ]] || fail "models configured"
_creds_truth providers has-key groq && ! _creds_truth providers has-key anthropic || fail "has-key"
ok "stdin in, stdout out, yes and no in the exit status"

echo "== a missing binary is an error, never a no"
# shellcheck disable=SC2034 # read by _creds_truth
if ( ABOX_TEST_HOOKS="$ROOT/no-such-binary"; _creds_truth providers has-key groq ) 2>"$ROOT/nobin.err"; then fail "the seam said yes without a binary"; fi
grep -q 'the test build of this tree is missing' "$ROOT/nobin.err" || fail "the missing binary was not said: $(cat "$ROOT/nobin.err")"
ok "the seam stops instead of answering"

echo "== the catalog is asked once per question by all the processes of this command"
rm -rf "${TMPDIR:-/tmp}/abox-hostcall.$ABOX_CATALOG_CACHE_KEY" # the cases above asked already
: > "$OPENCODE_STUB_LOG"
for _ in 1 2 3; do _creds providers env-body <<<"$cfg" >/dev/null; done
[[ "$(grep -c 'api integration.list' "$OPENCODE_STUB_LOG")" == 1 ]] \
  || fail "repeated questions must be answered from the shared cache: $(cat "$OPENCODE_STUB_LOG")"
[[ -d "${TMPDIR:-/tmp}/abox-hostcall.$ABOX_CATALOG_CACHE_KEY" ]] || fail "the shared cache is keyed by this command"
: > "$OPENCODE_STUB_LOG"
mkdir -m 0755 "${TMPDIR:-/tmp}/abox-hostcall.untrusted.$$"
for _ in 1 2; do ABOX_CATALOG_CACHE_KEY="untrusted.$$" _creds providers env-body <<<"$cfg" >/dev/null; done
[[ "$(grep -c 'api integration.list' "$OPENCODE_STUB_LOG")" == 2 ]] || fail "a cache directory with the wrong mode must not be trusted"
rm -rf "${TMPDIR:-/tmp}/abox-hostcall.untrusted.$$" "${TMPDIR:-/tmp}/abox-hostcall.$ABOX_CATALOG_CACHE_KEY"
ok "one answer per question across calls; a directory that is not ours (wrong mode) is not trusted"

echo "== the install wizard asks for the default and the small model"
export ABOX_TEST_PROMPTS="$ROOT/prompts"
wiz() { ABOX_SEED_MODEL="" ABOX_SEED_SMALL_MODEL=""; unset NON_INTERACTIVE ABOX_ADMIN_HOME; models_wizard > "$ROOT/wiz.err" 2>&1 || true; }
printf 'deepseek\ngroq/nope\ndeepseek/deepseek-flash\n\n' > "$ROOT/prompts"
wiz
[[ "$ABOX_SEED_MODEL" == "deepseek/deepseek-flash" && -z "$ABOX_SEED_SMALL_MODEL" ]] || fail "wizard result: '$ABOX_SEED_MODEL' '$ABOX_SEED_SMALL_MODEL'"
grep -q "is not a model reference" "$ROOT/wiz.err" || fail "a malformed answer was not explained"
grep -q "was not found for provider groq" "$ROOT/wiz.err" || fail "an unknown model was not explained"
grep -q 'default model deepseek/deepseek-flash: \$0.15 in' "$ROOT/wiz.err" || fail "the price was not shown"
grep -q 'needed before any work can start' "$ROOT/wiz.err" || fail "the wizard did not explain what is mandatory"
printf 'deepseek/deepseek-flash#nope\ndeepseek/deepseek-flash#max\n\n' > "$ROOT/prompts"
wiz
[[ "$ABOX_SEED_MODEL" == "deepseek/deepseek-flash#max" ]] || fail "wizard with a variant: '$ABOX_SEED_MODEL'"
grep -q 'default model deepseek/deepseek-flash#nope: model deepseek/deepseek-flash has no variant nope (its variants: none, low, high, max)' "$ROOT/wiz.err" \
  || fail "the unknown variant was not explained: $(cat "$ROOT/wiz.err")"
printf 'groq/openai/gpt-oss-20b\ngroq/allam-2-7b\n' > "$ROOT/prompts"
wiz
[[ "$ABOX_SEED_MODEL" == "groq/openai/gpt-oss-20b" && "$ABOX_SEED_SMALL_MODEL" == "groq/allam-2-7b" ]] || fail "wizard with a small model: '$ABOX_SEED_MODEL' '$ABOX_SEED_SMALL_MODEL'"
grep -q 'small model groq/allam-2-7b has no price' "$ROOT/wiz.err" || grep -q 'groq/allam-2-7b has no price' "$ROOT/wiz.err" || fail "the unpriced warning was not shown"
printf '\n' > "$ROOT/prompts"
wiz
[[ -z "$ABOX_SEED_MODEL" ]] || fail "skipping must leave no model"
grep -q 'sudo abox model set default <provider/model>' "$ROOT/wiz.err" || fail "the exact command to finish later was not given"
printf 'a\nb\nc\n' > "$ROOT/prompts"
wiz
[[ -z "$ABOX_SEED_MODEL" ]] && grep -q 'after 3 tries' "$ROOT/wiz.err" || fail "three bad answers must give up with the command"
printf 'deepseek/deepseek-flash\n' > "$ROOT/prompts"
( NON_INTERACTIVE=1 ABOX_SEED_MODEL="" models_wizard > "$ROOT/wiz.err" 2>&1 ) || true
[[ "$(cat "$ROOT/prompts")" == "deepseek/deepseek-flash" ]] || fail "--non-interactive must not consume prompts"
grep -q 'no default model was given' "$ROOT/wiz.err" || fail "non-interactive without a model must warn"
mkdir -p "$ROOT/adm/.abox"; printf '{"extensions": {"opencode": {"models": {"default": "groq/y"}}}}' > "$ROOT/adm/.abox/config.json"
( ABOX_ADMIN_HOME="$ROOT/adm" ABOX_SEED_MODEL="" models_wizard > "$ROOT/wiz.err" 2>&1 )
[[ "$(cat "$ROOT/prompts")" == "deepseek/deepseek-flash" ]] || fail "an existing default model must not be asked about again"
ABOX_SEED_MODEL="nosuch/m" models_wizard > "$ROOT/wiz.err" 2>&1 || true
grep -q 'Run sudo abox model set default .* later to fix it' "$ROOT/wiz.err" || fail "a bad --model must warn and go on: $(cat "$ROOT/wiz.err")"
printf 'groq/openai/gpt-oss-20b\n' > "$ROOT/prompts"
( ABOX_SEED_MODEL="" ABOX_SEED_CONFIG='{"model":"groq/y"}' models_wizard > "$ROOT/wiz.err" 2>&1 )
[[ "$(cat "$ROOT/prompts")" == "groq/openai/gpt-oss-20b" ]] || fail "a default model in ABOX_SEED_CONFIG is a model that was given: nothing to ask"
unset ABOX_TEST_PROMPTS ABOX_SEED_MODEL ABOX_SEED_SMALL_MODEL
ok "asks, re-asks, skips with the exact command, keeps an existing model, never prompts non-interactively"


echo "providers: all passed"
