#!/usr/bin/env bash
# Records the installer's scenarios into OUTDIR, on a fresh host or the installed image copied back before the case.
# Linux gate container, dist/ built: bash scripts/golden/replay.sh install
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: install-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
rm -rf "$OUT/install"
mkdir -p "$OUT/install"

# HOME moves into the sandbox below: Go's caches stay where they are
if command -v go >/dev/null 2>&1; then
  export GOCACHE="${GOCACHE:-$(go env GOCACHE)}" GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
fi
STUBS="$REPO/tests/stubs"
WORK=$(mktemp -d /tmp/abox-golden-install.XXXXXX)
ROOT="$WORK/root"
IMAGE="$WORK/image"
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8 TZ=UTC
export HOME="$ROOT/home/tester"
SEED='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'
export ABOX_SEED_CONFIG="$SEED"
unset OPENCODE_BIN_PATH SUDO_USER ABOX_ADMIN_USER APT_BIN_DIR USERDEL_FAIL DPKG_INSTALLED \
  DOCKER_UNAVAILABLE ABOX_UPGRADE_HANDOVER ABOX_BINARY_BUILT ABOX_COLOR APT_FAIL_PACKAGES GH_UNAUTHORIZED \
  ABOX_SEED_MODEL ABOX_SEED_SMALL_MODEL ABOX_OS_RELEASE ABOX_NON_INTERACTIVE ABOX_TEST_PROMPTS
trap 'chmod -R u+w "$WORK" 2>/dev/null; rm -rf "$WORK"' EXIT
# shellcheck source=scripts/golden/host.sh
source "$REPO/scripts/golden/host.sh"
CASE_DIR=$WORK
# shellcheck source=scripts/golden/case.sh
source "$REPO/scripts/golden/case.sh"
BOX_SKIPPED=(test.log 'test.log.*' home/tester/.cache)
BOX_CLOSED=(opt/abox/{runner,node,web,opencode,config,systemd,extensions} home/{abox,abox-agent}/{.opencode,.local/share} var/backups)
BOX_FILES=(etc/abox/instance.json etc/abox/config.json home/tester/.abox/config.json etc/passwd etc/group
  var/lib/abox/retained.json opt/abox/VERSION)
BOX_PATTERNS=('var/log/abox/install-*.log')

normalize() {
  sed -E \
    -e "s#$OUT#<OUT>#g" \
    -e "s#$ROOT#<ROOT>#g" \
    -e "s#$WORK#<WORK>#g" \
    -e "s#$REPO#<REPO>#g" \
    -e 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<UUID>/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z/<TIME>/g' \
    -e 's/[0-9]{8}T[0-9]{6}Z(\.[0-9]+)?/<STAMP>/g' \
    -e 's/abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+/abox-probe-<NAME>-<PID>-<RAND>/g' \
    -e 's/(abox-op-[a-z0-9_.-]+-)[0-9a-f]{8}/\1<RAND>/g' \
    -e 's/\.rotate\.[A-Za-z0-9]{6,}/.rotate.<SUFFIX>/g' \
    -e 's#/tmp/abox-probe-creds\.[A-Za-z0-9]+#<CREDDIR>#g' \
    -e 's#/tmp/abox-binary\.[A-Za-z0-9]+#<BUILD>#g' \
    -e 's/pid [0-9]+/pid <PID>/g' \
    -e 's/done in [0-9]+s$/done in <N>s/' \
    -e 's/^(backup ok: .*\.dump) \([0-9.]+[KMGT]?\)$/\1 (<SIZE>)/' \
    -e 's/(\[(ok|warn|fail)\] *disk space — ).*/\1<DISK>/' \
    -e 's/(\[plan\] port [0-9]+ — )(in use\. Free it before you enable .+|free\. It will be published on loopback for .+)$/\1<PORT>/'
}

fresh_root() { # an empty host: the admin's account and nothing of abox
  chmod -R u+w "$ROOT" 2>/dev/null || true
  rm -rf "$ROOT"
  mkdir -p "$HOME" "$ROOT/etc"
  printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
  printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
  printf 'fake-gh-token-one\n' > "$WORK/github_token"
  printf 'fake-llm-key-one\n' > "$WORK/provider_deepseek"
  : > "$TEST_LOG"
}

installed_root() { # the installed image, back in the same place
  chmod -R u+w "$ROOT" 2>/dev/null || true
  rm -rf "$ROOT"
  cp -a "$IMAGE" "$ROOT"
  : > "$TEST_LOG"
}

STDIN=/dev/null
run_install() { # run_install ARGS... — the checkout's ./install.sh; stdout and stderr to files, CAP_CODE the status
  set +e
  bash "$REPO/install.sh" "$@" > "$WORK/c.out" 2> "$WORK/c.err" < "$STDIN"
  CAP_CODE=$?
  set -e
  STDIN=/dev/null
}

cap() { # cap CASE ARGS...
  local name=install/$1
  shift
  run_install "$@"
  write_case "$name" "$@"
  write_calls "$name"
  write_box "$name"
}

CREDS=(--credential "github_token=$WORK/github_token" --option github.auth=token --credential "provider_deepseek=$WORK/provider_deepseek")
fresh_root
if ! bash "$REPO/install.sh" --admin-user tester "${CREDS[@]}" > "$WORK/image.log" 2>&1 </dev/null; then
  tail -40 "$WORK/image.log" >&2
  echo "install-verbs: the image install failed" >&2
  exit 1
