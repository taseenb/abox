#!/usr/bin/env bash
# Go gate: the CLI's format, vet, unit tests (the ten slowest reported), dead code (deadcode), dependency allow-list,
# layering rules, the four release builds and a reproducible build. Needs Go and jq (and deadcode, which is skipped when
# not installed). GO_GATE selects:
#   full (the default, `tests/fast.sh gofull`)  everything
#   quick (tests/run.sh)                         no cross builds or reproducible rebuild
#   units (`tests/fast.sh go`)                   vet and unit tests (tagged, untagged, no -race), no golden unread
#   timed                                        the time bounds alone (the masker's, the markdown quotes')
# GO_GATE_TIMED=later leaves the time bounds to a GO_GATE=timed rerun. ABOX_TEST_DIST_PREBUILT=1: dist/ is the caller's.
set -euo pipefail
QUICK=0 UNITS=0
[[ "${GO_GATE:-full}" == quick ]] && QUICK=1
[[ "${GO_GATE:-full}" == units ]] && UNITS=1

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
CLI="$REPO/cli"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-go-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

command -v go >/dev/null 2>&1 \
  || fail "go is not installed (brew install go; the pinned release is the go line of cli/go.mod)"
pin=$(awk '$1 == "go" { print $2; exit }' "$CLI/go.mod")
[[ -n "$pin" ]] || fail "cli/go.mod has no go line"
export GOTOOLCHAIN="go$pin"
export GOFLAGS=-mod=readonly
# deadcode, pinned (the gate image's Dockerfile installs it; on the Mac: GOBIN=$PWD/tmp/bin go install ...@VERSION).
DEADCODE_VERSION=v0.53.0

# The time bounds are measured alone: they mean nothing under -race or beside other test binaries (the markdown's
# quote depth passes its bound of 500 ms under -race)
timed='^(TestHostileTextIsMaskedInTimeThatDoesNotGrowWithTheSquareOfItsLength|TestMarkdownBoundsTheQuoteDepth)$'
timed_step() {
  (cd "$CLI" && go test -count=1 -run "$timed" ./internal/mask/ ./internal/ui/) || fail "the masker or the markdown is slow on hostile text"
  ok "the masker's and the markdown's time on hostile text, alone and without -race"
}
if [[ "${GO_GATE:-full}" == timed ]]; then
  echo "== the masker's time on hostile text"
  timed_step
  exit 0
fi

modules_not_allowed() {
  local allowed=$1 mod
  while IFS= read -r mod; do
    [[ -n "$mod" ]] || continue
    grep -qxF -- "$mod" <(sed 's/#.*//; s/[[:space:]]*$//' "$allowed") || printf '%s\n' "$mod"
  done
}

verify_sums() {
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$1" && sha256sum -c --quiet SHA256SUMS)
  else
    (cd "$1" && shasum -a 256 -c --quiet SHA256SUMS)
  fi
}

echo "== the Go toolchain is the pinned one"
have=$(cd "$CLI" && go env GOVERSION)
[[ "$have" == "go$pin" ]] || fail "go is $have but cli/go.mod pins go$pin"
ok "go$pin"

if (( ! UNITS )); then
  echo "== gofmt"
  unformatted=$(cd "$CLI" && "$(go env GOROOT)/bin/gofmt" -l .)
  [[ -z "$unformatted" ]] || { printf '%s\n' "$unformatted" >&2; fail "gofmt lists these files: run gofmt -w"; }
  ok "every file is formatted"
fi

# go_test_json FILE: go test -json (stdin) saved to FILE; prints the plain go test lines and every failure's output.
go_test_json() {
  local rc=0
  tee "$1" | jq -rj --unbuffered 'select((.Action == "output" and .Test == null and .Output != "PASS\n") or .Action == "build-output") | .Output' || rc=$?
  jq -rjs '[.[] | select(.Action == "fail" and .Test != null) | "\(.Package) \(.Test)"] as $failed
    | .[] | select(.Action == "output" and .Test != null and ("\(.Package) \(.Test)" | IN($failed[]))) | .Output' "$1"
  return "$rc"
}
# slowest FILE: the ten slowest top-level tests of go test -json's FILE
slowest() {
  echo "  the ten slowest tests:"
  jq -rs '[.[] | select((.Action == "pass" or .Action == "fail") and .Test != null and (.Test | contains("/") | not))]
    | sort_by(-.Elapsed) | .[:10][] | "    \(.Elapsed)s  \(.Package | sub("^github.com/taseenb/abox/cli/"; ""))  \(.Test)"' "$1"
}

