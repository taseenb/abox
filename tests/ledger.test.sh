#!/usr/bin/env bash
# The ledger of passed checks (tests/lib/ledger.sh), the images of the two development containers, whose sums its keys
# hold, and the time limit of a step (tests/bounded.sh).
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

work=$(mktemp -d "${TMPDIR:-/tmp}/abox-ledger.XXXXXX")
trap 'rm -rf "$work"' EXIT
hist=$work/repo
mkdir -p "$hist"
(
  cd "$hist"
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.test GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.test GIT_CONFIG_GLOBAL=/dev/null
  git init -q -b main
  echo a > a; git add a; git -c commit.gpgsign=false commit -q -m one
  echo b > a; git add a; git -c commit.gpgsign=false commit -q -m two
)
head=$(git -C "$hist" rev-parse HEAD)

# a key holds the tree and the platform; a pass is found again, never under NO_CACHE=1
export LEDGER_FILE=$work/passed.tsv
# shellcheck source=tests/lib/ledger.sh
LEDGER_REPO=$hist . "$REPO/tests/lib/ledger.sh"
p=$(ledger_platform gate)
[[ "$(ledger_key go "$p" "$head")" != "$(ledger_key go "$p" "$head^")" ]] || fail "another tree kept go's key"
[[ "$(ledger_key go "$p" "$head")" != "$(ledger_key go "$(ledger_platform local)" "$head")" ]] || fail "the platform is not in the key"
ok "a key holds the tree and the platform"
key=$(ledger_key go "$p" "$head")
ledger_has "$key" && fail "an empty ledger has a pass"
ledger_add "$key" go "$p" "$head" 1
ledger_has "$key" || fail "a recorded pass is not found"
NO_CACHE=1 ledger_has "$key" && fail "NO_CACHE=1 found a pass"
ok "a recorded pass is found again, never under NO_CACHE=1"
[[ "$(ledger_clean_head)" == "$head" ]] || fail "the clean tree is not HEAD's"
echo c > "$hist/new"
ledger_clean_head >/dev/null && fail "a tree with a new file is clean"
ok "only a clean tree has a commit to record"

img=$(cd "$work" && bash -c 'set -euo pipefail; unset ABOX_GATE_IMAGE; LEDGER_REPO=$PWD . "$1"; echo "$LEDGER_GATE_IMAGE"' _ \
  "$REPO/tests/lib/ledger.sh") || fail "ledger.sh ended a set -e script where tmp/dev.env is missing (the gate container)"
[[ -n "$img" ]] || fail "no gate image without tmp/dev.env"
ok "ledger.sh is sourced under set -e and pipefail without tmp/dev.env"

# a step that ends at once: the caller's EXIT trap runs once, at the caller's own end, in a subshell's step too
for _ in $(seq 40); do
  : > "$work/ends"
  bash -c 'set -e; . "$1"; out=$2; trap "echo end >> \"$out\"" EXIT; bounded 9 one true; ( bounded 9 two true ); [[ ! -s "$out" ]]' _ \
    "$REPO/tests/bounded.sh" "$work/ends" || fail "a bounded step ran its caller's EXIT trap"
  [[ "$(cat "$work/ends")" == end ]] || fail "the caller's EXIT trap ran $(wc -l < "$work/ends") times"
done
rc=0; bounded_out=$(bash -c '. "$1"; bounded 1 slow sleep 30' _ "$REPO/tests/bounded.sh" 2>&1) || rc=$?
[[ "$rc ${bounded_out##*$'\n'}" == "124 TIMEOUT after 1s: slow" ]] || fail "a step past its limit: $rc $bounded_out"
ok "a bounded step keeps its caller's EXIT trap for the caller, and ends at its limit"

# a changed Dockerfile or base is another image
# shellcheck source=scripts/dev/image.sh
. "$REPO/scripts/dev/image.sh"
printf 'FROM a\n' > "$work/Dockerfile"; one=$(image_ref x "$work/Dockerfile") two=$(image_ref x "$work/Dockerfile" b)
printf 'FROM b\n' > "$work/Dockerfile"; three=$(image_ref x "$work/Dockerfile")
[[ "$one" =~ ^x:[0-9a-f]{12}$ && "$one" != "$two" && "$one" != "$three" ]] || fail "the image's tag does not follow its content: $one $two $three"
[[ "$img" == "$(unset ABOX_GATE_IMAGE; gate_image)" ]] || fail "the ledger names another image than the gate: $img"
ok "a changed Dockerfile is another image, for the gate and the ledger"

# what the images are built from is pinned
gate_file=$REPO/scripts/dev/linux-gate/Dockerfile priv_file=$REPO/scripts/dev/privileged/Dockerfile
bases=$(grep -nE '^(FROM|ARG [A-Z_]*(BASE|IMAGE)=)|tonistiigi|(^|[ =])(debian|ubuntu):[0-9a-z.]+@?' \
  "$gate_file" "$priv_file" "$REPO/scripts/dev/sudo-shapes.sh" "$REPO/scripts/hindsight-image/Dockerfile" \
  "$REPO/scripts/hindsight-image/README.md" \
  | grep -vE '@sha256:[0-9a-f]{64}|FROM \$|:[0-9]+:#') && fail "an image without its digest: $bases"
for f in "$gate_file" "$priv_file"; do
  grep -qE 'curl [^&]*\| *tar' "$f" && fail "$f unpacks a download that it did not check"
  sums=$(grep -E '^ARG GO_(VERSION=[0-9.]+|SHA256_(AMD64|ARM64)=[0-9a-f]{64})$' "$f" | sort)
  [[ "$(grep -c . <<<"$sums")" == 3 ]] || fail "$f does not pin Go and its two sums: $sums"
  [[ "$sums" == "${go_pins:=$sums}" ]] || fail "the two containers pin another Go: $sums"
done
[[ "$go_pins" == *"GO_VERSION=$(sed -n 's/^go //p' "$REPO/cli/go.mod")" ]] || fail "the containers' Go is not that of cli/go.mod"
ok "the development images: every base by its digest, every download by its sum"
