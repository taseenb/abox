#!/usr/bin/env bash
# abox web: the unit and its install, the one-time login link and grant file (the contract with runner/src/web/auth.ts),
# status, enable/disable, --json and exit codes, the doctor's web checks.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-web-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/secrets.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

if ! bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/secrets.env") > "$ROOT/install.log" 2>&1; then
  tail -40 "$ROOT/install.log" >&2
  fail "install failed"
fi
CLI="$ROOT/opt/abox/bin/abox"
ETC="$ROOT/etc/abox"
UNIT="$ROOT/etc/systemd/system/abox-web.service"
STATE="$ROOT/home/abox/.local/state/abox"
PORT=49381

echo "== the install"
exists "$UNIT"
grep -q '__ABOX_' "$UNIT" && fail "the rendered web unit still has a placeholder"
grep -qx "Environment=ABOX_WEB_PORT=$PORT" "$UNIT" || fail "the unit does not carry the web port"
grep -qx "User=abox-web" "$UNIT" || fail "the web unit does not run as the web account"
grep -qx "Group=abox-web" "$UNIT" || fail "the web unit's group is not the web account's"
grep -qx "SupplementaryGroups=abox" "$UNIT" || fail "the web unit does not give the service account's group"
grep -qx "StateDirectory=abox-web" "$UNIT" || fail "the web unit has no state directory"
grep -qx "Environment=ABOX_WEB_INDEX_DIR=/var/lib/abox-web" "$UNIT" || fail "the index is not in the state directory"
grep -q '^ReadWritePaths=' "$UNIT" && fail "the web unit writes in agentd's home"
grep -q '^abox-web:x:[0-9]*:[0-9]*:abox-web-account:/nonexistent:/usr/sbin/nologin$' "$ROOT/etc/passwd" || fail "no web account"
grep -q '^abox-web:' "$ROOT/etc/group" || fail "the web account has no group of its own"
grep -q '^abox:.*abox-web' "$ROOT/etc/group" && fail "the web account is in the service account's group in /etc/group"
jq -e '.web_account.name == "abox-web" and .web_account.marker == "abox-web-account"' "$ETC/instance.json" >/dev/null \
  || fail "the manifest does not record the web account"
grep -qx "Environment=ABOX_WEB_GRANTS=$ETC/web/grants" "$UNIT" || fail "the unit does not read the grants directory"
jq -e '.units | index("abox-web.service")' "$ETC/instance.json" >/dev/null || fail "the manifest does not record the web unit"
jq -e '.web.enabled == true' "$ETC/instance.json" >/dev/null || fail "the web UI is not on by default"
exists "$ROOT/opt/abox/bin/web-wrapper"
[[ -x "$ROOT/opt/abox/bin/web-wrapper" ]] || fail "the wrapper is not executable"
exists "$ROOT/opt/abox/web/index.html"
exists "$STATE/trails"
exists "$STATE/web"
[[ "$(stat -c '%a' "$STATE")" == 750 && "$(stat -c '%a' "$STATE/trails")" == 750 ]] || fail "agentd's state and trails directories are not 0750"
[[ "$(stat -c '%a' "$STATE/web")" == 700 && "$(stat -c '%a' "$STATE/logs")" == 700 ]] || fail "the old web and the logs directories are not 0700"
exists "$ETC/web/grants"
[[ "$(stat -c '%a' "$ETC/web/grants")" == 750 ]] || fail "the grants directory is not 0750"
[[ "$(stat -c '%a' "$ROOT/opt/abox/web")" == 755 ]] || fail "the installed UI directory is not 0755"
[[ -z "$(find "$ROOT/opt/abox/web" -perm /022)" ]] || fail "something in the installed UI is writable by group or others"
missing "$ROOT/opt/abox/runner/dev"
grep -q 'systemctl enable abox-web.service' "$TEST_LOG" || fail "the web unit was not enabled"
grep -q 'systemctl restart abox-web.service' "$TEST_LOG" || fail "the web unit was not started"
agentd_start=$(grep -n 'systemctl.*restart abox-agentd.service' "$TEST_LOG" | head -n 1 | cut -d: -f1)
web_start=$(grep -n 'systemctl.*restart abox-web.service' "$TEST_LOG" | head -n 1 | cut -d: -f1)
(( agentd_start < web_start )) || fail "the web UI must start after the daemon"
out=$("$CLI" status -v)
grep -q 'abox-web.service' <<<"$out" || fail "status does not show the web unit"
out=$("$CLI" --help)
grep -q '^  web ' <<<"$out" || fail "abox --help does not list web"
ok "unit, wrapper, UI, state and grants directories, manifest and start order"