echo "== go vet and the unit tests, on the test build (tag aboxtesthooks: the tests set ABOX_TEST and the paths; the layering rules are among them); go vet of both builds alongside"
# The race detector needs cgo (a C compiler); without one the tests still run. GO_GATE=units runs without it.
race=""
if (( ! UNITS )); then
  cc=$(cd "$CLI" && go env CC)
  if [[ "$(cd "$CLI" && go env CGO_ENABLED)" == 1 ]] && command -v "${cc%% *}" >/dev/null 2>&1; then
    race="-race"
  else
    echo "  note - no C compiler: the unit tests run without -race"
  fi
fi
(cd "$CLI" && go vet -tags aboxtesthooks ./...) > "$TMP/vet-tagged.log" 2>&1 &
vet_tagged=$!
(cd "$CLI" && go vet ./...) > "$TMP/vet-release.log" 2>&1 &
vet_release=$!
test_rc=0
# shellcheck disable=SC2086 # $race is one flag or nothing
(cd "$CLI" && ABOX_GOLDEN_SEEN="$TMP/golden-seen" go test -json -count=1 -tags aboxtesthooks $race -skip "$timed" ./...) \
  | go_test_json "$TMP/test.json" || test_rc=$?
wait "$vet_tagged" || { cat "$TMP/vet-tagged.log" >&2; fail "go vet failed (tag aboxtesthooks)"; }
(( test_rc == 0 )) || fail "go test failed"
ok "vet and tests pass${race:+ (with -race)}"
slowest "$TMP/test.json"
bash "$REPO/tests/stale-artifacts.test.sh" go "$TMP/golden-seen" || fail "a Go golden no test reads"
if [[ "${GO_GATE_TIMED:-now}" == later ]]; then
  echo "  note - the masker's time on hostile text is measured by the caller, later (GO_GATE_TIMED=later)"
else
  timed_step
fi

echo "== the release build (untagged): no internal command, no test switch, no path override"
wait "$vet_release" || { cat "$TMP/vet-release.log" >&2; fail "the release build does not vet"; }
(cd "$CLI" && go test -count=1 ./cmd/abox/ ./internal/testhooks/ ./internal/box/ && go test -count=1 -run Release ./internal/sys/ && go test -count=1 -run TestARelease ./internal/apply/) \
  || fail "the release build reads a test switch"
ok "the release build vets, and reads no test switch"
if (( UNITS )); then
  echo "go units passed"
  exit 0
fi

# What deadcode reports, as `FILE: SYMBOL` lines (no line numbers, so a moved function still matches the allow-list).
allowed_lines() { sed 's/#.*//; s/[[:space:]]*$//' "$1" | grep -v '^$' | sort -u || true; }
# stdin: the dead lines; prints those the allow-list ($1) does not name
dead_not_allowed() { grep -vxFf <(allowed_lines "$1") || true; }
deadcode_run() { # deadcode of one build ($1: test or release) on one OS ($2), raw, into $TMP/deadcode.$1.$2
  local tags=() out="$TMP/deadcode.$1.$2"
  [[ "$1" == test ]] && tags=(-tags aboxtesthooks)
  (cd "$CLI" && CGO_ENABLED=0 GOOS="$2" "$deadcode" ${tags[@]+"${tags[@]}"} ./cmd/abox) >"$out" 2>"$out.err" || echo "deadcode exited $?" >>"$out.err"
}
dead_of() { # one build's ($1) unreachable functions on both OSes: a function reached on either is not dead
  local os out
  for os in linux darwin; do
    out="$TMP/deadcode.$1.$os"
    [[ ! -s "$out.err" ]] || { cat "$out.err" >&2; fail "deadcode failed or wrote to stderr for the $1 build, GOOS=$os"; }
    if grep -qvE '^[^:]+:[0-9]+:[0-9]+: unreachable func: .+$' "$out"; then
      grep -vE '^[^:]+:[0-9]+:[0-9]+: unreachable func: .+$' "$out" >&2
      fail "deadcode printed a line this guard does not read"
    fi
    sed -E 's/^([^:]+):[0-9]+:[0-9]+: unreachable func: (.*)$/\1: \2/' "$out" | sort -u >"$TMP/dead.$1.$os"
  done
  comm -12 "$TMP/dead.$1.linux" "$TMP/dead.$1.darwin"
}

