#!/usr/bin/env bash
# gate.sh NAME 'COMMAND': run COMMAND in the Linux gate container over this repository; the log is tmp/gate/NAME.log.
#
#   SRC_MODE=commit scripts/dev/linux-gate/gate.sh all 'bash tests/gate.sh'   # the whole gate, on HEAD
#   scripts/dev/linux-gate/gate.sh one 'bash tests/fast.sh doctor'               # the working tree
#
# The image is built from the Dockerfile next to this script when it is missing. Settings, from the environment or the
# gitignored tmp/dev.env: SRC_MODE (tree, the default, or commit) and NEED_NODE=0 (skip npm ci in runner/).
#
# One gate container at a time (one.sh): it waits for another one whose script still
# runs (ABOX_GATE_WAIT seconds, 3600), removes one whose script is gone (an orphan), takes a lock from that check to its
# own container's start, and removes its own container when stopped.
set -uo pipefail

name=${1:?usage: gate.sh NAME COMMAND}
cmd=${2:?usage: gate.sh NAME COMMAND}
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(git -C "$here" rev-parse --show-toplevel) || exit 1
if [[ -f "$repo/tmp/dev.env" ]]; then
  # shellcheck disable=SC1091 # local settings, never committed
  . "$repo/tmp/dev.env"
fi
# shellcheck source=scripts/dev/image.sh
. "$repo/scripts/dev/image.sh"
image=$(gate_image) || exit 1
prefix=${ABOX_GATE_PREFIX:-abox-g2}
export NEED_NODE=${NEED_NODE:-1} SRC_MODE=${SRC_MODE:-tree} ABOX_TEST_JOBS=${ABOX_TEST_JOBS:-6}

mkdir -p "$repo/tmp/gate"
log="$repo/tmp/gate/$name.log"
image_ready "$image" "$here" "$repo/tmp/gate/image.log" || exit 1

cname="$prefix-$name"
# shellcheck source=scripts/dev/linux-gate/one.sh
. "$here/one.sh"
gate_turn "$repo" "$prefix" "$cname" || exit 1
gate_files "$repo"
docker run --rm --name "$cname" --label "abox.gate.pid=$$" -v "$repo:/src:ro" -v "$here/inside.sh:/inside.sh:ro" \
  -v "$prefix-npm:/home/tester/.npm" -v "$prefix-gocache:/home/tester/.cache" \
  -e NEED_NODE -e SRC_MODE -e ABOX_TEST_JOBS \
  "$image" bash /inside.sh "$cmd" > "$log" 2>&1 &
dpid=$!
# stopped (a bound's TERM, Ctrl-C): the container goes too; waiting in the background lets the trap run at once
trap 'docker rm -f "$cname" >/dev/null 2>&1; rm -rf "$_gate_lock"; echo "exit 143 (stopped)" >> "$log"; exit 143' TERM INT HUP
gate_started "$cname" "$dpid"
wait "$dpid"
rc=$?
trap - TERM INT HUP
echo "exit $rc" >> "$log"
exit "$rc"
