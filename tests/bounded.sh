# shellcheck shell=bash
# bounded.sh: fail fast instead of hanging. Past its budget a step and all it started are killed, with one TIMEOUT
# line. ABOX_BUDGET_SCALE multiplies every budget.

# RUNNER_TEST_ARGS for `tsx --test`: bound each test, end each file when done, keep tests off the host's /etc/abox (an
# array: macOS's bash is 3.2).
# shellcheck disable=SC2034 # used by the scripts that source this file
RUNNER_TEST_ARGS=(--test-force-exit "--test-timeout=${ABOX_TEST_TIMEOUT_MS:-120000}" --import ./test/isolate-host.ts)

_kill_tree() {
  local pid=$1 child
  for child in $(pgrep -P "$pid" 2>/dev/null); do
    _kill_tree "$child"
  done
  kill -TERM "$pid" 2>/dev/null || true
}

# bounded SECONDS LABEL CMD...: kill CMD past SECONDS (times ABOX_BUDGET_SCALE), return 124; otherwise CMD's status.
bounded() {
  local secs=$1 label=$2
  shift 2
  secs=$(( secs * ${ABOX_BUDGET_SCALE:-1} ))
  local pid flag rc=0
  flag=$(mktemp "${TMPDIR:-/tmp}/abox-bounded.XXXXXX")
  "$@" &
  pid=$!
  # The watchdog ends by itself, within a second of the step. It is never killed: a subshell that is killed right after
  # its fork runs its parent's EXIT trap, which would delete the caller's folder.
  (
    local waited=0
    while (( waited < secs )); do
      sleep 1
      kill -0 "$pid" 2>/dev/null || exit 0
      waited=$(( waited + 1 ))
    done
    echo timeout > "$flag"
    _kill_tree "$pid"
    sleep 5
    kill -KILL "$pid" 2>/dev/null || true
  ) </dev/null >/dev/null 2>&1 &
  wait "$pid" || rc=$?
  if [[ -s "$flag" ]]; then
    rm -f "$flag"
    echo "TIMEOUT after ${secs}s: $label" >&2
    return 124
  fi
  rm -f "$flag"
  return "$rc"
}
