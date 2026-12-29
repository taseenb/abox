#!/usr/bin/env bash
# The full Linux release gate: build dist/ once, then run the non-root suite and the golden replays concurrently.
#   ./tests/gate.sh                  # this tree, the full gate
#   ABOX_TEST_JOBS=8 ./tests/gate.sh # more phase-test parallelism (the default is 6 in the Debian container)
# Exit 0 only when both blocks pass.
set -uo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO" || exit 1

LOGS=$(mktemp -d /tmp/abox-gate.XXXXXX)
replay_pid=""
cleanup() { [[ -z "$replay_pid" ]] || kill "$replay_pid" 2>/dev/null || true; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

START=$(date +%s)
echo "== $(nproc) processors, load $(cut -d' ' -f1 /proc/loadavg 2>/dev/null || echo '?') at the start"

echo "== build dist/ for this machine: the release build and the test build the suites and replays run"
bash scripts/build.sh --host --out "$REPO/dist" || { echo "gate: dist build failed" >&2; exit 1; }
bash scripts/build.sh --testhooks --out "$REPO/dist" || { echo "gate: the test build failed" >&2; exit 1; }

echo "== golden replays (background)"
bash scripts/golden/replays.sh > "$LOGS/replays.log" 2>&1 &
replay_pid=$!

echo "== non-root suite"
ABOX_TEST_DIST_PREBUILT=1 bash tests/run.sh
suite_rc=$?

wait "$replay_pid"
replay_rc=$?
replay_pid=""

sed 's/^/  /' "$LOGS/replays.log"

status=0
suite_word=ok
replay_word=ok
(( suite_rc == 0 )) || { status=1; suite_word=FAIL; }
(( replay_rc == 0 )) || { status=1; replay_word=FAIL; }
printf '== gate: suite %s, replays %s, total %ss\n' "$suite_word" "$replay_word" "$(( $(date +%s) - START ))"
if (( status != 0 )); then
  echo "Gate logs: $LOGS"
  exit 1
fi
rm -rf "$LOGS"
