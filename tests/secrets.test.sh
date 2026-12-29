#!/usr/bin/env bash
# Secrets guard: no interactive script calls `systemd-creds decrypt`; xtrace is never enabled in a path that handles
# credentials; no committed file looks like a live token or private key.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

echo "== no script decrypts a sealed credential"
hits=$(grep -rn 'systemd-creds decrypt' install.sh uninstall.sh bin lib 2>/dev/null || true)
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "a script still calls systemd-creds decrypt"; }
printf '  ok - decryption happens only inside the unit start\n'

echo "== the Go CLI never decrypts, and only its machine layer runs systemd-creds"
go_src() { find cli -name '*.go' ! -name '*_test.go' ! -path '*/testdata/*' -print0 | xargs -0 grep -nE "$1" 2>/dev/null | grep -vE '^[^:]+:[0-9]+:[[:space:]]*//' || true; }
hits=$(go_src '"decrypt"')
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "the Go CLI names systemd-creds decrypt"; }
hits=$(go_src 'systemd-creds' | grep -v '^cli/internal/sys/' || true)
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "systemd-creds is run outside cli/internal/sys"; }
printf '  ok - no decrypt in the Go CLI; systemd-creds only in cli/internal/sys\n'

echo "== xtrace is never enabled around credentials"
hits=$(grep -rnE '^[[:space:]]*set (-x|-o xtrace)\b' install.sh uninstall.sh bin lib 2>/dev/null || true)
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "xtrace would trace a secret-bearing variable"; }
printf '  ok - no xtrace in the credential paths\n'

echo "== provisioned credentials use the namespaced sealed file names"
hits=$(grep -rnE 'LoadCredentialEncrypted=[a-z_]+:[^ ]*\.cred' systemd lib config extensions 2>/dev/null \
  | grep -vE 'abox-[a-z-]+\.cred' || true)
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "an un-namespaced sealed credential is referenced"; }
printf '  ok - every unit loads an abox-*.cred file\n'

echo "== no obvious secret material in tracked fixtures"
# A test makes its invented keys when it runs (runner/test/invented.ts), so any provider key, GitHub token or PEM private
# key in the tree is a find.
if git grep -nE '(sk-[A-Za-z0-9]{20,}|gh[ps]_[A-Za-z0-9]{30,}|ghs_[0-9]+_[A-Za-z0-9_-]{20,}\.|BEGIN ((RSA|OPENSSH|EC) )?PRIVATE KEY)' \
    -- . 2>/dev/null; then
  fail "a real-looking secret is committed"
fi
printf '  ok - no private keys or live-looking provider tokens\n'

echo "secrets guard passed"
