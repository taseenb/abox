#!/usr/bin/env bash
# The fast inner-loop gate: the checks a change needs (tests/select.sh names them), not the release gate. Items run in the order given; the run stops
# at the first failure:
#   go               GO_GATE=units tests/go.test.sh: go vet and go test -count=1 under cli/, tagged (aboxtesthooks)
#                    and the release build's own tests untagged, no race, no cross-builds; then no Go golden unread
#   gofull           tests/go.test.sh, the whole Go gate
#   runner           the runner's typecheck, then every runner/test/*.test.ts except the e2e files, then each extension's own
#                    tests (extensions/ID/test/*.test.ts) and each example's (examples/NAME/test/*.test.ts)
#   runner:NAME      runner/test/NAME.test.ts
#   runner:ID/NAME   extensions/ID/test/NAME.test.ts (runner:github/ops)
#   e2e              every e2e file (runner/test/e2e-*.test.ts), in parallel, then no e2e golden uncompared
#   e2e:FAMILY       runner/test/e2e-FAMILY.test.ts (e2e:par-a, e2e:app, ...)
#   NAME             tests/NAME.test.sh (the suite's own name)
#   replay:GROUP     scripts/golden/replay.sh GROUP (secrets, apply, diag, life, upgrade, install, harness)
# The replay groups run at once, in the background, beside the other items. On a
# clean tree an item that passed on the same inputs is skipped as CACHED (the ledger, tests/lib/ledger.sh;
# NO_CACHE=1 runs it). The full gate (before a release, never this) is tests/gate.sh or tests/run.sh.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# every item runs with a budget and fails fast with TIMEOUT (tests/bounded.sh)
# shellcheck source=tests/bounded.sh
. "$REPO/tests/bounded.sh"
# shellcheck source=tests/lib/blocks.sh
. "$REPO/tests/lib/blocks.sh"
# shellcheck source=scripts/golden/lib.sh
. "$REPO/scripts/golden/lib.sh"
# shellcheck source=tests/lib/ledger.sh
LEDGER_REPO=$REPO . "$REPO/tests/lib/ledger.sh"
cd "$REPO"

usage() { # the header comment, up to its first non-comment line
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "${BASH_SOURCE[0]}"
  exit 2
}

(( $# > 0 )) || usage

items=("$@")
need_dist=0
for item in "${items[@]}"; do
  case "$item" in
    go|gofull|runner|e2e|stale-artifacts) ;;
    site|publish|brand|web-unit) ;; # need no Go build
    website) ;; # builds its own client for the facts gate (tests/lib/commands.sh), as docs does
    runner:*)
      name=${item#runner:}
      case "$name" in */*) want="extensions/${name%%/*}/test/${name#*/}.test.ts" ;; *) want="runner/test/$name.test.ts" ;; esac
      [[ -f "$want" ]] || { echo "fast: no such runner test: $want" >&2; exit 2; }
      ;;
    e2e:*)
      [[ -f "runner/test/e2e-${item#e2e:}.test.ts" ]] || { echo "fast: no such e2e family: runner/test/e2e-${item#e2e:}.test.ts" >&2; exit 2; }
      ;;
    replay:*)
      group=${item#replay:}
      replay_names | grep -qxF -- "$group" \
        || { echo "fast: unknown replay group: $group ($(replay_names | paste -sd, - | sed 's/,/, /g'))" >&2; exit 2; }
      ;;
    *)
      [[ -f "tests/$item.test.sh" ]] || { echo "fast: no such suite: tests/$item.test.sh" >&2; exit 2; }
      ;;
  esac
done

# the ledger: on a clean tree, an item that passed on the same inputs and platform is not run again
sha=$(ledger_clean_head) || sha=""
platform=$(ledger_platform local)
run=() keys=()
for item in "${items[@]}"; do
  key=""
  if [[ -n "$sha" ]]; then key=$(ledger_key "$item" "$platform" "$sha") || key=""; fi
  if ledger_has "$key"; then
    echo "CACHED $item (it passed on this tree before: tmp/ledger/passed.tsv; NO_CACHE=1 runs it)"
    continue
  fi
  run+=("$item")
  keys+=("$key")
  case "$item" in
    go|gofull|runner|runner:*|e2e|e2e:*|stale-artifacts|site|publish|website|boundary|brand|web-unit) ;;
    *) need_dist=1 ;; # a replay or a shell suite runs the test build
  esac
