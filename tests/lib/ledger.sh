# shellcheck shell=bash
# The test ledger (DEVELOPMENT.md, Tests): a passed check is one line of tmp/ledger/passed.tsv,
# KEY ITEM PLATFORM SHA DATE SECS (tab-separated), and a check whose key has a line is not run again (NO_CACHE=1 runs
# it). The key: sha256 of the item, the platform and the commit's top-level tree entries. Sourced by tests/fast.sh.
#
#   ledger_platform local|gate         local: this machine's OS, CPU, Go and Node; gate: the gate container's image
#   ledger_key ITEM PLATFORM SHA       the key (fails when SHA has no tree)
#   ledger_has KEY                     exit 0 when KEY passed (always 1 under NO_CACHE=1)
#   ledger_add KEY ITEM PLATFORM SHA SECS
#   ledger_clean_head                  HEAD's sha when the tree is clean (no change, no untracked file); else fails

# the repository (LEDGER_REPO, else this file's): kept under its own name, as `LEDGER_REPO=… . ledger.sh` lasts only
# while the file is read
_ledger_repo=${LEDGER_REPO:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}
LEDGER_FILE=${LEDGER_FILE:-$_ledger_repo/tmp/ledger/passed.tsv}
# the gate container's image: gate_image's, or tmp/dev.env's ABOX_GATE_IMAGE
# (no tmp/dev.env, as in the gate container: the default; a sourcing script may run under set -e and pipefail)
LEDGER_GATE_IMAGE=${ABOX_GATE_IMAGE:-}
if [[ -z "$LEDGER_GATE_IMAGE" && -f "$_ledger_repo/tmp/dev.env" ]]; then
  LEDGER_GATE_IMAGE=$(sed -n 's/^ABOX_GATE_IMAGE=//p' "$_ledger_repo/tmp/dev.env" | tail -1) || LEDGER_GATE_IMAGE=""
fi
# shellcheck source=scripts/dev/image.sh
. "$(dirname "${BASH_SOURCE[0]}")/../../scripts/dev/image.sh"
LEDGER_GATE_IMAGE=${LEDGER_GATE_IMAGE:-$(gate_image)}

_ledger_sum() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi | cut -d' ' -f1
}

ledger_platform() {
  case ${1:-local} in
    gate) printf 'gate %s' "$LEDGER_GATE_IMAGE" ;;
    *) printf '%s %s go:%s node:%s' "$(uname -s)" "$(uname -m)" \
      "$(go env GOVERSION 2>/dev/null || echo none)" "$(node --version 2>/dev/null || echo none)" ;;
  esac
}

ledger_key() {
  local item=$1 platform=$2 sha=$3 tree
  tree=$(git -C "$_ledger_repo" ls-tree --full-tree "$sha" 2>/dev/null) && [[ -n "$tree" ]] || return 1
  printf '%s\n%s\n%s\n' "$item" "$platform" "$tree" | _ledger_sum
}

ledger_has() {
  [[ "${NO_CACHE:-0}" != 1 && -n "$1" && -f "$LEDGER_FILE" ]] && grep -q "^$1"$'\t' "$LEDGER_FILE"
}

ledger_add() {
  local key=$1 item=$2 platform=$3 sha=$4 secs=$5
  [[ -n "$key" ]] || return 0
  mkdir -p "$(dirname "$LEDGER_FILE")"
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$key" "$item" "$platform" "$sha" "$(date -u +%FT%TZ)" "$secs" >> "$LEDGER_FILE"
}

ledger_clean_head() {
  [[ -z "$(git -C "$_ledger_repo" status --porcelain 2>/dev/null)" ]] || return 1
  git -C "$_ledger_repo" rev-parse HEAD
}
