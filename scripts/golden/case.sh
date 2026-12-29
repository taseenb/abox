# shellcheck shell=bash
# How a recorder writes a case: OUT/FOLDER/CASE.txt says what the command was, what it said, what it ran and the box it
# left. Sourced by each *-verbs.sh, which has `normalize` and OUT. replay.sh compares the cases with their recordings.
CASE_DIR=${CASE_DIR:-$ROOT} # where the recorder leaves the command's output: c.out, c.err
CAP_CODE=0                  # and its status

# write_case FOLDER/CASE ARGS...: the arguments, the status, the output
write_case() {
  local name=$1 q
  shift
  q=$(printf '%q ' "$@")
  {
    printf '# args: %s\n' "${q% }" | normalize
    printf '# exit: %s\n' "$CAP_CODE"
    printf -- '--- stdout\n'
    normalize < "$CASE_DIR/c.out"
    printf -- '--- stderr\n'
    normalize < "$CASE_DIR/c.err"
  } > "$OUT/$name.txt"
}

# write_calls FOLDER/CASE [PATTERN]: the commands it ran, or those that match PATTERN
write_calls() {
  {
    printf -- '--- calls\n'
    { grep -E "${2:-}" "$TEST_LOG" || true; } | normalize
  } >> "$OUT/$1.txt"
}

# What write_box shows of a box, all from its root. The recorder sets them.
BOX_SKIPPED=()  # paths that are not in the list
BOX_CLOSED=()   # folders whose contents are not in the list
BOX_FILES=()    # files whose text is recorded; one that is absent says so
BOX_PATTERNS=() # files whose text is recorded where there are any

any_path() { # any_path PATTERN...: find's test for one of them, in ANY
  local p
  ANY=(-false)
  for p in "$@"; do ANY+=(-o -path "./$p"); done
}

# write_box FOLDER/CASE [FILE...]: each path with its kind and mode, then the text of the files
write_box() {
  local name=$1 f p
  shift
  local -a skipped closed
  any_path "${BOX_SKIPPED[@]}"; skipped=("${ANY[@]}")
  any_path "${BOX_CLOSED[@]}"; closed=("${ANY[@]}")
  {
    printf -- '--- tree\n'
    (cd "$ROOT" && find . -mindepth 1 \( "${skipped[@]}" \) -prune -o \
      \( "${closed[@]}" \) -printf '%P %y %m (contents not listed)\n' -prune -o \
      -printf '%P %y %m\n') | normalize | LC_ALL=C sort
    for f in "${BOX_FILES[@]}" "$@"; do
      printf -- '--- %s\n' "$f"
      if [[ -f "$ROOT/$f" ]]; then normalize < "$ROOT/$f"; else printf '(absent)\n'; fi
    done
    for p in "${BOX_PATTERNS[@]}"; do
      while IFS= read -r f; do
        printf -- '--- %s\n' "$f" | normalize
        normalize < "$ROOT/$f"
      done < <(cd "$ROOT" && compgen -G "$p" | LC_ALL=C sort)
    done
  } >> "$OUT/$name.txt"
}
