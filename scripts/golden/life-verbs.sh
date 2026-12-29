#!/usr/bin/env bash
# Records uninstall, purge-retained, export and the installer's manifest into OUTDIR, from one installed box (Memory on)
# copied back before every case. Linux gate container, dist/ built: bash scripts/golden/replay.sh life
#
# The CLI is the Go binary of dist/, run from outside the root: the installed one is removed by the uninstall it runs.
# "Not root" is a Go test: ABOX_TEST=1 passes require_root.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: life-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
for g in install uninstall purge export; do
  rm -rf "${OUT:?}/$g"
  mkdir -p "$OUT/$g"
done

STUBS="$REPO/tests/stubs"
WORK=$(mktemp -d /tmp/abox-golden-life.XXXXXX)
ROOT="$WORK/root"
IMAGE="$WORK/image"
SRC="$WORK/src"
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8 TZ=UTC
export HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'
unset OPENCODE_BIN_PATH SUDO_USER APT_BIN_DIR USERDEL_FAIL DPKG_INSTALLED DOCKER_UNAVAILABLE
trap 'chmod -R u+w "$WORK" 2>/dev/null; rm -rf "$WORK"' EXIT
# shellcheck source=scripts/golden/host.sh
source "$REPO/scripts/golden/host.sh"
CASE_DIR=$WORK
# shellcheck source=scripts/golden/case.sh
source "$REPO/scripts/golden/case.sh"
BOX_SKIPPED=(test.log 'test.log.*' secret.env secret.env.d kept-skip)
BOX_CLOSED=(opt/abox/{runner,node,web,opencode,config,systemd,extensions} home/{abox,abox-agent}/{.opencode,.local/share}
  home/abox-agent/.hindsight)
BOX_FILES=(etc/abox/instance.json var/lib/abox/retained.json etc/passwd etc/group)
# shellcheck source=tests/release-tree.sh
. "$REPO/tests/release-tree.sh"
release_tree "$SRC"
VERSION=$(tr -d '[:space:]' < "$REPO/VERSION")
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) echo "life-verbs: unknown architecture $(uname -m)" >&2; exit 1 ;;
esac
DIST="$REPO/dist/abox-testhooks_${VERSION}_linux_${ARCH}"
[[ -x "$DIST" ]] || { echo "life-verbs: no $DIST (run scripts/build.sh --testhooks)" >&2; exit 1; }
cp "$DIST" "$WORK/abox"
CLI=("$WORK/abox")

normalize() {
  sed -E \
    -e "s#$SRC#<REPO>#g" \
    -e "s#$OUT#<OUT>#g" \
    -e "s#$ROOT#<ROOT>#g" \
    -e "s#$WORK#<WORK>#g" \
    -e "s#$REPO#<REPO>#g" \
    -e 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<UUID>/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z/<TIME>/g' \
    -e 's/[0-9]{8}T[0-9]{6}Z/<STAMP>/g' \
    -e 's/abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+/abox-probe-<NAME>-<PID>-<RAND>/g' \
    -e 's/(abox-op-[a-z0-9_.-]+-)[0-9a-f]{8}/\1<RAND>/g' \
    -e 's/\.rotate\.[A-Za-z0-9]{6,}/.rotate.<SUFFIX>/g' \
    -e 's#/tmp/abox-probe-creds\.[A-Za-z0-9]+#<CREDDIR>#g' \
    -e 's/pid [0-9]+/pid <PID>/g'
}

reset_root() { # the installed image, back in the same place
  chmod -R u+w "$ROOT" 2>/dev/null || true
  rm -rf "$ROOT"
  cp -a "$IMAGE" "$ROOT"
  : > "$TEST_LOG"
}

run_cli() { # run_cli ARGS... — stdout and stderr to files, CAP_CODE the status
  set +e
  "${CLI[@]}" "$@" > "$WORK/c.out" 2> "$WORK/c.err" < /dev/null
  CAP_CODE=$?
  set -e
}

EXTRA_FILES=()
cap() { # cap FOLDER/CASE ARGS...
  local name=$1
  shift
  run_cli "$@"
  write_case "$name" "$@"
  write_calls "$name"
  write_box "$name" "${EXTRA_FILES[@]}"
  EXTRA_FILES=()
}

mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf '# not a real credential\ngithub_token=fake-gh-token-one\nprovider_deepseek=fake-llm-key-one\n' > "$ROOT/secret.env"
: > "$TEST_LOG"
install() { # install CASE: the first one makes the box, the second repairs it
  local -a args=(--admin-user tester $(bash "$SRC/tests/lib/credential-args.sh" "$ROOT/secret.env") --ext hindsight)
  set +e
  bash "$SRC/install.sh" "${args[@]}" > "$WORK/c.out" 2> "$WORK/c.err" < /dev/null
  CAP_CODE=$?
  set -e
  if (( CAP_CODE )); then
    tail -40 "$WORK/c.err" >&2
    echo "life-verbs: the $1 install failed" >&2
    exit 1
  fi
  write_case "install/$1" "${args[@]}"
  write_calls "install/$1"
  write_box "install/$1"
  : > "$TEST_LOG"
}
install first
install second
cp -a "$ROOT" "$IMAGE"