echo "== no dead code: every function is reachable from the test build (deadcode $DEADCODE_VERSION, tag aboxtesthooks) and from the release build"
dockerfile="$REPO/scripts/dev/linux-gate/Dockerfile"
if [[ -f "$dockerfile" ]]; then
  grep -qx "ARG DEADCODE_VERSION=$DEADCODE_VERSION" "$dockerfile" \
    || fail "scripts/dev/linux-gate/Dockerfile does not pin DEADCODE_VERSION=$DEADCODE_VERSION (the gate image and this script agree)"
fi
deadcode=$(command -v deadcode || true)
[[ -n "$deadcode" || ! -x "$REPO/tmp/bin/deadcode" ]] || deadcode="$REPO/tmp/bin/deadcode"
if [[ -z "$deadcode" ]]; then
  echo "  skip - deadcode not installed (GOBIN=\$PWD/tmp/bin go install golang.org/x/tools/cmd/deadcode@$DEADCODE_VERSION; the Linux gate image has it from its next build)"
else
  have_dc=$(go version -m "$deadcode" | awk '$1 == "mod" && $2 == "golang.org/x/tools" { print $3; exit }')
  [[ "$have_dc" == "$DEADCODE_VERSION" ]] || fail "$deadcode is x/tools ${have_dc:-of an unknown version}, this script pins $DEADCODE_VERSION"
  allow="$CLI/testdata/deadcode-allow.txt"
  [[ -f "$allow" ]] || fail "cli/testdata/deadcode-allow.txt is missing"
  pids=()
  for build in test release; do
    for os in linux darwin; do
      deadcode_run "$build" "$os" &
      pids+=($!)
    done
  done
  for pid in "${pids[@]}"; do wait "$pid" || true; done # a failed run leaves its stderr, which dead_of reports
  dead_of test >"$TMP/dead"
  new=$(dead_not_allowed "$allow" <"$TMP/dead")
  [[ -z "$new" ]] || { printf '%s\n' "$new" >&2; fail "unreachable functions (delete them, or name them with a reason in cli/testdata/deadcode-allow.txt)"; }
  # a function dead only in the release build is reached only by a test hook: it moves behind the aboxtesthooks tag
  new=$(dead_of release | dead_not_allowed "$allow")
  [[ -z "$new" ]] || { printf '%s\n' "$new" >&2; fail "unreachable from the release build (only a test hook calls them: move them behind the aboxtesthooks tag)"; }
  stale=$(allowed_lines "$allow" | grep -vxFf "$TMP/dead" || true)
  [[ -z "$stale" ]] || { printf '%s\n' "$stale" >&2; fail "cli/testdata/deadcode-allow.txt names functions that are reachable now (delete the lines)"; }
  ok "no unreachable function outside the allow-list, in either build ($(allowed_lines "$allow" | wc -l | tr -d ' ') listed)"
  printf '# one\na.go: One   # why\n\n' >"$TMP/allow.probe"
  [[ "$(printf 'a.go: One\nb.go: Two\n' | dead_not_allowed "$TMP/allow.probe")" == "b.go: Two" ]] \
    || fail "the dead-code guard did not single out an unlisted function"
  ok "the guard names an unlisted function"
fi

