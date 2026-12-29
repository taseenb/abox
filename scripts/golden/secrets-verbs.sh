#!/usr/bin/env bash
# Records the credential verbs' scenarios (`abox auth`, `provider`, `model`) into OUTDIR. Linux only (the Linux gate
# container), with dist/ built: bash scripts/golden/replay.sh secrets
#
# The probe/ recordings are frozen: tests/probe.test.sh replays them, and nothing records them.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: secrets-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
rm -rf "$OUT/auth" "$OUT/provider" "$OUT/model" "$OUT/provider2" "$OUT/model2" "$OUT/auth2" "$OUT/argv"
mkdir -p "$OUT/auth" "$OUT/provider" "$OUT/model" "$OUT/provider2" "$OUT/model2" "$OUT/auth2" "$OUT/argv"

STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-golden-secrets.XXXXXX)
export ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8
# OPENCODE_BIN_PATH stays unset until the installs are done: the installer writes its own shim to that path.
unset OPENCODE_BIN_PATH
unset SUDO_USER
trap 'chmod -R u+w "$ROOT" 2>/dev/null; rm -rf "$ROOT"' EXIT
# shellcheck source=scripts/golden/host.sh
source "$REPO/scripts/golden/host.sh"
# shellcheck source=scripts/golden/case.sh
source "$REPO/scripts/golden/case.sh"

normalize() {
  sed -E \
    -e "s#$OUT#<OUT>#g" \
    -e "s#$ROOT#<ROOT>#g" \
    -e "s#$REPO#<REPO>#g" \
    -e 's/abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+/abox-probe-<NAME>-<PID>-<RAND>/g' \
    -e 's/(abox-op-[a-z0-9_.-]+-)[0-9a-f]{8}/\1<RAND>/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z/<TIME>/g' \
    -e 's/expires=[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9:]{8} UTC/expires=<EXPIRY>/g' \
    -e 's/expires_in_days=-?[0-9]+/expires_in_days=<DAYS>/g' \
    -e 's/expires in -?[0-9]+ day/expires in <N> day/g'
}

capture() {
  local name=$1
  shift
  set +e
  "${CLI[@]}" "$@" > "$ROOT/c.out" 2> "$ROOT/c.err"
  CAP_CODE=$?
  set -e
  write_case "$name" "$@"
}

snap() {
  local dir=$1 n=$2
  {
    printf '# credstore\n'
    find "$ABOX_ROOT/etc/credstore.encrypted" -maxdepth 1 -type f -printf '%m %f\n' 2>/dev/null | LC_ALL=C sort
    printf '# instance .secrets\n'
    jq .secrets "$ABOX_ROOT/etc/abox/instance.json" | normalize
  } > "$OUT/$dir/snap-$n.txt"
}

install_world() { # install_world <seed-json or empty> <secret-file> [install args...] (ABOX_ROOT and HOME point at the world)
  [[ -n "$1" ]] && export ABOX_SEED_CONFIG=$1 || unset ABOX_SEED_CONFIG
  unset OPENCODE_BIN_PATH # the installer writes its own shim there (test mode); the stub takes over after the installs
  local file=$2
  shift 2
  bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$file") "$@" > "$ROOT/install.log" 2>&1 || {
    tail -40 "$ROOT/install.log" >&2
    echo "secrets-verbs: the install failed" >&2
    exit 1
  }
}

mkdir -p "$ROOT/curl" "$ROOT/home/tester" "$ROOT/etc"
cat > "$ROOT/curl/curl" <<SH
#!/bin/sh
case " \$* " in *"/healthz "*) printf '%s' '{"ok":true,"version":"0.0.1-golden"}'; exit 0 ;; esac
exec "$STUBS/curl" "\$@"
SH
cat > "$ROOT/curl/abox-test-http" <<SH
#!/bin/sh
case "\$2" in */healthz) printf '200\\n%s' '{"ok":true,"version":"0.0.1-golden"}'; exit 0 ;; esac
exec "$STUBS/abox-test-http" "\$@"
SH
chmod +x "$ROOT/curl/curl" "$ROOT/curl/abox-test-http"
export PATH="$ROOT/curl:$PATH" ABOX_ADMIN_USER=tester

# ---- world 1: the seeded box -----------------------------------------------------------------------------------------
export ABOX_ROOT="$ROOT" HOME="$ROOT/home/tester"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
mkdir -p "$ROOT/secret"
printf '# not a real credential\ngithub_token=fake-gh-token-one\nprovider_deepseek=fake-llm-key-one\n' > "$ROOT/secret/main.env"
printf 'github_token=fake-gh-token-two\n' > "$ROOT/secret/rotate.env"
printf 'provider_deepseek=fake-provider-key-two\nprovider_myprov=fake-myprov-key\n' > "$ROOT/secret/providers.env"
install_world '{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}' "$ROOT/secret/main.env"
CREDSTORE="$ABOX_ROOT/etc/credstore.encrypted"
CLI=("$ABOX_ROOT/opt/abox/bin/abox")
export OPENCODE_BIN_PATH="$STUBS/opencode" OPENCODE_STUB_LOG="$ROOT/opencode.log"

