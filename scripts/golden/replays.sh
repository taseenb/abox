#!/usr/bin/env bash
# The golden replays, concurrently: each uses its own ABOX_ROOT and output directory, and they share only
# this tree's dist/ binary, built before they start.
#
#   bash scripts/golden/replays.sh
#
# Linux only. A replay's log is printed only when it fails.
set -uo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$REPO" || exit 1
# shellcheck source=scripts/golden/lib.sh
. "$REPO/scripts/golden/lib.sh"

NAMES=()
while IFS= read -r name; do NAMES+=("$name"); done < <(replay_names)
LOGS=$(mktemp -d /tmp/abox-replays.XXXXXX)
PIDS=()
START=$(date +%s)

run_one() { # run_one NAME
  local name=$1 start
  start=$(date +%s)
  bash scripts/golden/replay.sh "$name" > "$LOGS/$name.log" 2>&1
  local rc=$?
  printf '%s %s\n' "$(( $(date +%s) - start ))" "$rc" > "$LOGS/$name.status"
  return "$rc"
}

for name in "${NAMES[@]}"; do
  run_one "$name" &
  PIDS+=("$!")
done

failed=0
for i in "${!NAMES[@]}"; do
  name=${NAMES[$i]}
  if wait "${PIDS[$i]}"; then
    read -r secs _ < "$LOGS/$name.status"
    printf '  ok   %s-replay (%ss)\n' "$name" "$secs"
  else
    read -r secs _ < "$LOGS/$name.status" 2>/dev/null || secs="?"
    printf '  FAIL %s-replay (%ss)\n' "$name" "$secs"
    sed 's/^/    /' "$LOGS/$name.log" | tail -40
    failed=1
  fi
done

printf '  replays: %d in %ss\n' "${#NAMES[@]}" "$(( $(date +%s) - START ))"
if (( failed )); then
  echo "Replay logs: $LOGS"
else
  rm -rf "$LOGS"
fi
exit "$failed"