echo "== dependencies: verified, no replace, only allowed modules"
(cd "$CLI" && go mod verify >/dev/null) || fail "go mod verify failed"
if grep -Eq '^[[:space:]]*(replace|exclude|retract)[[:space:]]' "$CLI/go.mod"; then
  fail "cli/go.mod has a replace, exclude or retract directive"
fi
extra=$(cd "$CLI" && go list -m -f '{{if not .Main}}{{.Path}}{{end}}' all | modules_not_allowed "$CLI/ALLOWED_DEPS")
[[ -z "$extra" ]] || { printf '%s\n' "$extra" >&2; fail "modules that are not on cli/ALLOWED_DEPS"; }
ok "the module graph is within cli/ALLOWED_DEPS"
got=$(printf 'golang.org/x/term\nexample.com/evil\n' | modules_not_allowed "$CLI/ALLOWED_DEPS")
[[ "$got" == "example.com/evil" ]] || fail "the allow-list guard did not single out the unlisted module (got: $got)"
ok "the allow-list guard names an unlisted module"

want=$(tr -d '[:space:]' < "$REPO/VERSION")
if (( QUICK )); then
  echo "== the four release builds and the reproducible rebuild: skipped (GO_GATE=quick; tests/fast.sh gofull runs them)"
else
echo "== the four release builds"
bash "$REPO/scripts/build.sh" --out "$TMP/dist" --version 0.0.0-test >"$TMP/build.log" 2>&1 \
  || { cat "$TMP/build.log" >&2; fail "scripts/build.sh failed"; }
for target in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
  bin="$TMP/dist/abox_0.0.0-test_$target"
  [[ -x "$bin" ]] || fail "missing build for $target"
  info=$(go version -m "$bin")
  grep -q 'CGO_ENABLED=0' <<<"$info" || fail "$target is not a static build (CGO_ENABLED is not 0)"
  grep -q -- '-trimpath=true' <<<"$info" || fail "$target was not built with -trimpath"
  printf '  size - %-12s %s bytes\n' "$target" "$(wc -c < "$bin" | tr -d ' ')"
done
verify_sums "$TMP/dist" || fail "SHA256SUMS does not match the builds"
ok "four static builds with a matching SHA256SUMS"
fi

echo "== the host build runs and carries the version of the VERSION file"
if [[ "${ABOX_TEST_DIST_PREBUILT:-0}" == 1 ]]; then
  host_bin="$REPO/dist/abox_${want}_$(go env GOOS)_$(go env GOARCH)"
  [[ -x "$host_bin" ]] || fail "no $host_bin (ABOX_TEST_DIST_PREBUILT=1: the caller builds dist/)"
else
  bash "$REPO/scripts/build.sh" --host --out "$TMP/host" >"$TMP/build.log" 2>&1 \
    || { cat "$TMP/build.log" >&2; fail "scripts/build.sh --host failed"; }
  host_bin=$(ls "$TMP"/host/abox_*_"$(go env GOOS)"_"$(go env GOARCH)")
fi
[[ "$("$host_bin" version)" == "abox $want" ]] || fail "the host build says '$("$host_bin" version)', want 'abox $want'"
ok "abox version prints abox $want"

if (( ! QUICK )); then
echo "== the build is reproducible (the same bytes from another directory)"
mkdir -p "$TMP/copy/scripts"
cp -R "$CLI" "$TMP/copy/cli"
cp "$REPO/VERSION" "$TMP/copy/VERSION"
cp "$REPO/scripts/build.sh" "$TMP/copy/scripts/build.sh"
# a go.work above cli/ could replace a module of root's build: the build never reads one
printf 'go %s\n\nuse ./cli\n\nreplace golang.org/x/term => ./no-such-term\n' "$pin" > "$TMP/copy/go.work"
bash "$TMP/copy/scripts/build.sh" --out "$TMP/dist2" --version 0.0.0-test >"$TMP/build2.log" 2>&1 \
  || { cat "$TMP/build2.log" >&2; fail "the build from the copy failed (did it read the planted go.work?)"; }
