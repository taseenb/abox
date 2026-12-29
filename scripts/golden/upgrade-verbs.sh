#!/usr/bin/env bash
# Records `sudo abox upgrade`'s scenarios into OUTDIR, from one installed box (Memory on) copied back before every case.
# Linux gate container, dist/ built: bash scripts/golden/replay.sh upgrade
#
# The targets are copies of that release tree with fixed versions and their own binaries, outside the root so they
# survive the resets. "Not root" is a Go test: ABOX_TEST=1 passes require_root.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: upgrade-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
rm -rf "$OUT/upgrade"
mkdir -p "$OUT/upgrade"

# HOME moves into the sandbox: Go's caches stay where they are
if command -v go >/dev/null 2>&1; then
  export GOCACHE="${GOCACHE:-$(go env GOCACHE)}" GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
fi
STUBS="$REPO/tests/stubs"
WORK=$(mktemp -d /tmp/abox-golden-upgrade.XXXXXX)
ROOT="$WORK/root"
IMAGE="$WORK/image"
SRC="$WORK/src"
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8 TZ=UTC
export HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'
unset OPENCODE_BIN_PATH SUDO_USER APT_BIN_DIR USERDEL_FAIL DPKG_INSTALLED DOCKER_UNAVAILABLE \
  ABOX_UPGRADE_HANDOVER ABOX_TEST_UPGRADE_FAIL ABOX_BINARY_BUILT ABOX_COLOR
trap 'chmod -R u+w "$WORK" 2>/dev/null; rm -rf "$WORK"' EXIT
# shellcheck source=scripts/golden/host.sh
source "$REPO/scripts/golden/host.sh"
CASE_DIR=$WORK
# shellcheck source=scripts/golden/case.sh
source "$REPO/scripts/golden/case.sh"
BOX_SKIPPED=(test.log 'test.log.*' secret.env secret.env.d home/tester/.cache)
BOX_CLOSED=(opt/abox/{runner,node,web,opencode,config,systemd,extensions} home/{abox,abox-agent}/{.opencode,.local/share}
  home/abox-agent/.hindsight 'var/lib/abox/upgrades/*/tree' 'var/lib/abox/upgrades/*/etc' 'var/lib/abox/upgrades/*/backup')
BOX_FILES=(etc/abox/instance.json etc/abox/config.json home/tester/.abox/config.json home/abox/.local/state/abox/state.json
  opt/abox/VERSION)
BOX_PATTERNS=('var/lib/abox/upgrades/*/snapshot.json' 'var/log/abox/upgrade-*.log')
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
    -e 's/abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+/abox-probe-<NAME>-<PID>-<RAND>/g' \
    -e 's/(abox-op-[a-z0-9_.-]+-)[0-9a-f]{8}/\1<RAND>/g' \
    -e 's#/tmp/abox-probe-creds\.[A-Za-z0-9]+#<CREDDIR>#g' \
    -e 's/pid [0-9]+/pid <PID>/g' \
    -e 's/done in [0-9]+s$/done in <N>s/' \
    -e 's/^(backup ok: .*\.dump) \([0-9.]+[KMGT]?\)$/\1 (<SIZE>)/' \
    -e 's/(\[(ok|warn|fail)\] *disk space — ).*/\1<DISK>/' \
    -e 's/(\[plan\] port [0-9]+ — )(in use\. Free it before you enable .+|free\. It will be published on loopback for .+)$/\1<PORT>/'
}

reset_root() { # the installed image, back in the same place
  chmod -R u+w "$ROOT" 2>/dev/null || true
  rm -rf "$ROOT"
  cp -a "$IMAGE" "$ROOT"
  : > "$TEST_LOG"
}

run_cli() { # run_cli ARGS... — the installed binary; stdout and stderr to files, CAP_CODE the status
  set +e
  "$ROOT/opt/abox/bin/abox" "$@" > "$WORK/c.out" 2> "$WORK/c.err" < /dev/null
  CAP_CODE=$?
  set -e
}

cap() { # cap CASE ARGS...
  local name=upgrade/$1
  shift
  run_cli "$@"
  write_case "$name" "$@"
  write_calls "$name"
  write_box "$name"
}

