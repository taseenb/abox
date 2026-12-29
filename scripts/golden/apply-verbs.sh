#!/usr/bin/env bash
# Records `config sync` on two boxes (seeded; seedless) into OUTDIR. Linux gate container: replay.sh apply
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: apply-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
rm -rf "$OUT/apply" "$OUT/apply2"
mkdir -p "$OUT/apply" "$OUT/apply2"

STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-golden-apply.XXXXXX)
export ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8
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
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z/<TIME>/g' \
    -e 's/\.bak\.[0-9]{8}T[0-9]{6}Z/.bak.<STAMP>/g' \
    -e 's/config-[0-9]{8}T[0-9]{6}Z/config-<STAMP>/g' \
    -e 's/done in [0-9]+s/done in <N>s/g' \
    -e 's#/tmp/abox-probe-creds\.[A-Za-z0-9]+#<CREDDIR>#g'
}

capture() {
  local name=$1
  shift
  # the backup rings name copies by the second (.bak.<UTC>): each case starts in a new second
  sleep 1
  : > "$TEST_LOG"
  set +e
  "${CLI[@]}" "$@" > "$ROOT/c.out" 2> "$ROOT/c.err"
  CAP_CODE=$?
  set -e
  write_case "$name" "$@"
}

show() {
  printf '## %s\n' "$1"
  if [[ -f "$2" ]]; then normalize < "$2"; else printf '(missing)\n'; fi
}

snap() {
  local dir=$1 n=$2
  {
    show abox-opencode.service "$ABOX_ROOT/etc/systemd/system/abox-opencode.service"
    show abox-agentd.service "$ABOX_ROOT/etc/systemd/system/abox-agentd.service"
    show opencode.jsonc "$ABOX_ROOT/etc/abox/opencode/opencode.jsonc"
    show provider-env "$ABOX_ROOT/etc/abox/provider-env"
    show config.json "$ABOX_ROOT/etc/abox/config.json"
    printf '## workspace\n'
    { find "$ABOX_ROOT/home/abox/repos" -mindepth 1 -maxdepth 2 2>/dev/null || true; } | normalize | LC_ALL=C sort
    printf "## service account's user units\n"
    { find "$ABOX_ROOT/home/abox/.config/systemd/user" -mindepth 1 2>/dev/null || true; } | normalize | LC_ALL=C sort
    printf "## service account's workspace\n"
    { find "$ABOX_ROOT/home/abox/workspace" -mindepth 1 -maxdepth 2 2>/dev/null || true; } | normalize | LC_ALL=C sort
    printf '## backups\n'
    printf 'opencode.jsonc.bak: %s\n' "$(find "$ABOX_ROOT/etc/abox/opencode" -maxdepth 1 -name 'opencode.jsonc.bak.*' | wc -l)"
    printf 'config.json.bak: %s\n' "$(find "$ABOX_ROOT/etc/abox" -maxdepth 1 -name 'config.json.bak.*' | wc -l)"
    printf '## manifest\n'
    jq '{files: ((.files // []) | unique_by(.path)), units: (.units // [])}' "$ABOX_ROOT/etc/abox/instance.json" | normalize
    printf '## calls\n'
    grep -E '^(systemctl|systemd-run|gh) ' "$TEST_LOG" | normalize || true
  } > "$OUT/$dir/snap-$n.txt"
}

install_world() { # install_world <seed-json or empty> <secret-file> [install args...] (ABOX_ROOT and HOME point at the world)
  [[ -n "$1" ]] && export ABOX_SEED_CONFIG=$1 || unset ABOX_SEED_CONFIG
  unset OPENCODE_BIN_PATH # the installer writes its own shim there (test mode); the stub takes over after the installs
  local file=$2
  shift 2
  bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$file") "$@" > "$ROOT/install.log" 2>&1 || {
    tail -40 "$ROOT/install.log" >&2
    echo "apply-verbs: the install failed" >&2
    exit 1
  }
}