cmp -s "$TMP/dist/SHA256SUMS" "$TMP/dist2/SHA256SUMS" \
  || { diff "$TMP/dist/SHA256SUMS" "$TMP/dist2/SHA256SUMS" >&2 || true; fail "the two builds differ"; }
ok "both builds hash identically"
fi

echo "== the unit launchers stay POSIX sh and never need the abox binary; only the helper units run it"
# A broken CLI must never stop a daemon: no launcher or daemon unit runs the abox CLI, and launchers stay plain sh.
launchers="bin/agentd-wrapper bin/web-wrapper extensions/opencode/bin/opencode-server-wrapper extensions/opencode/bin/opencode-tui-wrapper extensions/claude-code/bin/claude-tui-wrapper bin/workspace-helper"
for f in $launchers; do
  [[ "$(head -n 1 "$REPO/$f")" == '#!/bin/sh' ]] || fail "$f is not a #!/bin/sh script"
  sh -n "$REPO/$f" || fail "$f does not parse as sh"
  if grep -v '^[[:space:]]*#' "$REPO/$f" \
      | grep -nE '^[[:space:]]*((exec|sudo|command)[[:space:]]+)*("?[^[:space:]"]*/)?abox"?([[:space:]]|$)|bin/abox([^-A-Za-z0-9_]|$)|\)/abox"?([[:space:]]|$)'; then
    fail "$f runs the abox CLI"
  fi
done
for f in "$REPO"/bin/*; do
  [[ -x "$f" ]] || fail "bin/$(basename "$f") is not executable"
  mode=$(git -C "$REPO" ls-files -s -- "bin/$(basename "$f")" | cut -c1-6) # empty outside a checkout
  [[ -z "$mode" || "$mode" == 100755 ]] || fail "bin/$(basename "$f") is not executable in git (a checkout would not run it)"
done
if command -v shellcheck >/dev/null 2>&1; then
  # shellcheck disable=SC2086 # the list is words
  (cd "$REPO" && shellcheck -s sh $launchers) || fail "the launchers are not shellcheck-clean as sh"
fi
# an extension's units are written by abox from its manifest's services: none is a template here
helpers="abox-admin@.service abox-secrets-proxy.service abox-backup.service abox-restart-owed.service abox-gateway.service"
for u in "$REPO"/systemd/*; do
  n=$(basename "$u")
  if [[ " $helpers " == *" $n "* ]]; then
    grep -qE '^ExecStart=__ABOX_TREE__/bin/abox [a-z]' "$u" || fail "$n does not run __ABOX_TREE__/bin/abox"
    grep -qE '^SyslogIdentifier=[a-z-]+$' "$u" || fail "$n has no SyslogIdentifier="
  elif grep -nE '^Exec[A-Za-z]*=.*bin/abox([^-A-Za-z0-9_]|$)' "$u"; then
    fail "$n runs the abox CLI"
  fi
done
for n in $helpers; do
  [[ -e "$REPO/systemd/$n" ]] || fail "no unit template $n"
done
printf '#!/bin/sh\n# abox config sync\nexec "$ABOX_TREE/bin/abox" run\n' | grep -v '^[[:space:]]*#' \
  | grep -qE 'bin/abox([^-A-Za-z0-9_]|$)' || fail "the launcher check misses a call of bin/abox"
printf '#!/bin/sh\nexec "$(dirname "$0")/abox" run "$@"\n' | grep -v '^[[:space:]]*#' \
  | grep -qE '\)/abox"?([[:space:]]|$)' || fail "the launcher check misses an exec of \$(dirname \"\$0\")/abox"
printf 'echo "run: sudo abox config sync"\n  abox doctor\n' \
  | grep -cE '^[[:space:]]*((exec|sudo|command)[[:space:]]+)*("?[^[:space:]"]*/)?abox"?([[:space:]]|$)' | grep -qx 1 \
  || fail "the launcher check does not tell a message from a call"
ok "six launchers, plain sh, none runs the CLI; only the five helper units run bin/abox; the downgrade shim is one exec"

echo "go gate passed"