echo "== a login link"
json=$("$CLI" web --json 2>"$ROOT/web.err")
[[ "$(wc -l <<<"$json")" == 1 ]] || fail "--json printed more than one line"
jq -e 'keys == ["expires_at","tunnel","url"]' <<<"$json" >/dev/null || fail "--json does not hold exactly tunnel, url and expires_at: $json"
url=$(jq -r .url <<<"$json")
[[ "$url" =~ ^http://127\.0\.0\.1:$PORT/\#grant=([A-Za-z0-9_-]{43})$ ]] || fail "unexpected link: $url"
token=${BASH_REMATCH[1]}
jq -r .tunnel <<<"$json" | grep -qE "^ssh -N -L $PORT:127\.0\.0\.1:$PORT [^ @]+@[^ ]+$" || fail "unexpected tunnel command: $(jq -r .tunnel <<<"$json")"
hash=$(printf '%s' "$token" | sha256sum | awk '{print $1}')
grant="$ETC/web/grants/$hash"
exists "$grant"
[[ "$(stat -c '%a' "$grant")" == 640 ]] || fail "the grant file is not 0640"
jq -e --argjson now "$(date +%s)" '(.exp | type) == "number" and (.exp == (.exp | floor)) and .exp >= ($now + 290) and .exp <= ($now + 305)
  and (.at | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$")) and (.by | type) == "string" and (keys == ["at","by","exp"])' "$grant" >/dev/null \
  || fail "the grant file is not {exp (now + 300), at, by}: $(cat "$grant")"
jq -e --arg e "$(jq -r .expires_at <<<"$json")" '.exp == ($e | fromdateiso8601)' "$grant" >/dev/null || fail "expires_at does not match the grant"
if grep -rqF -e "$token" "$ROOT" --exclude=test.log --exclude=web.err --exclude=install.log 2>/dev/null; then
  fail "the token is stored in clear somewhere"
fi
ok "one JSON object, the link, the tunnel and a grant file named by the hash of the token"

echo "== the token is never an argument of another process"
# the Go binary mints the link; a spy logs every program's arguments and environment: the token is in none of them.
mkdir -p "$ROOT/spy"
: > "$ROOT/spy.log"
for tool in systemctl abox-test-http curl hostname id getent jq; do
  real=$(PATH="$STUBS:$PATH" command -v "$tool") || continue
  printf '#!/bin/sh\n{ printf "%%s %%s\\n" "%s" "$*"; env; } >> "%s/spy.log"\nexec "%s" "$@"\n' "$tool" "$ROOT" "$real" > "$ROOT/spy/$tool"
  chmod +x "$ROOT/spy/$tool"
done
spied=$(PATH="$ROOT/spy:$PATH" "$CLI" web --json 2>/dev/null)
spied_token=$(jq -r '.url | split("#grant=")[1]' <<<"$spied")
[[ "${#spied_token}" == 43 ]] || fail "no token in the JSON: $spied"
grep -q '^systemctl ' "$ROOT/spy.log" || fail "the spy saw nothing: the check proves nothing"
if grep -qF -e "$spied_token" "$ROOT/spy.log"; then fail "the login token reached the arguments or the environment of a program"; fi
if grep -qF -e "$spied_token" "$TEST_LOG"; then fail "the login token is in a stub's log"; fi
ok "no program the link's minting runs sees the token"

echo "== the grant is the one the server accepts, once"
if [[ -x "$REPO/runner/node_modules/.bin/tsx" ]] && command -v node >/dev/null 2>&1 \
    && [[ -n "$("$REPO/runner/node_modules/.bin/tsx" --version 2>/dev/null)" ]]; then
  cat > "$ROOT/login.ts" <<TS
import { Auth } from "$REPO/runner/src/web/auth.ts";
import { OwnDir } from "$REPO/runner/src/observe/own.ts";
const auth = new Auth({ grantsDir: process.argv[2] as string, own: new OwnDir(process.argv[3] as string) });
const first = auth.login(process.argv[4]);
const second = auth.login(process.argv[4]);
console.log(JSON.stringify({ first: first.ok, second: second.ok }));
TS
  result=$(cd "$REPO/runner" && ./node_modules/.bin/tsx "$ROOT/login.ts" "$ETC/web/grants" "$ROOT/own" "$token")
  [[ "$result" == '{"first":true,"second":false}' ]] || fail "the server did not take the grant minted by the binary once: $result"
  ok "Auth.login accepts the minted grant once and refuses it the second time"
else
  printf '  skip - no node/tsx here: the server half of the grant contract is proven on the VM\n'
fi

echo "== old grants go, and the human output has the link"
printf '{"exp":%s,"at":"2020-01-01T00:00:00Z","by":"x"}\n' "$(( $(date +%s) - 10 ))" > "$ETC/web/grants/$(printf '%064d' 1)"
printf 'junk' > "$ETC/web/grants/not-a-grant"
out=$("$CLI" web 2>/dev/null)
grep -qE 'ssh -N -L 49390:127\.0\.0\.1:49381 ' <<<"$out" || fail "the human output lacks the tunnel"
grep -qE 'http://127\.0\.0\.1:49390/#grant=[A-Za-z0-9_-]{43}' <<<"$out" || fail "the human output lacks the link"
missing "$ETC/web/grants/$(printf '%064d' 1)"
missing "$ETC/web/grants/not-a-grant"
[[ "$(find "$ETC/web/grants" -type f | wc -l)" == 3 ]] || fail "expected the two earlier live grants and the new one: $(ls "$ETC/web/grants")"
ok "expired grants and strangers are removed; a second link is a second grant"

echo "== status works for anyone and says the same in JSON"
out=$("$CLI" web status)
grep -q 'abox-web.service' <<<"$out" || fail "status lacks the unit"
grep -q 'Choice:     on' <<<"$out" || fail "status lacks the choice"
json=$("$CLI" web status --json)
jq -e '(keys == ["active","enabled","enabled_choice","installed","listening","port","version"]) and .installed == true and .enabled_choice == true and .port == 49381' <<<"$json" >/dev/null \
  || fail "unexpected status JSON: $json"
ok "status and status --json"

echo "== the machine contract: exit 2 for a usage error, nothing on stdout, --json is one object"
for args in "frobnicate" "--bogus" "status --bogus" "enable --bogus"; do
  set +e
  # shellcheck disable=SC2086
  out=$("$CLI" web $args 2>"$ROOT/usage.err")
  code=$?
  set -e
  [[ "$code" == 2 ]] || fail "abox web $args exited $code, not 2"
  [[ -z "$out" ]] || fail "abox web $args printed on stdout: $out"
  grep -q 'usage:' "$ROOT/usage.err" || fail "abox web $args did not say how to use it"
done
ok "usage errors exit 2 and speak on stderr"

echo "== disable and enable"
json=$("$CLI" web disable --json)
[[ "$json" == '{"ok":true,"enabled":false}' ]] || fail "unexpected disable JSON: $json"
jq -e '.web.enabled == false' "$ETC/instance.json" >/dev/null || fail "the choice was not recorded"
grep -q 'systemctl disable --now abox-web.socket abox-web.service' "$TEST_LOG" || fail "the unit and its socket were not stopped and disabled"
set +e
"$CLI" web >/dev/null 2>"$ROOT/off.err"
code=$?
set -e
[[ "$code" == 1 ]] || fail "abox web while off exited $code, not 1"
grep -q 'turned off' "$ROOT/off.err" || fail "abox web while off did not say why"
out=$("$CLI" web status)
grep -q 'Choice:     off' <<<"$out" || fail "status does not show the web UI is off"
json=$("$CLI" web enable --json)
[[ "$json" == '{"ok":true,"enabled":true}' ]] || fail "unexpected enable JSON: $json"
jq -e '.web.enabled == true' "$ETC/instance.json" >/dev/null || fail "the choice was not recorded"
"$CLI" web --json >/dev/null || fail "no link after enable"
ok "off stays off and says so; on again gives links"

echo "== doctor: the web checks"
check_web_with() {
  local ss_out=$1 curl_body=$2 stubs
  stubs=$(mktemp -d "$ROOT/stubs.XXXXXX")
  printf '%s\n' "$ss_out" | python3 -I "$REPO/tests/write-sockets.py" "$ROOT"
  printf '#!/bin/sh\nif [ -n "$CURL_BODY" ]; then printf "200\\n%%s" "$CURL_BODY"; exit 0; fi\nexit 7\n' > "$stubs/abox-test-http"
  chmod +x "$stubs/abox-test-http"
  # the whole doctor runs, so other checks may fail under the fake sockets: its status is not this check's
  { CURL_BODY="$curl_body" ABOX_TEST_WEB_LIVE=1 PATH="$stubs:$PATH" "$CLI" doctor --json 2>/dev/null || true; } \
    | jq -r '[.checks[] | select(.name | startswith("web"))]
             | (.[] | "  [\(.status)] \(.name) — \(.detail)"),
               "FAILS=\([.[] | select(.status == "fail")] | length) WARNS=\([.[] | select(.status == "warn")] | length)"'
  rm -f "$ROOT/proc/net/tcp" "$ROOT/proc/net/tcp6" # nothing listens again
}
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*" '{"ok":true,"version":"0.4.0"}')
grep -q 'FAILS=0' <<<"$out" || { echo "$out"; fail "a healthy loopback listener failed the check"; }
out=$(check_web_with "LISTEN 0 511 0.0.0.0:$PORT 0.0.0.0:*" '{"ok":true}')
grep -q 'FAILS=[1-9]' <<<"$out" && grep -q 'web bind' <<<"$out" || { echo "$out"; fail "a listener on 0.0.0.0 did not fail the check"; }
out=$(check_web_with "LISTEN 0 511 [::]:$PORT [::]:*" '{"ok":true}')
grep -q 'FAILS=[1-9]' <<<"$out" || { echo "$out"; fail "a listener on :: did not fail the check"; }
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*
LISTEN 0 511 192.168.1.5:$PORT 0.0.0.0:*" '{"ok":true}')
grep -q 'FAILS=[1-9]' <<<"$out" || { echo "$out"; fail "a second listener on a LAN address did not fail the check"; }
out=$(check_web_with "" '{"ok":true}')
grep -q 'nothing is listening' <<<"$out" || { echo "$out"; fail "no listener was not reported"; }
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*" "")
grep -q 'does not answer' <<<"$out" || { echo "$out"; fail "a silent /healthz was not reported"; }
ok "loopback only is the rule: 0.0.0.0, ::, a second address, no listener and a silent server fail"

echo "== doctor: the unit file and the grants directory"
cp "$UNIT" "$UNIT.bak"
printf 'LoadCredentialEncrypted=github_token:/x\n' >> "$UNIT"
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*" '{"ok":true}')
grep -q 'loads a credential' <<<"$out" || { echo "$out"; fail "a credential in the web unit was not reported"; }
cp "$UNIT.bak" "$UNIT"
grep -vx 'IPAddressDeny=any' "$UNIT.bak" > "$UNIT"
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*" '{"ok":true}')
grep -q 'IPAddressDeny' <<<"$out" || { echo "$out"; fail "a lost IPAddressDeny was not reported"; }
cp "$UNIT.bak" "$UNIT"
chmod 0770 "$ETC/web/grants"
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*" '{"ok":true}')
grep -q 'must not be writable' <<<"$out" || { echo "$out"; fail "a writable grants directory was not reported"; }
chmod 0750 "$ETC/web/grants"
mv "$ROOT/opt/abox/web/index.html" "$ROOT/index.html.away"
out=$(check_web_with "LISTEN 0 511 127.0.0.1:$PORT 0.0.0.0:*" '{"ok":true}')
grep -q 'web UI files' <<<"$out" && grep -q 'FAILS=[1-9]' <<<"$out" || { echo "$out"; fail "a missing index.html was not reported"; }
mv "$ROOT/index.html.away" "$ROOT/opt/abox/web/index.html"
"$CLI" web disable >/dev/null
out=$(check_web_with "" "")
grep -q 'turned off' <<<"$out" && grep -q 'FAILS=0' <<<"$out" || { echo "$out"; fail "a web UI turned off on purpose must be a warning, not a failure"; }
"$CLI" web enable >/dev/null
ok "a credential, a lost network fence and an open grants directory fail; off on purpose is only a warning"

echo "== the whole doctor still passes"
"$CLI" doctor >"$ROOT/doctor.out" 2>&1 || { tail -30 "$ROOT/doctor.out"; fail "doctor failed on a fresh install"; }
grep -q 'web UI' "$ROOT/doctor.out" || fail "doctor did not mention the web UI"
ok "doctor is clean with the web UI installed"

echo "web test passed"
