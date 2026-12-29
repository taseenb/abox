#!/usr/bin/env bash
# golden-record.sh NAME [GROUP...]: record the golden replays again from this working tree, in the Linux gate container
# only (the recordings hold its uids and GNU tools' output), then compare them twice (a case that differs between two
# runs is not deterministic). Recordings: tmp/golden-out/NAME/.
#
#   scripts/dev/linux-gate/golden-record.sh rec-a              # record, compare twice
#   APPLY=1 scripts/dev/linux-gate/golden-record.sh rec-a      # ... and copy them over cli/testdata/golden
#   COMPARE_ONLY=1 scripts/dev/linux-gate/golden-record.sh c1  # compare the tree's recordings once
set -uo pipefail
name=${1:?usage: golden-record.sh NAME [GROUP...]}
shift
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(git -C "$here" rev-parse --show-toplevel) || exit 1
REPO=$repo
# shellcheck source=scripts/golden/lib.sh
. "$REPO/scripts/golden/lib.sh"
groups=${*:-$(replay_names | tr '\n' ' ')}
if [[ -f "$repo/tmp/dev.env" ]]; then
  # shellcheck disable=SC1091 # local settings, never committed
  . "$repo/tmp/dev.env"
fi
# shellcheck source=scripts/dev/image.sh
. "$repo/scripts/dev/image.sh"
image=$(gate_image) || exit 1
prefix=${ABOX_GATE_PREFIX:-abox-g2}
out=$repo/tmp/golden-out/$name
rm -rf "$out"
mkdir -p "$out" "$repo/tmp/gate"
chmod 777 "$out"
image_ready "$image" "$here" "$repo/tmp/gate/image.log" || exit 1
cat > "$out/run.sh" <<IN
set -u
groups="$groups"
phase() { # phase LABEL ENV...: every group concurrently, each one's log printed after
  local label=\$1 g rc=0; shift
  for g in \$groups; do env "\$@" bash scripts/golden/replay.sh \$g > /tmp/\$g.log 2>&1 & eval "pid_\$g=\$!"; done
  for g in \$groups; do
    eval "wait \\\$pid_\$g" || rc=1
    cp /tmp/\$g.log /out/logs-\$label-\$g.log
    echo "== \$label \$g"; tail -n 60 /tmp/\$g.log
  done
  return \$rc
}
bash scripts/build.sh --testhooks --out \$PWD/dist >/dev/null || exit 1
if [[ "\${COMPARE_ONLY:-0}" != 1 ]]; then
  phase record ABOX_GOLDEN_UPDATE=1 || exit 1
  cp -a cli/testdata/golden/. /out/
  # the recordings are under cli/, newer than dist/: build again, or the installer's staleness check refuses it
  bash scripts/build.sh --testhooks --out \$PWD/dist >/dev/null || exit 1
  phase compare-1; rc1=\$?
  phase compare-2; rc2=\$?
  exit \$(( rc1 | rc2 ))
fi
phase compare
IN
# one gate container at a time (one.sh), as gate.sh
# shellcheck source=scripts/dev/linux-gate/one.sh
. "$here/one.sh"
cname="$prefix-$name"
gate_turn "$repo" "$prefix" "$cname" || exit 1
gate_files "$repo"
# NEED_NODE=1 always: without the runner's node_modules, npm's logs land in the recorded trees
docker run --rm --name "$cname" --label "abox.gate.pid=$$" -v "$repo:/src:ro" -v "$here/inside.sh:/inside.sh:ro" -v "$out:/out" \
  -v "$prefix-npm:/home/tester/.npm" -v "$prefix-gocache:/home/tester/.cache" \
  -e NEED_NODE=1 -e SRC_MODE=tree -e ABOX_TEST_JOBS="${ABOX_TEST_JOBS:-6}" -e COMPARE_ONLY="${COMPARE_ONLY:-0}" \
  "$image" bash /inside.sh "bash /out/run.sh" > "$repo/tmp/gate/$name.log" 2>&1 &
dpid=$!
trap 'docker rm -f "$cname" >/dev/null 2>&1; rm -rf "$_gate_lock"; exit 143' TERM INT HUP
gate_started "$cname" "$dpid"
wait "$dpid"
rc=$?
trap - TERM INT HUP
echo "exit $rc" >> "$repo/tmp/gate/$name.log"
# the whole summary (no line cut), and where each group's whole log is
grep -E "^== |cases (recorded|compared)|^(DIFF|MISSING|UNRECORDED)|nothing compared|^exit" "$repo/tmp/gate/$name.log"
echo "each group's whole log: tmp/golden-out/$name/logs-PHASE-GROUP.log"
if [[ $rc == 0 && "${APPLY:-0}" == 1 && "${COMPARE_ONLY:-0}" != 1 ]]; then
  rsync -a --delete --exclude run.sh --exclude 'logs-*.log' "$out/" "$repo/cli/testdata/golden/"
  echo "copied over cli/testdata/golden"
fi
exit $rc
