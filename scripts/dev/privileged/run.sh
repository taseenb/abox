#!/usr/bin/env bash
# run.sh [NAME]: run tests/privileged.test.sh as root in a throwaway container with systemd as PID 1; the log is
# tmp/gate/priv-NAME.log (NAME: the short commit by default). The exit code is the suite's.
#
#   bash scripts/dev/privileged/run.sh                  # HEAD (git archive)
#   SRC_MODE=tree bash scripts/dev/privileged/run.sh x  # the working tree (tracked and untracked, not ignored)
#
# The image is built from the Dockerfile next to this script when it is missing. Settings, from the environment:
# SRC_MODE (commit, the default, or tree), ABOX_PRIV_BASE (the image's base: debian:trixie, systemd 257, or
# ubuntu:24.04, systemd 255 without PrivatePIDs=) and ABOX_PRIV_TIMEOUT (seconds for the suite, 900).
set -uo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(git -C "$here" rev-parse --show-toplevel) || exit 1
name=${1:-$(git -C "$repo" rev-parse --short HEAD)}
# shellcheck source=scripts/dev/image.sh
. "$repo/scripts/dev/image.sh"
case ${ABOX_PRIV_BASE:-debian:trixie} in
  debian:trixie) base=debian:trixie@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c ;;
  ubuntu:24.04) base=ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 ;;
  *) base=$ABOX_PRIV_BASE ;;
esac
image=$(image_ref abox-priv-systemd "$here/Dockerfile" "$base") || exit 1
mode=${SRC_MODE:-commit}
limit=${ABOX_PRIV_TIMEOUT:-900}
box=abox-priv-$name
[[ $mode == commit || $mode == tree ]] || { echo "priv: SRC_MODE is commit or tree, not $mode" >&2; exit 2; }
src=/srv/abox # not /root or /home: the sandbox hides them, and not /opt/abox: the probe writes there

mkdir -p "$repo/tmp/gate"
log="$repo/tmp/gate/priv-$name.log"
: > "$log"
say() { echo "priv: $*" | tee -a "$log"; }

image_ready "$image" "$here" "$repo/tmp/gate/priv-image.log" --build-arg BASE="$base" || { say "no image"; exit 1; }

# the container goes in every case, the journal first into the log
cleanup() {
  { echo "== the container's failed units and journal warnings"
    docker exec "$box" systemctl --failed --no-legend --no-pager
    docker exec "$box" journalctl -q -p warning --no-pager -o short-monotonic | grep -v ' kernel: ' | tail -n 60
  } >> "$log" 2>&1
  docker rm -f "$box" >/dev/null 2>&1
}
docker rm -f "$box" >/dev/null 2>&1
trap cleanup EXIT
trap 'exit 130' INT TERM HUP
# systemd as init: a writable cgroup tree, tmpfs /run and /tmp; Go's caches in volumes kept between runs
docker run -d --name "$box" --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
  --tmpfs /run:rw,exec,mode=0755 --tmpfs /run/lock:rw,mode=0755 --tmpfs /tmp:rw,exec,mode=1777 \
  -v abox-priv-gomod:/root/go -v abox-priv-gocache:/root/.cache "$image" >/dev/null \
  || { say "the container did not start"; exit 1; }

# the bus is missing for the first moments, and --wait needs it
# offline, starting, initializing and no answer are systemd on its way up: polled until the bound (120 s)
state=$(docker exec "$box" bash -c 's=; for _ in $(seq 120); do s=$(timeout 5 systemctl is-system-running 2>/dev/null)
  case $s in ""|offline|starting|initializing) sleep 1 ;; *) break ;; esac; done; echo "$s"')
say "systemd: ${state:-no answer}"
[[ $state == running || $state == degraded ]] || exit 1

docker exec "$box" mkdir -p "$src"
if [[ $mode == tree ]]; then
  # tracked and untracked files, without the ignored ones (tmp/, dist/) and deleted ones
  (cd "$repo" && git ls-files -z -co --exclude-standard \
    | while IFS= read -r -d '' f; do [[ -f $f ]] && printf '%s\0' "$f"; done \
    | COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata --null -T - -cf -) \
    | docker exec -i "$box" tar -x --no-same-owner -C "$src"
else
  git -C "$repo" archive HEAD | docker exec -i "$box" tar -x -C "$src"
fi || { say "the copy of the repository failed ($mode)"; exit 1; }
# the image has no npm, so the web UI is built here, and newer there than its sources
{ bash "$repo/scripts/build.sh" --web && COPYFILE_DISABLE=1 tar -C "$repo" --no-xattrs -cf - web/dist cli/internal/cmds/webcmd/allpage \
  | docker exec -i "$box" tar -xm --no-same-owner -C "$src"; } || { say "the copy of the web UI failed"; exit 1; }
version=$(docker exec "$box" systemctl --version | awk 'NR == 1 { print $2 }')
say "source: $mode, $(git -C "$repo" rev-parse --short HEAD); $base, systemd $version"

start=$(date +%s)
# a root shell's umask (docker exec gives 0000)
docker exec -w "$src" "$box" timeout "$limit" bash -c 'umask 022 && exec bash tests/privileged.test.sh' >> "$log" 2>&1
rc=$?
say "exit $rc in $(($(date +%s) - start)) s"
exit "$rc"
