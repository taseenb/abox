#!/usr/bin/env bash
# Records the harness's paths (status, the default, doctor, journal, provider login, upgrade and rollback, the change of
# harness) into OUTDIR, once per harness (opencode/, claude-code/), each with its systemctl and journalctl calls. Linux gate
# container only, with dist/ built: bash scripts/golden/replay.sh harness
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: harness-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
for g in opencode claude-code; do
  rm -rf "${OUT:?}/$g"
  mkdir -p "$OUT/$g"
done

if command -v go >/dev/null 2>&1; then
  export GOCACHE="${GOCACHE:-$(go env GOCACHE)}" GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
fi
STUBS="$REPO/tests/stubs"
WORK=$(mktemp -d /tmp/abox-golden-harness.XXXXXX)
ROOT="$WORK/root"
SRC="$WORK/src"
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log" ABOX_TEST_HOSTNAME=box1
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8 TZ=UTC
export HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'
unset OPENCODE_BIN_PATH SUDO_USER APT_BIN_DIR USERDEL_FAIL DPKG_INSTALLED DOCKER_UNAVAILABLE \
  ABOX_UPGRADE_HANDOVER ABOX_TEST_UPGRADE_FAIL ABOX_BINARY_BUILT ABOX_COLOR ABOX_TEST_SERVER_LIVE ABOX_TEST_WEB_LIVE
trap 'chmod -R u+w "$WORK" 2>/dev/null; rm -rf "$WORK"' EXIT
# shellcheck source=scripts/golden/host.sh
source "$REPO/scripts/golden/host.sh"
CASE_DIR=$WORK
# shellcheck source=scripts/golden/case.sh
source "$REPO/scripts/golden/case.sh"
# shellcheck source=tests/release-tree.sh
. "$REPO/tests/release-tree.sh"
release_tree "$SRC"

normalize() {
  sed -E \
    -e "s#$SRC#<REPO>#g" \
    -e "s#$OUT#<OUT>#g" \
    -e "s#$ROOT#<ROOT>#g" \
    -e "s#$WORK#<WORK>#g" \
    -e "s#$REPO#<REPO>#g" \
    -e 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<UUID>/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z/<TIME>/g' \
    -e 's/[0-9]{8}T[0-9]{6}Z(\.[0-9]+)?/<STAMP>/g' \
    -e 's/doctor-[0-9]{8}T[0-9]{6}Z\.log/doctor-<STAMP>.log/g' \
    -e 's/abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+/abox-probe-<NAME>-<PID>-<RAND>/g' \
    -e 's/(abox-op-[a-z0-9_.-]+-)[0-9a-f]{8}/\1<RAND>/g' \
    -e 's#/tmp/abox-probe-creds\.[A-Za-z0-9]+#<CREDDIR>#g' \
    -e 's#/tmp/abox-probe-[0-9]+#/tmp/abox-probe-<N>#g' \
    -e 's/pid [0-9]+/pid <PID>/g' \
    -e 's/done in [0-9]+s$/done in <N>s/' \
    -e 's/\.rotate\.[A-Za-z0-9]{6,}/.rotate.<SUFFIX>/g' \
    -e 's/\.bak\.[0-9]{8}T[0-9]{6}Z/.bak.<STAMP>/g' \
    -e 's/^(  \[ok\] +architecture — ).*$/\1<ARCH>/' \
    -e 's/(\[(ok|warn|fail)\] *disk space — ).*/\1<DISK>/' \
    -e 's/\(([0-9]+)s ago\)/(<N>s ago)/g' \
    -e 's/(\[plan\] port [0-9]+ — )(in use\. Free it before you enable .+|free\. It will be published on loopback for .+)$/\1<PORT>/'
}

