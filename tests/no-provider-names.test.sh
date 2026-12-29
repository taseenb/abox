#!/usr/bin/env bash
# abox names no model provider in its code: providers, their variables and endpoints come from OpenCode's catalog and
# the admin's configuration. Fails if `deepseek` (any case) or `DEEPSEEK_API_KEY` appears in what abox ships and runs,
# except in a catalog package id line, the generated secret-scan rules, the OpenCode extension's generated key table
# (extensions/opencode/src/generated-keys.ts: the pinned binary's own variables, written by scripts/dev/opencode-keys.mjs)
# and Hindsight's own provider ids (extensions/hindsight/compose.ts: matched against the configured provider, never
# chosen by abox). Docs and tests may: an extension's own tests (extensions/ID/test/, the author's tooling, which never
# ships) too.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

scan() {
  grep -rIin --exclude-dir=node_modules --exclude-dir=testdata --exclude='*_test.go' -e 'deepseek' -- "$@" 2>/dev/null \
    | grep -v '@opencode/ai/providers/' \
    | grep -v -E '^(cli/internal/secret/rules\.json|runner/src/secret-rules\.json|extensions/opencode/src/generated-keys\.ts):' \
    | grep -v -E '^extensions/hindsight/compose\.ts:[0-9]+:export const openAICompatible = \[' \
    | grep -v -E '^extensions/[^/]+/test/' \
    || true
}

echo "== no provider is named in bin, lib, cli, runner/src, config, extensions, systemd or the installers"
hits=$(scan bin lib cli runner/src config extensions systemd install.sh uninstall.sh)
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "abox code names a provider (see the exceptions in this test's header)"; }
ok "no 'deepseek' outside the catalog package ids"

echo "== the check can fail"
TMP=$(mktemp -d /tmp/abox-noprovider-test.XXXXXX)
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/lib"
printf 'export DEEPSEEK_API_KEY=x\n' > "$TMP/lib/a.sh"
printf '# the deepseek provider\n' > "$TMP/lib/b.sh"
printf 'case $p in @opencode/ai/providers/deepseek) ;; esac\n' > "$TMP/lib/c.sh"
mkdir -p "$TMP/cli/x/testdata"
printf 'const p = "deepseek"\n' > "$TMP/cli/x/a.go"
printf 'const p = "deepseek"\n' > "$TMP/cli/x/a_test.go"
printf 'deepseek\n' > "$TMP/cli/x/testdata/g.txt"
( cd "$TMP"; scan lib | grep -q 'lib/a.sh' ) || fail "an exported DEEPSEEK_API_KEY was not reported"
( cd "$TMP"; scan lib | grep -q 'lib/b.sh' ) || fail "a comment naming the provider was not reported"
( cd "$TMP"; scan lib | grep -q 'lib/c.sh' ) && fail "a catalog package id must not be reported"
( cd "$TMP"; scan cli | grep -q 'cli/x/a.go' ) || fail "a provider named in the Go code was not reported"
( cd "$TMP"; scan cli | grep -q '_test.go\|testdata' ) && fail "the Go tests and goldens must not be reported"
mkdir -p "$TMP/cli/internal/secret" "$TMP/runner/src"
printf '{"id":"kingfisher.deepseek.1"}\n' > "$TMP/cli/internal/secret/rules.json"
printf '{"id":"kingfisher.deepseek.1"}\n' > "$TMP/runner/src/secret-rules.json"
printf '{"id":"kingfisher.deepseek.1"}\n' > "$TMP/cli/internal/secret/other.json"
printf '{"id":"kingfisher.deepseek.1"}\n' > "$TMP/runner/src/rules.json"
( cd "$TMP"; scan cli runner/src | grep -q 'secret/rules.json\|src/secret-rules.json' ) && fail "the generated secret rules must not be reported"
( cd "$TMP"; scan cli | grep -q 'secret/other.json' ) || fail "a mention beside the generated rules was not reported"
( cd "$TMP"; scan runner/src | grep -q 'src/rules.json' ) || fail "a mention in another runner file was not reported"
mkdir -p "$TMP/extensions/opencode/src"
printf '  "DEEPSEEK_API_KEY",\n' > "$TMP/extensions/opencode/src/generated-keys.ts"
printf 'const k = "DEEPSEEK_API_KEY";\n' > "$TMP/extensions/opencode/src/keys.ts"
( cd "$TMP"; scan extensions | grep -q 'generated-keys.ts' ) && fail "OpenCode's generated key table must not be reported"
( cd "$TMP"; scan extensions | grep -q 'opencode/src/keys.ts' ) || fail "another OpenCode file naming a provider was not reported"
mkdir -p "$TMP/extensions/hindsight"
printf 'export const openAICompatible = ["deepseek"];\n// deepseek\n' > "$TMP/extensions/hindsight/compose.ts"
( cd "$TMP"; scan extensions | grep -q 'compose.ts:1:' ) && fail "Hindsight's provider-id list must not be reported"
( cd "$TMP"; scan extensions | grep -q 'compose.ts:2:' ) || fail "another line of compose.ts naming a provider was not reported"
mkdir -p "$TMP/extensions/opencode/test" "$TMP/extensions/opencode/src/test"
printf 'const model = "deepseek/chat";\n' > "$TMP/extensions/opencode/test/a.test.ts"
printf 'const model = "deepseek/chat";\n' > "$TMP/extensions/opencode/src/test/a.ts"
( cd "$TMP"; scan extensions | grep -q 'opencode/test/a.test.ts' ) && fail "an extension's own test must not be reported"
( cd "$TMP"; scan extensions | grep -q 'opencode/src/test/a.ts' ) || fail "a test/ folder inside an extension's src was not reported"
ok "an env name and a mention are reported; a catalog package id, the generated secret rules, OpenCode's generated key table, Hindsight's id list and an extension's own tests are not"

echo "no-provider-names guard passed"