fi
: > "$TEST_LOG"
cp -a "$ROOT" "$IMAGE"

fresh_root; cap help --help
fresh_root; cap bogus-option --admin-user tester --bogus
fresh_root; cap bad-model --admin-user tester --model nope --check
fresh_root; cap bad-small-model --admin-user tester --small-model 'a b/c' --check
fresh_root; cap credential-without-value --admin-user tester --credential

fresh_root; cap check-fresh --admin-user tester --check
installed_root; cap check-installed --admin-user tester --check
fresh_root
mkdir -p "$WORK/os"; printf 'ID=fedora\nVERSION_ID="41"\n' > "$WORK/os/os-release"
ABOX_OS_RELEASE="$WORK/os/os-release" cap check-unsupported-distro --admin-user tester --check
installed_root; printf '{"schema":"something/else"}\n' > "$ROOT/etc/abox/instance.json"; cap check-invalid-manifest --admin-user tester --check
installed_root
jq '.schema_version = 1' "$ROOT/etc/abox/config.json" > "$WORK/c.json" && cat "$WORK/c.json" > "$ROOT/etc/abox/config.json"
cap check-schema1-config --admin-user tester --check
installed_root; printf '{"schema_version":4,"repos":"x"}\n' > "$ROOT/etc/abox/config.json"; cap check-invalid-config --admin-user tester --check
installed_root
mkdir -p "$ROOT/home/abox/.config/gh"; printf 'github.com:\n    oauth_token: fake-oauth-token-must-not-leak\n' > "$ROOT/home/abox/.config/gh/hosts.yml"
cap check-gh-token --admin-user tester --check
fresh_root; cap check-no-admin --check
fresh_root; cap check-root-admin --admin-user root --check
fresh_root; cap check-missing-admin --admin-user nobody2 --check

fresh_root; cap no-admin "${CREDS[@]}"
fresh_root; cap root-admin --admin-user root "${CREDS[@]}"
fresh_root; cap missing-admin --admin-user nobody2 "${CREDS[@]}"
fresh_root; SUDO_USER=tester cap sudo-user "${CREDS[@]}" --check

fresh_root; cap fresh --admin-user tester "${CREDS[@]}"
installed_root; cap repair --admin-user tester "${CREDS[@]}"
fresh_root; cap repos --admin-user tester "${CREDS[@]}" --repos o/r,o/r2
fresh_root; cap noninteractive-source --admin-user tester --non-interactive "${CREDS[@]}"
fresh_root; cap noninteractive-no-source --admin-user tester --non-interactive
fresh_root; STDIN="$WORK/github_token"; cap credential-stdin --admin-user tester --credential github_token=- --option github.auth=token --credential "provider_deepseek=$WORK/provider_deepseek"
fresh_root; cap credential-undeclared --admin-user tester --credential "gitlab_token=$WORK/github_token" --check
# an App key that reads, made here and given back by the systemd-creds stub (GitHub is out of reach: the installer cannot
# test it, so it seals it)
fresh_root
node -e 'const { privateKey } = require("node:crypto").generateKeyPairSync("rsa", { modulusLength: 2048 });
process.stdout.write("app_id=42\n" + privateKey.export({ type: "pkcs1", format: "pem" }));' > "$WORK/github_app_key"
SYSTEMD_CREDS_VALUE=$(cat "$WORK/github_app_key") cap app-option --admin-user tester --option github.auth=app --credential "github_app_key=$WORK/github_app_key" "${CREDS[@]:4}"
# text that is no App key: the installer refuses to seal it
fresh_root; cap app-unreadable --admin-user tester --option github.auth=app --credential "github_app_key=$WORK/github_token" "${CREDS[@]:4}"
fresh_root; cap model-flags --admin-user tester "${CREDS[@]}" --model deepseek/deepseek-flash --small-model deepseek/deepseek-flash
fresh_root; cap log-path --admin-user tester "${CREDS[@]}" --log "$WORK/my-install.log"
fresh_root; cap verbose --admin-user tester "${CREDS[@]}" --verbose
installed_root
jq '.web.enabled = false' "$ROOT/etc/abox/instance.json" > "$WORK/i.json" && cat "$WORK/i.json" > "$ROOT/etc/abox/instance.json"
cap web-off-repair --admin-user tester "${CREDS[@]}"
fresh_root; APT_FAIL_PACKAGES=rsync cap failing-step --admin-user tester "${CREDS[@]}"
# GitHub rejects the token: a loopback fake answering 401 Bad credentials (tests/lib/github-api.mjs, GH_UNAUTHORIZED)
fresh_root
api="$WORK/github-api"
mkdir -p "$api"
printf '{"GH_UNAUTHORIZED":"1"}\n' > "$api/api.json"
env -u TEST_LOG node "$REPO/tests/lib/github-api.mjs" "$api" > "$api/log" 2>&1 &
api_pid=$!
for _ in $(seq 1 100); do [[ -s $api/port ]] && break; sleep 0.1; done
[[ -s $api/port ]] || { cat "$api/log" >&2; echo "install-verbs: the fake GitHub API did not listen within 10 s" >&2; exit 1; }
ABOX_GITHUB_API="http://127.0.0.1:$(cat "$api/port")" cap gh-rejected --admin-user tester --non-interactive "${CREDS[@]}"
kill "$api_pid" 2>/dev/null || true
wait "$api_pid" 2>/dev/null || true

echo "install-verbs: recorded $(find "$OUT" -name '*.txt' | wc -l | tr -d ' ') files in $OUT"
