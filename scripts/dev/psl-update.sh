#!/usr/bin/env bash
# psl-update.sh: refresh the embedded Public Suffix List (cli/internal/box/public_suffix_list.dat) from its one source.
#
#   bash scripts/dev/psl-update.sh
#
# By hand, before a release (it needs the network). The list is MPL-2.0 and kept whole, header and both sections. The box
# tests run after the download: a list they refuse is not kept.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
dest="$repo/cli/internal/box/public_suffix_list.dat"
url=https://publicsuffix.org/list/public_suffix_list.dat
new=$(mktemp)
old=$(mktemp)
trap 'rm -f "$new" "$old"' EXIT

curl -fsSL --max-time 60 "$url" -o "$new"
for want in '// ===BEGIN ICANN DOMAINS===' '// ===BEGIN PRIVATE DOMAINS===' '// VERSION: ' 'Mozilla Public'; do
  grep -qF -- "$want" "$new" || { echo "psl-update: the download has no '$want'; nothing was changed" >&2; exit 1; }
done
cp "$dest" "$old"
cp "$new" "$dest"
if ! (cd "$repo/cli" && go test -count=1 ./internal/box/ >/dev/null); then
  cp "$old" "$dest"
  echo "psl-update: the box tests fail with the new list (cd cli && go test ./internal/box/); the old one is back" >&2
  exit 1
fi
rules=$(grep -cv '^\(//\|$\)' "$dest" || true)
echo "psl-update: $(grep -m1 '// VERSION: ' "$dest" | sed 's,^// ,,'), $rules rules, $(wc -c < "$dest" | tr -d ' ') bytes"
git -C "$repo" diff --stat -- "$dest"
