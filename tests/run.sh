#!/usr/bin/env bash
# Non-root test entry point: tests/run.sh. The phase tests are independent (each has its own ABOX_ROOT) and run in
# parallel (ABOX_TEST_JOBS=1: in sequence), beside the checks before them (bash -n, shellcheck, guards, docs contract,
# typecheck): a failed check stops them. ABOX_TEST_DIST_PREBUILT=1: the caller (tests/gate.sh) already built dist/.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO"
# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"
# shellcheck source=tests/lib/blocks.sh
. "$REPO/tests/lib/blocks.sh"

TIMES=()
_t0() { date +%s; }
_record_secs() { # _record_secs LABEL SECONDS
  TIMES+=("$(printf '%-30s %3ss' "$1" "$2")")
}
_record() { # _record LABEL START
  local secs
  secs=$(( $(date +%s) - $2 ))
  _record_secs "$1" "$secs"
}

LOGS=$(mktemp -d /tmp/abox-tests.XXXXXX)
unit_pid=""
go_pid=""
phase_pid=""
pre_pids=()
# stop_phase: the phase tests' process group (its leader's pid is the group's id), TERM then KILL
stop_phase() {
  [[ -n "$phase_pid" ]] || return 0
  kill -TERM -- "-$phase_pid" 2>/dev/null || true
  sleep 1
  kill -KILL -- "-$phase_pid" 2>/dev/null || true
  wait "$phase_pid" 2>/dev/null || true
  phase_pid=""
}
cleanup() {
  local pid
  stop_phase
  for pid in "$unit_pid" "$go_pid" ${pre_pids[@]+"${pre_pids[@]}"}; do
    [[ -n "$pid" ]] || continue
    _kill_tree "$pid"
    wait "$pid" 2>/dev/null || true
  done
}
trap cleanup EXIT

echo "== unit tests (background: overlapping the lint, the Go gate and the phase tests)"
( ustart=$(date +%s)
  rc=0
  files=()
  while IFS= read -r f; do files+=("$f"); done < <(runner_unit_files; e2e_files)
  ABOX_GOLDEN_SEEN="$LOGS/e2e-seen" bounded "${ABOX_BUDGET_UNIT:-600}" "runner unit tests (budget ABOX_BUDGET_UNIT)" \
    runner_tsx "${files[@]}" || rc=$?
  (( rc != 0 )) || bash "$REPO/tests/stale-artifacts.test.sh" e2e "$LOGS/e2e-seen" || rc=$?
  printf '%s\n' "$(( $(date +%s) - ustart ))" > "$LOGS/unit.secs"
  exit "$rc"
) > "$LOGS/unit.log" 2>&1 &
unit_pid=$!