edit() { # edit FILTER: the admin's configuration through jq
  local tmp
  tmp=$(mktemp)
  jq "$1" "$SRC" > "$tmp"
  cat "$tmp" > "$SRC"
  rm -f "$tmp"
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
SEED='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"},"pro":{"modelID":"deepseek-pro","name":"DeepSeek Pro"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'
install_world "$SEED" "$ROOT/secret/main.env"
SRC="$ROOT/home/tester/.abox/config.json"
CLI=("$ABOX_ROOT/opt/abox/bin/abox")
export OPENCODE_BIN_PATH="$STUBS/opencode" OPENCODE_STUB_LOG="$ROOT/opencode.log"

capture apply/dry-run-same config sync --dry-run
edit '.extensions.opencode.models.default = "deepseek/deepseek-pro" | .repos += [{slug: "o/r", base: "main", setup: [], test: [], timeout_min: 60, enabled: true}]'
capture apply/dry-run-diff config sync --dry-run
edit '.extensions.opencode.models.default = "deepseek/deepseek-flash" | .repos = []'
capture apply/unchanged config sync --yes
snap apply unchanged
edit '.extensions.opencode.models.default = "deepseek/deepseek-pro"'
capture apply/model-changed config sync --yes
snap apply model-changed
edit '.repos += [{slug: "o/r", base: "main", setup: [], test: [], timeout_min: 60, enabled: true}]'
capture apply/repo-added config sync --yes
snap apply repo-added
capture apply/repo-again config sync --yes
snap apply repo-again
edit '.repos[0].timeout_min = 61'
capture apply/repo-changed config sync --yes
snap apply repo-changed
edit '.repos[0].enabled = false | .repos[0].timeout_min = 60 | .repos += [{slug: "o/two", base: "main", setup: [], test: [], timeout_min: 60, enabled: true}]'
notclone="$ROOT/home/abox/repos/o__two.git"
mkdir -p "$notclone"
printf 'not a clone\n' > "$notclone/README"
capture apply/not-a-clone config sync --yes
snap apply not-a-clone
rm -rf "$notclone"
rm -f "$ROOT/etc/credstore.encrypted/abox-github-token.cred.held"
mv "$ROOT/etc/credstore.encrypted/abox-github-token.cred" "$ROOT/etc/credstore.encrypted/abox-github-token.cred.held"
capture apply/clone-no-token config sync --yes
snap apply clone-no-token
mv "$ROOT/etc/credstore.encrypted/abox-github-token.cred.held" "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
edit '.repos = []'
capture apply/repos-gone config sync --yes
snap apply repos-gone

cp "$SRC" "$ROOT/good.json"
edit '.opencode.policies = []'
capture apply/invalid config sync --yes
snap apply invalid
cp "$ROOT/good.json" "$SRC"
mv "$SRC" "$ROOT/held.json"
capture apply/no-admin-config config sync --yes
mv "$ROOT/held.json" "$SRC"
cp "$SRC" "$ROOT/alt.json"
jq '.extensions.opencode.models.default = "deepseek/deepseek-flash"' "$ROOT/alt.json" > "$ROOT/alt2.json"
capture apply/bogus-option config sync --bogus
capture apply/extra-arg config sync "$ROOT/alt2.json"

for m in 1 2 3 4 5 6 7; do
  edit ".providers.deepseek.models.m$m = {modelID: \"m$m\", name: \"M$m\"} | .extensions.opencode.models.default = \"deepseek/m$m\""
  sleep 1 # as capture() does
  "${CLI[@]}" config sync --yes > "$ROOT/ring.out" 2>&1 || { cat "$ROOT/ring.out" >&2; echo "apply-verbs: a ring apply failed" >&2; exit 1; }
done
: > "$TEST_LOG"
snap apply ring

# ---- world 2: the seedless box ---------------------------------------------------------------------------------------
export ABOX_ROOT="$ROOT/two" HOME="$ROOT/two/home/tester"
mkdir -p "$HOME" "$ROOT/two/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/two/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/two/etc/group"
printf 'github_token=fake-gh-token-one\n' > "$ROOT/secret/gh-only.env"
unset OPENCODE_STUB_LOG
install_world '' "$ROOT/secret/gh-only.env" --non-interactive
SRC="$ROOT/two/home/tester/.abox/config.json"
CLI=("$ABOX_ROOT/opt/abox/bin/abox")
export OPENCODE_BIN_PATH="$STUBS/opencode" OPENCODE_STUB_LOG="$ROOT/opencode.log"
capture apply2/unchanged config sync --yes
snap apply2 unchanged
capture apply2/dry-run config sync --dry-run

echo "apply-verbs: wrote $(find "$OUT" -name '*.txt' | wc -l) files under $OUT" >&2
