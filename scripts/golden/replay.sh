#!/usr/bin/env bash
# replay.sh GROUP: replays GROUP's cases against their recordings (the groups, their golden folders and case folders:
# scripts/golden/lib.sh's table). Linux only, with dist/ built:
#
#   bash scripts/golden/replay.sh diag
#   ABOX_GOLDEN_UPDATE=1 bash scripts/golden/replay.sh diag   # record every case again
#   REPLAY_OUT=DIR bash scripts/golden/replay.sh diag         # compare DIR's recording instead of recording one
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
# shellcheck source=scripts/golden/lib.sh
. "$REPO/scripts/golden/lib.sh"
group=${1:-}
replay_group "$group" || { echo "usage: replay.sh GROUP ($(replay_names | tr '\n' ' ' | sed 's/ $//'))" >&2; exit 2; }
if [[ -n "${REPLAY_OUT:-}" ]]; then
  OUT=$REPLAY_OUT
else
  OUT=$(mktemp -d "/tmp/abox-$group-replay.XXXXXX")
  trap 'rm -rf "$OUT"' EXIT
  bash "$REPO/scripts/golden/$group-verbs.sh" "$OUT" >/dev/null
fi

normalize() { "normalize_$group" "$1"; }

replay_cases "$group" "${REPLAY_CASES[@]}"
