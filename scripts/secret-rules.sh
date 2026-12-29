#!/usr/bin/env bash
# scripts/secret-rules.sh [--from DIR]: regenerate the secret scan's rules from Titus at the version below (Praetorian's
# rules, Apache-2.0, derived from Nosey Parker and Kingfisher), with abox's own shapes first.
#
#   scripts/secret-rules.sh                  # clone Titus at the version into tmp/secret-rules/titus
#   scripts/secret-rules.sh --from DIR       # a checkout of Titus already at the version
#
# It writes the Go and runner rules (with Titus's LICENSE and NOTICE) and vectors, then runs both engines' tests; a rule
# is kept only when Go and the runner answer its examples alike. Needs git, Go, and runner/node_modules.
set -euo pipefail

TITUS_VERSION=v1.3.0
REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work="$REPO/tmp/secret-rules"
from=""
while (( $# > 0 )); do
  case "$1" in
    --from) from=${2:?--from needs a directory}; shift ;;
    *) echo "usage: scripts/secret-rules.sh [--from DIR]" >&2; exit 2 ;;
  esac
  shift
done
mkdir -p "$work"
if [[ -z "$from" ]]; then
  rm -rf "$work/titus"
  git clone -q --depth 1 --branch "$TITUS_VERSION" https://github.com/praetorian-inc/titus.git "$work/titus"
  from="$work/titus"
fi
from=$(cd "$from" && pwd)
commit=$(git -C "$from" rev-parse HEAD)
[[ "$(git -C "$from" describe --tags --exact-match 2>/dev/null)" == "$TITUS_VERSION" ]] \
  || { echo "secret-rules: $from is not at $TITUS_VERSION" >&2; exit 1; }
[[ -x "$REPO/runner/node_modules/.bin/tsx" ]] || { echo "secret-rules: run npm ci in runner/ first" >&2; exit 1; }

echo "== Titus $TITUS_VERSION ($commit): the rules as JSON"
(cd "$REPO/scripts/secret-rules/yaml2json" && go run . "$from/pkg/rule/rules") > "$work/titus.json"
for dest in cli/internal/secret/rules runner/src/secret-rules; do
  cp "$from/LICENSE" "$REPO/$dest.LICENSE"
  cp "$from/NOTICE" "$REPO/$dest.NOTICE"
done

echo "== the generator"
ABOX_SECRET_RULES_FROM="$work/titus.json" ABOX_SECRET_RULES_VERSION="$TITUS_VERSION" ABOX_SECRET_RULES_COMMIT="$commit" \
  go -C "$REPO/cli" test ./internal/secret/ -run '^TestGenerateTheRules$' -count=1 -v | grep -vE '^(=== RUN|--- PASS|PASS$)'

echo "== both engines on the result"
go -C "$REPO/cli" test ./internal/secret/ -count=1
(cd "$REPO/runner" && npx tsx --test --test-force-exit --test-timeout=120000 --import ./test/isolate-host.ts \
  test/secret-vectors.test.ts)
