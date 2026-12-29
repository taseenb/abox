#!/usr/bin/env bash
# This repository is public: nothing of the maintainer's own life or machines is in it. Keys and tokens are the business of
# tests/secrets.test.sh. The names to look for are private too, so they are not here: plans/private-words.txt (the
# maintainer's private repository, checked out as plans/) has one extended regular expression a line, matched as a whole word
# in any case. Without that file, only the general rules run.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
cd "${ABOX_PUBLIC_TREE:-$REPO}"   # another git repository: this test's own planted faults, or a tree to check

# no \b in a pattern: git grep on macOS takes it for nothing and finds nothing. The Public Suffix List and the lockfiles are
# others' data
search() { git grep -nIE "$@" -- . ':!cli/internal/box/public_suffix_list.dat' ':!*package-lock.json' | cut -c1-240 || true; }
none() { # none WHAT HITS
  [[ -z "$2" ]] || { printf '%s\n' "$2" | head -20 >&2; fail "$1"; }
}

none "the plans, scratch files or local secrets are tracked" \
  "$(git ls-files | grep -E '^(plans|tmp)/|(^|/)(\.llm[^/]*|\.env|id_(rsa|ed25519)|[^/]+\.(pem|p12|key))$' || true)"
ok "no plan, scratch file or local secret is tracked"

none "a file points to a plan, which a reader does not have" \
  "$(search 'plans/(PRE-|0\.[0-9]+_|[A-Z]{4,}[/ ])|\(plan [0-9]|\(the user, 20' | grep -v '^tests/public\.test\.sh:' || true)"
ok "no file points to a private plan"

# a home folder is an invented one's: abox's own accounts, or a name of this list
homes='tester|admin|adm|charlie|carol|pat|person|agents|agentd|me|you|dev|nobody-here|parity-no-such-user|workspace|hindsight|outside-hello|[a-z]'
none "a home folder of a real person or machine (add an invented name to this test's list)" \
  "$(git grep -hoIE '/(home|Users)/[A-Za-z0-9_-]+' -- . ':!CHANGELOG.md' | sort -u | grep -vE "^/(home|Users)/(abox[a-z0-9-]*|NAME|USER|$homes)$" || true)"
ok "every home folder is an invented one"

none "a personal mail address" \
  "$(search '[A-Za-z0-9._%+-]+@(gmail|googlemail|outlook|hotmail|live|icloud|me|yahoo|proton|protonmail|pm|gmx|fastmail)\.[a-z]{2,3}([^A-Za-z]|$)')"
ok "no personal mail address"

none "a file over 1 MB" "$(git ls-files -z | xargs -0 wc -c 2>/dev/null | awk '$1 > 1048576 && $2 != "total"' || true)"
ok "no file over 1 MB"

# an archive cannot be reviewed, and build output is made again from its source. The archives here are the tests' own
archives='cli/testdata/(backup-[0-9.]+/[^/]+|golden/box/fixtures/ui/v2)\.(tar\.gz|tgz)|tests/fixtures/opencode-plugin\.tgz'
none "an archive, a binary or build output is tracked" "$(git ls-files \
  | grep -E '\.(tar|tgz|gz|zip|7z|bz2|xz|zst|deb|rpm|dmg|exe|dll|so|dylib|o|a|class|jar|pyc|wasm)$|(^|/)(dist|node_modules|coverage|\.astro|__pycache__)/' \
  | grep -vxE "$archives" || true)"
ok "no archive, binary or build output but the ones this test names"

# every account of a machine can make a folder in /tmp first, so an instruction makes a new one with mktemp (six characters
# that nobody can guess), never a fixed one
none "an instruction names a fixed folder below /tmp (make a new one with mktemp -d /tmp/abox.XXXXXX)" \
  "$(git grep -nIE '(^|[^A-Za-z0-9_./}~-])/tmp/[A-Za-z0-9_]' -- '*.md' '*.mdx' .github ':!CHANGELOG.md' \
    | grep -vE '/tmp/[A-Za-z0-9_-]+\.[A-Za-z0-9]{6}([^A-Za-z0-9]|$)|private `/tmp`' | cut -c1-240 || true)"
ok "no instruction names a fixed folder below /tmp"

# a comment or a page says what is, so it names no old version of abox and no code of a plan
text() { # text PATTERN: the comments and pages that hold it. Another program's version has its name before it, and
  # 0.1.0 and 0.2.0 are the versions of an author's extension in the examples
  { git grep -nIE "$1" -- '*.md' '*.mdx' ':!CHANGELOG.md' ':!*/testdata/*'
    git grep -nIE "((^|[^:])//|(^|[[:space:]])(#|/?\*+|--|<!--))([[:space:]].*)?$1" -- . ':!*.md' ':!*.mdx' ':!*/testdata/*' ':!*.json' ':!*.dat' ':!*LICENSE*'
  } | grep -viE "(pgvector|sdk|coding-agents\`?|sudo-rs):? ?(version )?v?0\." | grep -vE '(^|[^0-9.])0\.[12]\.0([^0-9.]|$)' | cut -c1-240 || true
}
# the update from 0.43.1 is the one step from an older version, and the line says so
none "a comment or a page names a version of abox before 0.44" \
  "$(text '(^|[^0-9.])0\.([0-9]|[1-3][0-9]|4[0-3])\.[0-9]{1,2}([^0-9.]|\.[^0-9]|\.?$)' | grep -vE '[Uu]pdat.*0\.43\.1|0\.43\.1.*[Uu]pdat' || true)"
