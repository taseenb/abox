#!/usr/bin/env bash
# LLM-less mode, on a box with the release's default extensions (OpenCode and GitHub) and no model key: the daemon stays
# paused and doctor warns (never fails); a key plus `config sync` seals the model and adds no extension beyond those
# defaults (neither Docker nor Memory without --ext). The box with no extension at all is tests/bare.test.sh.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-llmless-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\n' > "$ROOT/gh-only.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

echo "== install without an LLM key"
if ! bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/gh-only.env") > "$ROOT/install.log" 2>&1; then
  tail -30 "$ROOT/install.log" >&2
  fail "LLM-less install failed"
fi
missing "$ROOT/etc/systemd/system/abox-hindsight.service"
missing "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
exists "$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred"
exists "$ROOT/etc/systemd/system/abox-opencode.service"
exists "$ROOT/etc/systemd/system/abox-agentd.service"
# systemd refuses to start a unit with a missing credential file, so the LLM line must be omitted in LLM-less mode.
if grep -q 'LoadCredentialEncrypted=provider_deepseek' "$ROOT/etc/systemd/system/abox-agentd.service" \
    || grep -q 'LoadCredentialEncrypted=provider_deepseek' "$ROOT/etc/systemd/system/abox-opencode.service"; then
  fail "LLM-less units still require a missing model credential"
fi
exists "$ROOT/etc/abox/STANDBY"
CLI="$ROOT/opt/abox/bin/abox"
out=$("$CLI" status)
grep -qF 'Agents      ● standby' <<<"$out" || fail "the box is not on standby"
ok "no key: no Memory, paused daemon, clear status"

echo "== doctor warns but does not fail"
out=$("$CLI" doctor)
grep -q '0 failure(s)' <<<"$out" || { echo "$out"; fail "doctor failed in LLM-less mode"; }
grep -q 'no key sealed. Run sudo abox provider login deepseek' <<<"$out" || fail "doctor did not name the provider to log in"
ok "LLM-less is a documented warning"

echo "== a key and an apply seal the model and add no extension beyond the defaults"
printf 'provider_deepseek=fake-llm-key-test\n' > "$ROOT/llm.env"
"$CLI" provider login deepseek --secret-file "$ROOT/llm.env" >/dev/null || fail "provider login failed"
"$CLI" config sync --yes >/dev/null || fail "config sync failed"
missing "$ROOT/etc/systemd/system/abox-hindsight.service"
grep -q 'LoadCredentialEncrypted=provider_deepseek' "$ROOT/etc/systemd/system/abox-agentd.service" \
  || fail "config sync did not add the model credential to the daemon unit"
grep -q 'LoadCredentialEncrypted=provider_deepseek' "$ROOT/etc/systemd/system/abox-opencode.service" \
  || fail "config sync did not add the model credential to the server unit"
daemon_restarts=$(grep -c 'systemctl.*restart abox-agentd.service' "$TEST_LOG" || true)
(( daemon_restarts >= 2 )) || fail "config sync did not restart the daemon after adding the key"
# the server starts on use: idle, its new unit (with the key) is the one its next start reads, and nothing starts it
if grep -qE 'systemctl (start|restart) abox-opencode\.service' "$TEST_LOG"; then
  fail "the install or config sync started the idle server, which starts on use"
fi
if grep -qE '^apt-get .*install .*docker' "$TEST_LOG"; then
  fail "a box with only the default extensions installed Docker"
fi
out=$("$CLI" doctor)
grep -q '0 failure(s)' <<<"$out" || { echo "$out"; fail "doctor failed on a box with only the default extensions"; }
ok "a key and config sync seal the model into the units; no extension beyond the defaults is added and the box is healthy"

echo "llm-less tests passed"
