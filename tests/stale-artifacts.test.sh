#!/usr/bin/env bash
# Stale-artifact check: no golden or fixture stays once nothing reads it.
#   bash tests/stale-artifacts.test.sh             the fixtures and vectors by name, and this check's own negatives
#   bash tests/stale-artifacts.test.sh go SEEN     after `go test ./...` with ABOX_GOLDEN_SEEN=SEEN: every Go golden was
#                                                  read by a test (tests/go.test.sh, tests/fast.sh go)
#   bash tests/stale-artifacts.test.sh e2e SEEN    after every e2e file ran with ABOX_GOLDEN_SEEN=SEEN: every e2e golden
#                                                  was compared (tests/fast.sh e2e, the unit block of tests/run.sh)
# Goldens are checked by use (the recorders append each one read to SEEN; a folder covers its files; an e2e golden is a
# section of its file, named `FILE: TITLE`); a fixture or
# vector by name (it must appear in a test source or script). The replays check their own recordings (MISSING).
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$REPO"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-stale.XXXXXX")
trap 'rm -rf "$TMP"' EXIT

# files ROOT...: the files under each ROOT, repository-relative, sorted (dot files such as .DS_Store are not artifacts)
files() { find "$@" -name '.*' -prune -o -type f -print | LC_ALL=C sort; }