done
(( ${#run[@]} > 0 )) || { echo "fast: every item passed on this tree before"; exit 0; }

TIMES=()
# _record NAME START [END]: END defaults to now
_record() { TIMES+=("$(printf '%-28s %3ss' "$1" "$(( ${3:-$(date +%s)} - $2 ))")"); }
# _pass I START [END]: item I passed: its time, and its ledger line on a clean tree
_pass() {
  _record "${run[$1]}" "$2" "${3:-}"
  ledger_add "${keys[$1]}" "${run[$1]}" "$platform" "$sha" "$(( ${3:-$(date +%s)} - $2 ))"
}

# the replay groups in the background: each its own root and output folder (scripts/golden/replays.sh); a failure or
# an exit elsewhere stops them
BG=$(mktemp -d "${TMPDIR:-/tmp}/abox-fast.XXXXXX")
BG_PIDS=() BG_IDX=()
# shellcheck disable=SC2329 # the EXIT trap's
_stop_bg() {
  local p
  for p in ${BG_PIDS[@]+"${BG_PIDS[@]}"}; do _kill_tree "$p"; done
  rm -rf "$BG"
}
trap _stop_bg EXIT

if (( need_dist )); then
  t=$(date +%s)
  echo "== dist/ for this machine"
  bash scripts/build.sh --host --out "$REPO/dist" >/dev/null
  # shellcheck source=hooks.sh
  . "$REPO/tests/hooks.sh"
  abox_test_hooks "$REPO" || exit 1
  _record "dist build" "$t"
fi

for i in "${!run[@]}"; do
  item=${run[$i]}
  [[ "$item" == replay:* ]] || continue
  (
    t=$(date +%s) rc=0
    bounded "${ABOX_BUDGET_REPLAY:-600}" "$item (budget ABOX_BUDGET_REPLAY)" \
      bash scripts/golden/replay.sh "${item#replay:}" > "$BG/$i.log" 2>&1 || rc=$?
    echo "$t $(date +%s) $rc" > "$BG/$i.status"
  ) &
  BG_PIDS+=("$!")
  BG_IDX+=("$i")
done

for i in "${!run[@]}"; do
  item=${run[$i]}
  t=$(date +%s)
  case "$item" in
    replay:*) continue ;;
    go)
      echo "== go vet and go test"
      GO_GATE=units bounded "${ABOX_BUDGET_GO:-600}" "go (budget ABOX_BUDGET_GO)" bash tests/go.test.sh
      _pass "$i" "$t"
      ;;
    gofull)
      echo "== the full Go gate"
      bounded "${ABOX_BUDGET_GO:-600}" "gofull (budget ABOX_BUDGET_GO)" bash tests/go.test.sh
      _pass "$i" "$t"
      ;;
    runner)
      echo "== runner: typecheck and the unit tests (not e2e)"
      units=()
      while IFS= read -r f; do units+=("$f"); done < <(runner_unit_files)
      ( cd runner && ./node_modules/.bin/tsc --noEmit && ./node_modules/.bin/tsc --noEmit -p tsconfig.pages.json )
      bounded "${ABOX_BUDGET_UNIT:-600}" "runner (budget ABOX_BUDGET_UNIT)" runner_tsx "${units[@]}"
      _pass "$i" "$t"
      ;;
    runner:*)
      echo "== runner: ${item#runner:}"
      name=${item#runner:}
      case "$name" in */*) file="../extensions/${name%%/*}/test/${name#*/}.test.ts" ;; *) file="test/$name.test.ts" ;; esac
      bounded "${ABOX_BUDGET_UNIT:-600}" "$item (budget ABOX_BUDGET_UNIT)" runner_tsx "$file"
      _pass "$i" "$t"
      ;;
    e2e)
      echo "== e2e: every file, in parallel"
      files=()
      while IFS= read -r f; do files+=("$f"); done < <(e2e_files)
      seen=$(mktemp "${TMPDIR:-/tmp}/abox-golden-seen.XXXXXX")
      ABOX_GOLDEN_SEEN="$seen" bounded "${ABOX_BUDGET_E2E:-600}" "e2e (budget ABOX_BUDGET_E2E)" runner_tsx "${files[@]}"
      bash tests/stale-artifacts.test.sh e2e "$seen"
      rm -f "$seen"
      _pass "$i" "$t"
      ;;
    e2e:*)
      echo "== e2e: ${item#e2e:}"
      bounded "${ABOX_BUDGET_E2E:-600}" "$item (budget ABOX_BUDGET_E2E)" runner_tsx "test/e2e-${item#e2e:}.test.ts"
      _pass "$i" "$t"
      ;;
    *)
      echo "== suite: $item"
      bash -n "tests/$item.test.sh"
      bounded "${ABOX_BUDGET_PHASE:-300}" "suite:$item (budget ABOX_BUDGET_PHASE)" bash "tests/$item.test.sh"
      _pass "$i" "$t"
      ;;
  esac
done

failed=0
for n in "${!BG_IDX[@]}"; do
  i=${BG_IDX[$n]}
  wait "${BG_PIDS[$n]}" || true
  echo "== ${run[$i]}"
  cat "$BG/$i.log" 2>/dev/null || true
  read -r t end rc < "$BG/$i.status" 2>/dev/null || { t=$(date +%s) end=$t rc=1; }
  if (( rc == 0 )); then _pass "$i" "$t" "$end"; else _record "${run[$i]} FAILED" "$t" "$end"; failed=1; fi
done

echo
echo "== timings"
printf '  %s\n' "${TIMES[@]}"
exit "$failed"