shopt -s nullglob
SH_FILES=(install.sh install-client.sh uninstall.sh scripts/*.sh scripts/*/*.sh scripts/dev/*/*.sh lib/*.sh bin/* tests/*.sh tests/lib/*.sh tests/stubs/*)
block_bash_n() { printf '%s\0' "${SH_FILES[@]}" | xargs -0 -P "$(nproc)" -n 16 sh -c 'for f; do bash -n "$f" || exit 1; done' _; }
block_shellcheck() {
  if ! command -v shellcheck >/dev/null; then
    echo "shellcheck skipped: shellcheck not installed"
    return 0
  fi
  # largest files first, so the workers finish together (no blank or newline in the names)
  # shellcheck disable=SC2011
  ls -S -- "${SH_FILES[@]}" | xargs -P "$(nproc)" -n 4 shellcheck -x -S warning
}
block_guards() {
  echo "== secrets guard" && bash tests/secrets.test.sh &&
    echo "== no provider named in the code" && bash tests/no-provider-names.test.sh &&
    echo "== the agents' account in Memory's group alone" && bash tests/core-groups.test.sh &&
    echo "== stale artifacts" && bash tests/stale-artifacts.test.sh &&
    echo "== the replays' masks" && bash tests/golden.test.sh &&
    echo "== the tests that a change selects" && bash tests/select.test.sh &&
    echo "== the ledger and the development images" && bash tests/ledger.test.sh &&
    echo "== nothing private or stale" && bash tests/public.test.sh
}
block_docs() { bash tests/docs.test.sh; }
block_typecheck() { ( cd runner && ./node_modules/.bin/tsc --noEmit && ./node_modules/.bin/tsc --noEmit -p tsconfig.pages.json ); }
block_go() {
  GO_GATE=quick GO_GATE_TIMED=later bounded "${ABOX_BUDGET_GO:-600}" "go gate (budget ABOX_BUDGET_GO)" bash tests/go.test.sh
}

echo "== go gate (background: overlapping the other checks and the phase tests, joined at the end)"
( gstart=$(date +%s)
  rc=0
  block_go || rc=$?
  printf '%s\n' "$(( $(date +%s) - gstart ))" > "$LOGS/go.secs"
  exit "$rc"
) > "$LOGS/go.log" 2>&1 &
go_pid=$!

PRE=("bash -n:block_bash_n" "shellcheck:block_shellcheck" "guards:block_guards" "docs contract:block_docs"
  "typecheck:block_typecheck")
echo "== the checks before the phase tests (concurrent, joined once the phase tests run): bash -n, shellcheck, guards, docs contract, typecheck"
pre_pids=()
for i in "${!PRE[@]}"; do
  ( start=$(date +%s); rc=0
    "${PRE[$i]#*:}" > "$LOGS/pre-$i.log" 2>&1 || rc=$?
    printf '%s %s\n' "$(( $(date +%s) - start ))" "$rc" > "$LOGS/pre-$i.status" ) &
  pre_pids+=("$!")
done

if [[ "${ABOX_TEST_DIST_PREBUILT:-0}" == "1" ]]; then
  echo "== the abox binary for this machine (dist/, built by the caller)"
else
  # the suites move HOME, so Go's caches are pinned first
  t=$(_t0)
  echo "== the abox binary for this machine (dist/)"
  export GOCACHE GOMODCACHE
  GOCACHE=$(go env GOCACHE)
  GOMODCACHE=$(go env GOMODCACHE)
  bash scripts/build.sh --host --out "$REPO/dist" >/dev/null 2>&1 || { bash scripts/build.sh --host --out "$REPO/dist"; exit 1; }
  _record "dist build" "$t"
fi
t=$(_t0)
echo "== the test build of the abox binary (dist/abox-testhooks_*)"
# shellcheck source=hooks.sh
. "$REPO/tests/hooks.sh"
abox_test_hooks "$REPO" || exit 1
_record "test build" "$t"

TESTS=(
  upgrade.test.sh
  web.test.sh
  doctor.test.sh
  installer.test.sh
  client.test.sh
  models.test.sh
  opencode.test.sh
  skills.test.sh
  install.test.sh
  llmless.test.sh
  bare.test.sh
  config.test.sh
  cli.test.sh
  provision.test.sh
  providers-cli.test.sh
  providers.test.sh
  telemetry.test.sh
  auth.test.sh
  bootstrap.test.sh
  packages.test.sh
  probe.test.sh
  backup.test.sh
  web-dist.test.sh
  web-deps.test.sh
)

JOBS=${ABOX_TEST_JOBS:-$(nproc)}
(( JOBS > 8 )) && JOBS=8
(( JOBS < 1 )) && JOBS=1
export REPO LOGS

# The phase tests run beside the checks in their own process group (set -m): a failed check stops them all at once.
set -m
( start=$(date +%s); rc=0
  printf '%s\n' "${TESTS[@]}" | xargs -P "$JOBS" -n1 bash -c '
      t=$1
      start=$(date +%s)
      . "$REPO/tests/bounded.sh"
      if bounded "${ABOX_BUDGET_PHASE:-300}" "$t (budget ABOX_BUDGET_PHASE)" bash "$REPO/tests/$t" > "$LOGS/$t.log" 2>&1; then
        printf "  ok   %s (%ss)\n" "$t" "$(( $(date +%s) - start ))"
      else
        printf "  FAIL %s (%ss)\n" "$t" "$(( $(date +%s) - start ))"
        grep -E "FAIL|not ok" "$LOGS/$t.log" | head -20 | sed "s/^/    | /"
        sed "s/^/    /" "$LOGS/$t.log" | tail -40
        exit 1
      fi
    ' _ || rc=$?
  printf '%s %s\n' "$(( $(date +%s) - start ))" "$rc" > "$LOGS/phase.status"
) < /dev/null > "$LOGS/phase.log" 2>&1 &
phase_pid=$!
set +m

pre_failed=0
for i in "${!PRE[@]}"; do
  wait "${pre_pids[$i]}" || true
  label=${PRE[$i]%%:*}
  read -r secs rc < "$LOGS/pre-$i.status" || { secs="?" rc=1; }
  echo "== $label (${secs}s)"
  cat "$LOGS/pre-$i.log"
  if [[ "$rc" != 0 ]]; then
    echo "  FAIL $label (exit $rc)"
    pre_failed=1
  fi
  _record_secs "$label" "$secs"
done
pre_pids=()
if (( pre_failed )); then
  stop_phase
  echo "== phase tests: stopped (a check before them failed)"
  exit 1
fi

echo "== phase tests ($JOBS parallel)"
wait "$phase_pid" || true
phase_pid=""
cat "$LOGS/phase.log"
read -r secs rc < "$LOGS/phase.status" || { secs="?" rc=1; }
failed=0
[[ "$rc" == 0 ]] || failed=1
_record_secs "phase tests" "$secs"

go_secs="?"
go_rc=0
wait "$go_pid" || go_rc=$?
go_pid=""
read -r go_secs < "$LOGS/go.secs" 2>/dev/null || go_secs="?"
echo "== go gate (${go_secs}s)"
cat "$LOGS/go.log"
if (( go_rc != 0 )); then
  echo "  FAIL go gate (exit $go_rc)"
  failed=1
elif ! GO_GATE=timed bounded 120 "the masker's time (budget 120 s)" bash tests/go.test.sh; then
  echo "  FAIL go gate: the masker's time on hostile text"
  failed=1
fi
_record_secs "go gate" "$go_secs"

# its output shows only on failure (703 lines of test names would bury the results)
unit_secs="?"
if ! wait "$unit_pid"; then
  echo "  FAIL unit tests"
  sed "s/^/    /" "$LOGS/unit.log" | tail -60
  failed=1
else
  read -r unit_secs < "$LOGS/unit.secs" 2>/dev/null || unit_secs="?"
  echo "  ok   unit tests (${unit_secs}s)"
fi
unit_pid=""
_record_secs "unit tests" "$unit_secs"

if (( failed )); then
  echo
  echo "Test logs: $LOGS"
  trap - EXIT
  exit 1
fi

rm -rf "$LOGS"

echo
echo "== timings"
printf '  %s\n' "${TIMES[@]}"
echo
echo "All non-root tests passed."
echo "Live root install/uninstall is deliberately not run by this script."