# unseen ROOT SEEN: stdin's files that neither SEEN (absolute paths, one a line) nor a folder in it names
unseen() {
  awk -v root="$1/" '
    FNR == NR { if (index($0, root) == 1) seen[substr($0, length(root) + 1)] = 1; next }
    {
      p = $0
      while (p != "") {
        if (p in seen) next
        if (p !~ /\//) break
        sub(/\/[^\/]*$/, "", p)
      }
      print
    }' "$2" -
}

# check_seen KIND SEEN FILE...: fails on a listed file nothing read
check_seen() {
  local kind=$1 seen=$2 stale
  shift 2
  [[ -s "$seen" ]] || fail "$kind: the seen list $seen is missing or empty (did the tests run with ABOX_GOLDEN_SEEN?)"
  (( $# > 0 )) || fail "$kind: no golden found to check"
  stale=$(printf '%s\n' "$@" | unseen "$REPO" "$seen")
  [[ -z "$stale" ]] || { printf '%s\n' "$stale" >&2; fail "$kind goldens no test read (delete them, or the test that should read them lost its golden)"; }
  printf '  ok - every %s golden was read (%s)\n' "$kind" "$#"
}

# Recordings the Go tests do not read: the replays' and the frozen probe/ ones.
go_goldens() {
  files cli/testdata/golden cli/internal \
    | grep -E '^cli/(testdata/golden/|internal/.*/testdata/golden/)' \
    | grep -vE '^cli/testdata/golden/(diag|install|life|upgrade|harness|box-apply/apply2?|box-secrets/(auth2?|provider2?|model2?|argv|probe))/'
}

# e2e_sections: stdin's e2e golden files as `FILE: TITLE`, one for each case that a file holds
e2e_sections() {
  local file
  while IFS= read -r file; do awk -v file="$file" '/^## / { print file ": " substr($0, 4) }' "$file"; done
}

# fixture_units ROOT...: each ROOT's entries: a file is named by its name, a folder by the folder's
fixture_units() {
  local root entry
  for root in "$@"; do
    for entry in "$root"/*; do
      [[ -e "$entry" && "${entry##*/}" != golden ]] || continue
      printf '%s\n' "$entry"
    done
  done
}

# test_corpus: every test source and test script, one file, without the comment lines, which use no fixture (the fixtures
# and goldens themselves are not in it)
test_corpus() {
  {
    find cli -name '*_test.go' -o -path 'cli/internal/clitest/*.go' -o -path 'cli/internal/sys/systest/*.go'
    find runner/test -path runner/test/fixtures -prune -o -path runner/test/golden -prune -o -type f -name '*.ts' -print
    find web/src -name '*.test.ts' -o -name '*.test.tsx'
    find extensions -path 'extensions/*/test/fixtures' -prune -o -path 'extensions/*/test/*' -type f \( -name '*.ts' -o -name '*.tsx' \) -print
    find tests -path tests/fixtures -prune -o -type f -print
    find scripts -type f \( -name '*.sh' -o -name '*.mjs' -o -name '*.py' \)
  } | LC_ALL=C sort | while IFS= read -r f; do grep -vE '^[[:space:]]*(//|#|/?\*)' "$f" || true; done
}

# unnamed CORPUS: stdin's fixture paths whose last part the corpus does not name
unnamed() {
  local entry
  while IFS= read -r entry; do
    grep -qF -- "${entry##*/}" "$1" || printf '%s\n' "$entry"
  done
}

fixture_roots() {
  local roots=(cli/testdata runner/test/fixtures tests/fixtures) d
  while IFS= read -r d; do roots+=("$d"); done < <(find cli/internal -type d -name testdata | LC_ALL=C sort)
  # an extension's own tests and fixtures (extensions/ID/test/)
  while IFS= read -r d; do roots+=("$d"); done < <(find extensions -path 'extensions/*/test/fixtures' -type d | LC_ALL=C sort)
  printf '%s\n' "${roots[@]}"
}

case "${1:-}" in
  go)
    [[ $# == 2 ]] || fail "usage: $0 go SEEN"
    echo "== the Go goldens: each read by a test"
    mapfile_go=()
    while IFS= read -r f; do mapfile_go+=("$f"); done < <(go_goldens)
    check_seen Go "$2" "${mapfile_go[@]}"
    exit 0
    ;;
  e2e)
    [[ $# == 2 ]] || fail "usage: $0 e2e SEEN"
    echo "== the e2e goldens: each compared by a case"
    mapfile_e2e=()
    while IFS= read -r f; do mapfile_e2e+=("$f"); done < <(files runner/test/golden/e2e | e2e_sections)
    check_seen e2e "$2" "${mapfile_e2e[@]}"
    exit 0
    ;;
  "") ;;
  *) fail "usage: $0 [go SEEN | e2e SEEN]" ;;
esac

echo "== fixtures and vectors: each named by a test source or script"
test_corpus > "$TMP/corpus"
roots=()
while IFS= read -r d; do roots+=("$d"); done < <(fixture_roots)
stale=$(fixture_units "${roots[@]}" | unnamed "$TMP/corpus")
[[ -z "$stale" ]] || { printf '%s\n' "$stale" >&2; fail "fixtures no test names (delete them)"; }
printf '  ok - %s fixture roots, every entry named\n' "${#roots[@]}"

echo "== Go test files: named by subject, never by release"
named=$(find cli -name '*0[0-9][0-9]*_test.go' | LC_ALL=C sort)
[[ -z "$named" ]] || { printf '%s\n' "$named" >&2; fail "test files named by a release (name each by its subject)"; }
printf '  ok - no *0NN*_test.go\n'

echo "== the check's own negatives"
mkdir -p "$TMP/neg/goldens/case" "$TMP/neg/fixtures/kept-folder"
: > "$TMP/neg/goldens/read.json"
: > "$TMP/neg/goldens/planted.json"
: > "$TMP/neg/goldens/case/one.txt"
printf '%s\n' "$TMP/neg/goldens/read.json" "$TMP/neg/goldens/case" > "$TMP/neg/seen"
got=$(printf '%s\n' goldens/case/one.txt goldens/planted.json goldens/read.json | unseen "$TMP/neg" "$TMP/neg/seen")
[[ "$got" == goldens/planted.json ]] || fail "the golden check did not single out the planted golden (got: $got)"
printf '  ok - a planted golden fails it; a read file and a file under a read folder pass\n'
: > "$TMP/neg/fixtures/kept.json"
: > "$TMP/neg/fixtures/planted.json"
printf 'readFileSync("kept.json"); join(FIXTURES, "kept-folder")\n' > "$TMP/neg/corpus"
got=$(fixture_units "$TMP/neg/fixtures" | unnamed "$TMP/neg/corpus")
[[ "$got" == "$TMP/neg/fixtures/planted.json" ]] || fail "the fixture check did not single out the planted fixture (got: $got)"
printf '  ok - a planted fixture fails it; a named file and a named folder pass\n'
: > "$TMP/neg/empty"
if (check_seen probe "$TMP/neg/empty" goldens/read.json) 2>/dev/null; then fail "an empty seen list passed"; fi
printf '  ok - an empty seen list fails it (the tests did not record)\n'

echo "stale-artifact check passed"