# cap HARNESS CASE ARGS...: the binary's run (stdin closed)
cap() {
  local name=$1/$2
  shift 2
  : > "$TEST_LOG"
  rm -rf "$ROOT/var/log/abox"
  mkdir -p "$ROOT/var/log/abox"
  set +e
  "$ROOT/opt/abox/bin/abox" "$@" 2> "$WORK/c.err" < /dev/null | cat > "$WORK/c.out"
  CAP_CODE=${PIPESTATUS[0]}
  set -e
  write_case "$name" "$@"
  write_calls "$name" '^(systemctl|journalctl)( |$)'
}

T1="$WORK/release-1"
mkdir -p "$T1"
rsync -a --exclude node_modules --exclude /dist "$SRC/" "$T1/"
ln -s "$REPO/runner/node_modules" "$T1/runner/node_modules"
printf '0.0.1-golden\n' > "$T1/VERSION"
bash "$REPO/scripts/build.sh" --testhooks --out "$T1/dist" --version 0.0.1-golden >/dev/null 2>&1 \
  || { echo "harness-verbs: could not build the abox binary of $T1" >&2; exit 1; }

mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
# before the install: the firewall holds them from then on
printf 'abox-agent:100000:65536\n' | tee "$ROOT/etc/subuid" > "$ROOT/etc/subgid"
printf '# not a real credential\ngithub_token=fake-gh-token-one\nprovider_deepseek=fake-llm-key-one\n' > "$ROOT/secret.env"
mkdir -p "$WORK/keys"
printf '# not a real credential\nprovider_deepseek=fake-llm-key-two\nprovider_anthropic=fake-llm-key-three\n' > "$WORK/keys/providers.env"
: > "$TEST_LOG"
if ! bash "$SRC/install.sh" --admin-user tester $(bash "$SRC/tests/lib/credential-args.sh" "$ROOT/secret.env") > "$WORK/install.log" 2>&1; then
  tail -40 "$WORK/install.log" >&2
  echo "harness-verbs: the install failed" >&2
  exit 1
fi
export DPKG_INSTALLED="docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin docker-ce-rootless-extras uidmap slirp4netns"
rm -f "$ROOT/etc/abox/STANDBY"

# paths HARNESS: every case on the box as it is; the upgrade and its rollback on a copy, put back after
paths() {
  local h=$1 key=$2
  cap "$h" status status
  # the default harness, then another one, not installed: refused, naming its ext add
  local other=opencode
  [[ $h == opencode ]] && other=claude-code
  cap "$h" default harness default
  cap "$h" default-other harness default "$other" --yes
  cap "$h" doctor doctor
  cap "$h" journal journal --unit harness -n 1
  cap "$h" provider-login provider login "$key" --secret-file "$WORK/keys/providers.env" --no-test
  cap "$h" upgrade-plan upgrade --source "$T1" --dry-run
  rm -rf "$WORK/image"
  cp -a "$ROOT" "$WORK/image"
  cap "$h" upgrade upgrade --source "$T1"
  chmod -R u+w "$ROOT" 2>/dev/null || true
  rm -rf "$ROOT"
  cp -a "$WORK/image" "$ROOT"
  ABOX_TEST_UPGRADE_FAIL=1 cap "$h" upgrade-rollback upgrade --source "$T1"
  chmod -R u+w "$ROOT" 2>/dev/null || true
  rm -rf "$ROOT"
  cp -a "$WORK/image" "$ROOT"
}

echo "== OpenCode" >&2
paths opencode deepseek
# the recordings are a one-harness box's: it comes to run Claude Code alone by removing OpenCode, then adding Claude Code
cap opencode change-remove ext remove opencode --yes
cap claude-code change-add ext add claude-code --set models.default=anthropic/claude-sonnet-5-5 --yes
rm -f "$ROOT/etc/abox/STANDBY"

echo "== Claude Code" >&2
paths claude-code anthropic

echo "harness-verbs: recorded $(find "$OUT" -name '*.txt' | wc -l | tr -d ' ') files in $OUT" >&2