reset_root; cap uninstall/dry-run uninstall --dry-run
reset_root; cap uninstall/default uninstall
reset_root; cap uninstall/yes uninstall --yes
reset_root; cap uninstall/keep-account uninstall --keep-account
reset_root; cap uninstall/keep-credentials uninstall --yes --keep-credentials
reset_root; cap uninstall/purge-data-refused uninstall --purge-data
reset_root; cap uninstall/purge-data uninstall --purge-data --yes
reset_root; cap uninstall/purge-logs uninstall --yes --purge-logs
reset_root; cap uninstall/purge-config uninstall --yes --purge-config
reset_root; cap uninstall/purge-packages uninstall --yes --purge-packages
reset_root; cap uninstall/purge-all uninstall --purge-all --yes
reset_root; cap uninstall/purge-all-keep-account uninstall --purge-all --yes --keep-account
reset_root; cap uninstall/purge-all-dry-run uninstall --purge-all --dry-run

workspace() {
  local h=abox-agent
  mkdir -p "$ROOT/home/$h/workspace/o__r/.git" "$ROOT/home/$h/workspace/two"; printf 'x\n' > "$ROOT/home/$h/workspace/o__r/README"
}
reset_root; workspace; cap uninstall/workspace-refused uninstall
reset_root; workspace; cap uninstall/workspace-dry-run uninstall --dry-run
reset_root; workspace; cap uninstall/workspace-yes uninstall --yes
reset_root; workspace; EXTRA_FILES=(kept/o__r/README); cap uninstall/keep-workspace uninstall --keep-workspace "$ROOT/kept"
reset_root; workspace; cap uninstall/keep-workspace-dry-run uninstall --dry-run --keep-workspace "$ROOT/kept"

docker_created() {
  local inst="$ROOT/etc/abox/instance.json"
  jq --arg src "$ROOT/etc/apt/sources.list.d/docker.list" \
    '.packages += [{name:"docker-ce",provenance:"created"},{name:"containerd.io",provenance:"created"},
                    {name:"docker.io",provenance:"pre-existing"}]
      | .apt_sources += [{path:$src,provenance:"created"}]' "$inst" > "$inst.new" && mv "$inst.new" "$inst"
  mkdir -p "$ROOT/etc/apt/sources.list.d"
  printf 'deb https://download.docker.com/linux/debian nodistro stable\n' > "$ROOT/etc/apt/sources.list.d/docker.list"
}
reset_root; docker_created; cap uninstall/docker-purge-packages-dry-run uninstall --dry-run --purge-packages
reset_root; docker_created; cap uninstall/docker-purge-all-dry-run uninstall --dry-run --purge-all
reset_root; docker_created; cap uninstall/docker-purge-packages uninstall --yes --purge-packages
reset_root; docker_created; cap uninstall/docker-kept uninstall --yes

reset_root; rm -f "$ROOT/etc/abox/instance.json"; cap uninstall/not-installed uninstall
reset_root; printf '{"schema":"something/else"}\n' > "$ROOT/etc/abox/instance.json"; cap uninstall/invalid-manifest uninstall
reset_root; printf 'not json\n' > "$ROOT/etc/abox/instance.json"; cap uninstall/manifest-not-json uninstall
reset_root; cap uninstall/bogus-option uninstall --bogus
reset_root; cap uninstall/help uninstall --help
reset_root; cap uninstall/keep-workspace-no-dir uninstall --keep-workspace

after_uninstall() {
  reset_root
  "${CLI[@]}" uninstall --yes > /dev/null 2>&1 < /dev/null || true # a failure shows in the cases that follow
  : > "$TEST_LOG"
}
after_uninstall; cap purge/dry-run purge-retained --dry-run
after_uninstall; cap purge/real purge-retained
after_uninstall; "${CLI[@]}" purge-retained > /dev/null 2>&1 < /dev/null || true; : > "$TEST_LOG"; cap purge/nothing purge-retained
after_uninstall
jq --arg p "$ROOT/etc" --arg q "$ROOT/home/tester" '.paths += [$p, $q]' "$ROOT/var/lib/abox/retained.json" > "$WORK/r.json" \
  && mv "$WORK/r.json" "$ROOT/var/lib/abox/retained.json"
cap purge/unsafe-path purge-retained
after_uninstall; cap purge/bogus-option purge-retained --bogus
after_uninstall; cap purge/help purge-retained --help

reset_root; EXTRA_FILES=(exported/abox-export.json); cap export/default export --dir "$ROOT/exported"
reset_root; mkdir -p "$ROOT/exported"; chmod 0755 "$ROOT/exported"; EXTRA_FILES=(exported/abox-export.json)
cap export/dir-exists export --dir "$ROOT/exported"
reset_root; cap export/no-dir export
reset_root; cap export/dir-without-value export --dir
reset_root; cap export/bogus-option export --bogus
reset_root; cap export/help export --help
reset_root; rm -f "$ROOT/home/tester/.abox/config.json"; cap export/no-admin-config export --dir "$ROOT/exported"
reset_root; printf '{"schema_version":4,"repos":"nope"}\n' > "$ROOT/home/tester/.abox/config.json"
cap export/invalid-config export --dir "$ROOT/exported"
reset_root; rm -f "$ROOT/etc/abox/config.json"; EXTRA_FILES=(exported/abox-export.json)
cap export/no-deployed-config export --dir "$ROOT/exported"

echo "life-verbs: recorded $(find "$OUT" -name '*.txt' | wc -l | tr -d ' ') files in $OUT"