# the github extension's service on its socket (tests/lib/github-server.sh), once for world 1, as a box runs it
# shellcheck source=tests/lib/github-server.sh
. "$REPO/tests/lib/github-server.sh"
github_server_start || { echo "secrets-verbs: the github extension's service did not start" >&2; exit 1; }
capture auth/status auth status
# auth test runs the github extension's op named test: its GitHub is a closed loopback port
: > "$TEST_LOG"
ABOX_GITHUB_API=http://127.0.0.1:9 capture auth/test auth test
grep '^systemd-run ' "$TEST_LOG" | normalize | sort -u > "$OUT/argv/systemd-run-test.txt" || true
ABOX_GITHUB_API=http://127.0.0.1:9 capture auth/test-github auth test github
capture auth/test-no-op auth test mise
capture auth/test-bad-id auth test NOT_AN_ID

# github_token is sealed by its extension's own command (set_by): auth set refuses it before it reads a value, from a
# file or a prompt, and the world's token stays sealed for the cases below
capture auth/set-ok auth set github_token --secret-file "$ROOT/secret/rotate.env"
snap auth set-ok
printf 'fake-gh-token-prompted\n' > "$ROOT/secret/prompts.env"
ABOX_TEST_PROMPTS="$ROOT/secret/prompts.env" capture auth/set-prompt auth set github_token
snap auth set-prompt
capture auth/set-bogus auth set github
capture auth/set-no-kind auth set --secret-file "$ROOT/secret/rotate.env"

capture provider/list provider list
capture provider/test provider test
capture provider/test-named provider test deepseek
rm -f "$CREDSTORE/abox-provider-deepseek.cred"
capture provider/list-key-missing provider list
capture provider/test-no-key provider test
capture provider/login-ok provider login deepseek --secret-file "$ROOT/secret/providers.env"
snap provider login-ok
capture provider/login-rotate provider login deepseek --secret-file "$ROOT/secret/providers.env"
# the same key sealed again: a new ciphertext (the real encrypt's), a credentials input of the server and agentd
SYSTEMD_CREDS_SEALED=again capture provider/login-rotate-new provider login deepseek --secret-file "$ROOT/secret/providers.env"
# a box whose core units have no record yet: the apply cannot tell the new key from its own start, the login restarts them
tmp=$(mktemp)
jq 'del(.core.units)' "$ABOX_ROOT/etc/abox/instance.json" > "$tmp"
cat "$tmp" > "$ABOX_ROOT/etc/abox/instance.json"
rm -f "$tmp"
capture provider/login-rotate-unrecorded provider login deepseek --secret-file "$ROOT/secret/providers.env"
CURL_FAIL=1 capture provider/login-refused provider login deepseek --secret-file "$ROOT/secret/providers.env"
snap provider login-refused
capture provider/login-no-test provider login deepseek --secret-file "$ROOT/secret/providers.env" --no-test
CURL_FAIL=1 capture provider/test-fail provider test
capture provider/test-unknown-id provider test nosuch
capture provider/login-bad-id provider login 'NOT/ID'
capture provider/login-unknown provider login nosuch --secret-file "$ROOT/secret/providers.env"
capture provider/login-reserved provider login github-copilot --secret-file "$ROOT/secret/providers.env"
capture provider/login-extra provider login azure --secret-file "$ROOT/secret/providers.env"

for cfg in "$ABOX_ROOT/etc/abox/config.json" "$ROOT/home/tester/.abox/config.json"; do
  tmp=$(mktemp)
  jq '.providers.myprov = {env: ["MYPROV_API_KEY"], settings: {baseURL: "https://api.example"}, models: {m1: {modelID: "m1"}}}' "$cfg" > "$tmp"
  cat "$tmp" > "$cfg"
  rm -f "$tmp"
done
capture provider/login-custom provider login myprov --secret-file "$ROOT/secret/providers.env"
capture provider/logout-used provider logout deepseek
capture provider/logout-ok provider logout myprov
capture provider/logout-missing provider logout myprov

capture model/show model show
capture model/set-no-kind model set deepseek/deepseek-flash
capture model/set-badref model set default noflash
capture model/set-unknown model set default deepseek/nope
capture model/set-clear-default model set default --clear
capture model/set-default-notest model set default deepseek/deepseek-flash --no-test
capture model/set-default-test model set default deepseek/deepseek-flash
capture model/set-small model set small deepseek/deepseek-flash
CURL_CHAT_CODE=429 CURL_CHAT_BODY='{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}' \
  capture model/set-balance model set default deepseek/deepseek-flash
capture model/set-small-clear model set small --clear
rm -f "$CREDSTORE/abox-provider-deepseek.cred"
capture model/show-key-missing model show
capture model/set-no-key-login model set default deepseek/deepseek-flash --secret-file "$ROOT/secret/providers.env"
capture model/show-again model show

: > "$TEST_LOG"
capture provider/test-llm-argv provider test
grep '^systemd-run ' "$TEST_LOG" | normalize | sort -u > "$OUT/argv/systemd-run-llm.txt" || true
rm -f "$OUT/provider/test-llm-argv.txt"

# ---- world 2: the seedless box ---------------------------------------------------------------------------------------
export ABOX_ROOT="$ROOT/two" HOME="$ROOT/two/home/tester"
mkdir -p "$HOME" "$ROOT/two/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/two/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/two/etc/group"
printf 'github_token=fake-gh-token-one\n' > "$ROOT/secret/gh-only.env"
install_world '' "$ROOT/secret/gh-only.env" --non-interactive
CLI=("$ABOX_ROOT/opt/abox/bin/abox")
capture auth2/status auth status
capture provider2/list-none provider list
capture provider2/test-none provider test
capture model2/show-none model show
capture model2/set-unknown-provider model set default x/y

echo "secrets-verbs: wrote $(find "$OUT" -name '*.txt' | wc -l) files under $OUT" >&2