target() { # target DIR VERSION — a copy of the release tree, saying VERSION, with its test build
  local dir=$1 version=$2
  mkdir -p "$dir"
  rsync -a --exclude node_modules --exclude /dist "$SRC/" "$dir/"
  ln -s "$REPO/runner/node_modules" "$dir/runner/node_modules"
  printf '%s\n' "$version" > "$dir/VERSION"
  bash "$REPO/scripts/build.sh" --testhooks --out "$dir/dist" --version "$version" >/dev/null 2>&1 \
    || { echo "upgrade-verbs: could not build the abox binary of $dir" >&2; exit 1; }
}
T1="$WORK/release-1"
target "$T1" 0.0.1-golden
NOAPI="$WORK/release-noapi"
target "$NOAPI" 0.0.2-golden
sed -i '/^UPGRADE_API=/d' "$NOAPI/lib/upgrade.sh"
NOBIN="$WORK/release-nobinary"
mkdir -p "$NOBIN"
rsync -a --exclude /dist "$T1/" "$NOBIN/"
printf '0.0.4-golden\n' > "$NOBIN/VERSION"
NOINST="$WORK/release-noinstaller"
mkdir -p "$NOINST/lib"
printf '0.0.3-golden\n' > "$NOINST/VERSION"
# the rollback's release: Memory's manifest adds a package and a credential, which the failed upgrade's converge
# installs and seals and its rollback undoes (the journal's entries the snapshot does not hold)
ROLLBACK="$WORK/release-rollback"
mkdir -p "$ROLLBACK"
rsync -a "$T1/" "$ROLLBACK/"
jq '.packages.apt += ["golden-rollback"] | .credentials.hindsight_golden = {"generate": "hex32"}' \
  "$T1/extensions/hindsight/extension.json" > "$ROLLBACK/extensions/hindsight/extension.json"

mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf '# not a real credential\ngithub_token=fake-gh-token-one\nprovider_deepseek=fake-llm-key-one\n' > "$ROOT/secret.env"
: > "$TEST_LOG"
if ! bash "$SRC/install.sh" --admin-user tester $(bash "$SRC/tests/lib/credential-args.sh" "$ROOT/secret.env") --ext hindsight > "$WORK/install.log" 2>&1; then
  tail -40 "$WORK/install.log" >&2
  echo "upgrade-verbs: the install failed" >&2
  exit 1
fi
# the stubs remember nothing: without this the docker extension installs its packages on every run
export DPKG_INSTALLED="docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin docker-ce-rootless-extras uidmap slirp4netns"
printf 'abox-agent:100000:65536\n' | tee "$ROOT/etc/subuid" > "$ROOT/etc/subgid"
# the daemon's claim state, which the snapshot keeps and a rollback restores
mkdir -p "$ROOT/home/abox/.local/state/abox"
printf '{"schema_version":1,"marker":"before-upgrade"}\n' > "$ROOT/home/abox/.local/state/abox/state.json"
: > "$TEST_LOG"
cp -a "$ROOT" "$IMAGE"

reset_root; cap help upgrade --help
reset_root; cap bogus-option upgrade --bogus
reset_root; cap no-source upgrade
reset_root; cap source-without-value upgrade --source
reset_root; cap missing-source upgrade --source "$WORK/nope"
reset_root; cap no-installer upgrade --source "$NOINST"
reset_root; rm -f "$ROOT/etc/abox/instance.json"; cap not-installed upgrade --source "$T1"
reset_root; printf 'not json\n' > "$ROOT/etc/abox/instance.json"; cap manifest-not-json upgrade --source "$T1"

reset_root
jq '.schema_version = 3' "$ROOT/etc/abox/instance.json" > "$WORK/i.json" && mv "$WORK/i.json" "$ROOT/etc/abox/instance.json"
cap future-instance upgrade --source "$T1" --dry-run
reset_root
jq '.schema_version = 5' "$ROOT/etc/abox/config.json" > "$WORK/c.json" && mv "$WORK/c.json" "$ROOT/etc/abox/config.json"
cap future-config upgrade --source "$T1" --dry-run

reset_root; cap dry-run upgrade --source "$T1" --dry-run
reset_root; cap real upgrade --source "$T1"
reset_root; ABOX_TEST_UPGRADE_FAIL=1 cap rollback upgrade --source "$ROLLBACK"
reset_root
for n in 1 2 3 4; do
  d="$ROOT/var/lib/abox/upgrades/prior-$n"
  mkdir -p "$d"
  if [[ $n == 1 ]]; then s=in-progress; else s=ok; fi
  printf '{"schema":"abox/upgrade@1","status":"%s"}\n' "$s" > "$d/snapshot.json"
  touch -d "2020-01-0$n 00:00:00" "$d"
done
cap prune upgrade --source "$T1"
reset_root; ABOX_UPGRADE_HANDOVER=1 cap guarded upgrade --source "$T1"
reset_root; cap no-api upgrade --source "$NOAPI"
reset_root; cap no-binary upgrade --source "$NOBIN"
reset_root; cap no-binary-dry-run upgrade --source "$NOBIN" --dry-run

echo "upgrade-verbs: recorded $(find "$OUT" -name '*.txt' | wc -l | tr -d ' ') files in $OUT"