none "a comment or a page names a code of a plan" "$(text '(\((the |0\.[0-9.]+, )?[A-Z]{1,3}-?[0-9]{1,2}[,;)]|slice [0-9])' | grep -v '(UTF-8[,;)]' || true)"
ok "no comment or page names an old version of abox or a code of a plan"

# the same in a string or in test data, where a version alone may be an example: only a note in brackets counts
none "a string or test data has a note with an old version of abox or a code of a plan" \
  "$(search '\((a run of |the |before |since )?0\.([0-9]|[1-3][0-9]|4[0-3])\.[0-9]+( [A-Z][0-9]|, [A-Z][0-9]|\))|(recorded|added|removed|kept) (since|in) 0\.[0-9]+\.[0-9]+|the 0\.[0-9]+\.[0-9]+ rule' \
    | grep -vE '^tests/(public|docs)\.test\.sh:|this abox \(0\.|0\.43\.1' || true)"
ok "no string or test data has a note with an old version or a code of a plan"

words=plans/private-words.txt
if [[ -f "$words" ]]; then
  n=0
  while IFS= read -r word; do
    [[ -n "$word" && "$word" != \#* ]] || continue
    n=$(( n + 1 ))
    none "a private word (line $n of the words in $words)" "$(git grep -nwiIE -e "$word" -- . | cut -c1-240 || true)"
  done < "$words"
  (( n > 0 )) || fail "$words has no word"
  ok "none of the $n private words"
else
  ok "the private words are not checked: $words is the maintainer's"
fi

# each rule finds what it is for
[[ -z "${ABOX_PUBLIC_TREE:-}" ]] || exit 0
TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-public-test.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
planted() { # planted FILE TEXT WORDS WANT
  rm -rf "$TMP/tree" && git init -q "$TMP/tree"
  mkdir -p "$TMP/tree/$(dirname "$1")"
  printf '%s\n' "$2" > "$TMP/tree/$1"
  git -C "$TMP/tree" add -f -- "$1"
  if [[ -n "$3" ]]; then mkdir -p "$TMP/tree/plans" && printf '%s\n' "$3" > "$TMP/tree/plans/private-words.txt"; fi
  local out
  if out=$(ABOX_PUBLIC_TREE="$TMP/tree" bash "$REPO/tests/public.test.sh" 2>&1); then fail "a planted fault passed: $1: $2"; fi
  grep -qF "$4" <<<"$out" || fail "the planted $1 failed for another reason: $out"
}
planted plans/a.md 'a plan' '' 'are tracked'
planted deploy/server.pem 'x' '' 'are tracked'
planted a.md 'see plans/0.1''_NAME/README.md' '' 'points to a plan'
planted a.go '// as decided (plan'' 5.1)' '' 'points to a plan'
planted a.ts 'const p = "/home/''gertrude/x";' '' 'a home folder'
planted a.md 'write to gertrude@''gmail.com' '' 'a personal mail address'
planted a.md 'on Gertrude'"'"'s box' 'gertrude' 'a private word'
planted big.txt "$(printf '%1100000s' x)" '' 'over 1 MB'
planted a/b.zip 'x' '' 'an archive, a binary'
planted web/app/dist/index.js 'x' '' 'an archive, a binary'
planted a.md 'mkdir -p /tmp''/abox' '' 'a fixed folder below /tmp'
planted a.go '// since 0.31''.7 it waits' '' 'before 0.44'
planted a.sh 'x=1  # as in 0.9''.2' '' 'before 0.44'
planted a.sh '# 0.9''.2: it waits' '' 'before 0.44'
planted a.md 'New in 0.43''.0.' '' 'before 0.44'
planted a.ts '/** (0.31''.0, E''7) The governor. */' '' 'before 0.44'
planted a.ts '/** The governor (E''7). */' '' 'a code of a plan'
planted a.md 'done in slice ''3' '' 'a code of a plan'
planted a.ts 'test("a slug in any case (0.24''.7)", f);' '' 'a string or test data'
planted a.json '{"name": "counts code points (0.9''.3 C''7)"}' '' 'a string or test data'
planted a.tsx '<p title="steps, recorded since 0.8''.3">' '' 'a string or test data'
ok "a planted fault of each rule fails"
# what the rules let pass
rm -rf "$TMP/tree" && git init -q "$TMP/tree"
cat > "$TMP/tree/a.md" <<'EOF'
Run `dir=$(mktemp -d /tmp/abox.XXXXXX)`, or use `$HOME/tmp/x`. It needs pgvector 0.8.1. `abox ext add --from URL@v0.1.0` adds yours. The update from 0.43.1 keeps the file.
EOF
printf 'const v = "0.31''.7"; // a version in code\n' > "$TMP/tree/a.ts"
git -C "$TMP/tree" add -- a.md a.ts
ABOX_PUBLIC_TREE="$TMP/tree" bash "$REPO/tests/public.test.sh" > "$TMP/out" 2>&1 || fail "a good text failed: $(cat "$TMP/out")"
ok "a new folder below /tmp, another program's version, the update from 0.43.1 and a version in code pass"
