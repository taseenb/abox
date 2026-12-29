#!/usr/bin/env bash
# abox doctor and status on a staged tree: each check's lines, --fix, the live server probe, budgets, cutover, tokens.
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=hooks.sh
. "$REPO/tests/hooks.sh"
abox_test_hooks "$REPO" || exit 1
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-doctor-test.XXXXXX)
export ABOX_ROOT="$ROOT"
export ABOX_TEST=1
export ABOX_TEST_PATH="$STUBS"
export TEST_LOG="$ROOT/test.log"
# no OpenCode binary under the test's root: the model catalog gives no answer, so a model with no cost in the config has
# no price here as on a developer's machine (on a box, the default would be the box's own /opt/abox/opencode, which prices it)
export OPENCODE_BIN_PATH="$ROOT/no-opencode/bin/opencode"
export PATH="$STUBS:$PATH"
trap 'rm -rf "$ROOT"' EXIT
# shellcheck source=lib/github-server.sh
. "$REPO/tests/lib/github-server.sh"

ABOX_HOME="$ROOT/home/abox"
ABOX_TREE="$ROOT/opt/abox"
CONF="$ROOT/etc/abox/config.json"
UNITS="$ROOT/etc/systemd/system"
SD="$ROOT/var/lib/abox-test-systemd"
NODE_DIR="$ABOX_TREE/node/v26.15.1"
mkdir -p "$ROOT/etc/credstore.encrypted" \
  "$ROOT/etc/abox" "$ABOX_HOME/.config/opencode" "$NODE_DIR/bin" "$ABOX_TREE/node/current/bin" \
  "$ABOX_HOME/workspace/o__r/.git"
jq --argjson o "$ABOX_SEED_CONFIG" '.providers = $o.providers | .extensions.opencode.models = {default: $o.model, small: $o.small_model}' "$REPO/config/config.json" > "$CONF"
for c in github-token provider-deepseek opencode-server-password; do
  printf "sealed-by-the-test-stub\n" > "$ROOT/etc/credstore.encrypted/abox-$c.cred"
done
ln -s "$(command -v node)" "$ABOX_TREE/node/current/bin/node"
ln -s "$(command -v node)" "$NODE_DIR/bin/node"
printf '#!/bin/sh\nmkdir -p node_modules/.bin\nprintf "#!/bin/sh\\nexit 0\\n" > node_modules/.bin/tsx\nchmod 0755 node_modules/.bin/tsx\n' \
  > "$NODE_DIR/bin/npm"
chmod 0755 "$NODE_DIR/bin/npm"

for step in runtime config agentd web; do bash "$REPO/tests/step.sh" "$step" >/dev/null; done
"$ABOX_TEST_HOOKS" internal apply render-unit "$REPO/systemd/abox-firewall.service" > "$UNITS/abox-firewall.service"
# the harness: the opencode extension's unit (its add renders it from the manifest; here, its lines the doctor reads)
{
  printf '# Written by abox from extension opencode'"'"'s manifest (services.opencode): edit the manifest.\n[Service]\n'
  for kv in OPENCODE_DISABLE_PROJECT_CONFIG=1 OPENCODE_DISABLE_AUTOUPDATE=1 NO_COLOR=1 DO_NOT_TRACK=1 DISABLE_TELEMETRY=1 \
    DISABLE_ERROR_REPORTING=1 OTEL_SDK_DISABLED=true; do printf 'Environment="%s"\n' "$kv"; done
  printf '\n[Install]\nWantedBy=multi-user.target\n'
} > "$UNITS/abox-opencode.service"
cp "$CONF" "$ROOT/config.base"
# a copy outside the tree: the binary case replaces the tree's
CLI="$ROOT/abox-cli"
cp -p "$ABOX_TREE/bin/abox" "$CLI"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# has LABEL TEXT PATTERN...: TEXT holds each +FIXED and ~ERE, and no -FIXED or !ERE
has() {
  local label=$1 text=$2 p; shift 2
  for p in "$@"; do
    case $p in
      +*) grep -qF -- "${p:1}" <<<"$text" ;;
      -*) ! grep -qF -- "${p:1}" <<<"$text" ;;
      '~'*) grep -qE -- "${p:1}" <<<"$text" ;;
      '!'*) ! grep -qE -- "${p:1}" <<<"$text" ;;
    esac || { printf '%s\n' "$text"; fail "$label: $p"; }
  done
}
# doc ok|fail|any LABEL PATTERN...: doctor exits so and its output ($out) matches
doc() {
  local want=$1 label=$2 rc=0; shift 2
  out=$("$CLI" doctor 2>&1) || rc=$?
  case $want in ok) [[ $rc == 0 ]] ;; fail) [[ $rc != 0 ]] ;; esac || { printf '%s\n' "$out"; fail "$label: doctor exited $rc"; }
  has "$label" "$out" "$@"
}
# st LABEL PATTERN...: status -v (the summary, then the details) exits 0 and its output ($status) matches
st() { status=$("$CLI" status -v) || fail "$1: status failed"; has "$1" "$status" "${@:2}"; }
# conf FILTER: the deployed config is the base one through a jq filter ($r: a repository entry)
conf() {
  jq --argjson r '{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}' "$1" \
    "$ROOT/config.base" > "$CONF"
}

echo "== a healthy tree; the binary"
doc ok "a healthy tree" +'0 failure(s)' +distribution +'OpenCode server' \
  "~\[ok\] +abox binary — abox $(cat "$REPO/VERSION")\$"
cp -p "$ABOX_TREE/bin/abox" "$ROOT/binary.keep"
printf '#!/bin/sh\necho "abox 9.9.9"\n' > "$ABOX_TREE/bin/abox"
doc fail "a binary of another release" "~\[fail\] +abox binary — .* reports 'abox 9.9.9', but the release tree is abox "
cp -p "$ROOT/binary.keep" "$ABOX_TREE/bin/abox"
ok "the binary says this release"

echo "== drift fails, the doctor alone changes nothing, --fix converges it"
while IFS='|' read -r -u 3 what how named repaired; do
  eval "$how"
  doc fail "$what" +"$named"
  ! eval "$repaired" || fail "doctor changed $what without --fix"
  "$CLI" doctor --fix >/dev/null || fail "--fix left a failure: $what"
  eval "$repaired" || fail "--fix did not repair $what"
done 3<<'EOF'
manifest drift|chmod 0700 "$ABOX_TREE/bin"|manifest|[[ $(stat -c %a "$ABOX_TREE/bin") == 755 ]]
a missing web unit|rm "$UNITS/abox-web.service"|abox-web.service|[[ -e $UNITS/abox-web.service ]]
an inactive server unit|: > "$SD/inactive/abox-opencode.service"|not active: abox-opencode.service|[[ ! -e $SD/inactive/abox-opencode.service ]]
EOF
: > "$SD/static/abox-opencode.service"
doc fail "a static unit (is-enabled exits 0)" +'not enabled: abox-opencode.service'
rm -f "$SD/static/abox-opencode.service"
ok "each drift named, and converged by --fix"

echo "== the live harness probe asks health, then the configured models (agent-harness@1 on its socket)"
HARNESS_SOCKET="$ROOT/run/abox-svc/agent-harness-1/opencode.sock"
mkdir -p "$(dirname "$HARNESS_SOCKET")"
cat > "$ROOT/fake-harness.mts" <<EOF
import { fakeAgentHarness, serveHarness } from "$REPO/contracts/agent-harness@1/fake.ts";
await serveHarness(process.argv[2], fakeAgentHarness({ health: { harness: "opencode", version: "2.4.0", instance: "4242" } }));
EOF
"$REPO/runner/node_modules/.bin/tsx" "$ROOT/fake-harness.mts" "$HARNESS_SOCKET" &
FAKE_PID=$!
trap 'kill "$FAKE_PID" 2>/dev/null || true; rm -rf "$ROOT"' EXIT
for _ in $(seq 1 100); do
  [[ -S "$HARNESS_SOCKET" ]] && break
  sleep 0.1
done
[[ -S "$HARNESS_SOCKET" ]] || fail "the fake harness did not start"
live() { ABOX_TEST_SERVER_LIVE=1 doc "$@"; }
live ok "a healthy harness" +'v2.4.0, instance 4242, model deepseek/deepseek-flash'
conf '.extensions.opencode.models.roles = {reviewer: "fake/unusable"}'
live fail "a role model the harness cannot use" +'harness probe failed: fake/unusable cannot be used'
conf .
kill "$FAKE_PID" 2>/dev/null || true
wait "$FAKE_PID" 2>/dev/null || true
rm -f "$HARNESS_SOCKET"
ok "health, the instance, the model; a model the harness refuses fails"

echo "== status and json"
rm -f "$ROOT/etc/abox/STANDBY"
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
future=$(date -u -d '+5 minutes' +%Y-%m-%dT%H:%M:%SZ)
sf="$ABOX_HOME/.local/state/abox/status.json"
srv='"server":{"url":"http://127.0.0.1:49380","version":"2.4.0","pid":123}'
mkdir -p "$(dirname "$sf")"
printf '{"state":"running","runs":[{"phase":"triaging","source":"github","thread":"o/r#8","repo":"o/r","started_at":"%s"}],"heartbeat":"%s"}\n' \
  "$now" "$now" > "$sf"
st "a triage run" +'triaging o/r#8'
printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","change":"o/r#34","session_id":"ses_test","started_at":"%s"}],"heartbeat":"%s","updated_at":"%s",%s,"models":{"triage":"deepseek/deepseek-flash","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"},"rate_limited_until":"%s","rate_limit_attempts":2,"rate_limit_scope":"issue discovery"}\n' \
  "$now" "$now" "$now" "$srv" "$future" > "$sf"
st "a rate-limited build" +'working — building o/r#8' +'Session:  ses_test (PR #34)' \
  +'Server:   http://127.0.0.1:49380 (OpenCode 2.4.0, pid 123)' +'Model:    deepseek/deepseek-flash' +'rate limited, so discovery is paused until'
doc ok "a rate-limited build" +'rate limited, so discovery backs off until'
models() {
  printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"%s","updated_at":"%s",%s,"models":{"triage":"deepseek/deepseek-%s","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}\n' \
    "$now" "$now" "$srv" "$1" > "$sf"
}
models flash
st "one shared model" +'Model:    deepseek/deepseek-flash' -'Models:'
models pro
st "per-role models" +'Models:   triager deepseek/deepseek-pro, lead deepseek/deepseek-flash, builder deepseek/deepseek-flash, reviewer deepseek/deepseek-flash'

echo "== budgets in status and doctor"
budget_status() { # <state: running|idle> <cost_usd|null> <budget_run> <spend_today> <budget_day> <unpriced models json>
  local unpriced=false runs='[]'
  [[ "$6" != "[]" ]] && unpriced=true
  [[ "$1" == running ]] && runs="[{\"phase\":\"building\",\"source\":\"github\",\"thread\":\"o/r#8\",\"repo\":\"o/r\",\"cost_usd\":$2,\"cost_unpriced\":$unpriced}]"
  printf '{"state":"%s","runs":%s,"heartbeat":"%s","updated_at":"%s",%s,"budget_run_usd":%s,"spend_today_usd":%s,"spend_day":"%s","budget_day_usd":%s,"unpriced_models":%s}\n' \
    "$1" "$runs" "$now" "$now" "$srv" "$3" "$4" "${SPEND_DAY:-$(date -u +%F)}" "$5" "$6" > "$sf"
}
budget_status running 0.0318 2 0.42 15 '[]'
# the default model has no price: the summary says the spend is unlimited, the details keep the day's figures
st "the spend against the limits" +'Spend:    today $0.42 / $15.00; this run $0.03 / $2.00' \
  +'Spend       unlimited · deepseek/deepseek-flash has no price'
doc ok "a healthy budget" +'[ok]   budget — $0.42 of $15.00 spent today (UTC)' -unpriced
budget_status idle null 2 0.42 15 '[]'
st "an idle spend" +'Spend:    today $0.42 / $15.00' -'this run'
budget_status running 0.0318 0 0.42 0 '[]'
st "the caps off" +'Spend:    today $0.42 / no limit; this run $0.03 / no limit'
doc ok "the caps off" +'[ok]   budget — $0.42 spent today (UTC) by runs, $0.00 by sessions, with no daily limit'
budget_status running 0.0071 2 0.0071 15 '[]'
st "a sub-cent spend" +'today $0.0071 / $15.00; this run $0.0071 / $2.00'
budget_status running 0.5 2 11.99 15 '[]'
doc ok "under 80 % of the daily cap" -'[warn] budget'
budget_status running 0.5 2 12 15 '[]'
doc ok "80 % of the daily cap" \
  +'[warn] budget — $12.00 of $15.00 spent today (UTC) by runs, $0.00 by sessions. The runs spent 80 % or more of their daily limit' \
  +limits.max_cost_per_day_usd
budget_status idle null 2 15.4 15 '[]'
doc ok "over the daily cap" +"The runs' daily limit is reached, so no new run starts until 00:00 UTC"
budget_status running 0 2 0 15 '["acme/fast"]'
st "an unpriced model" +'Unpriced: acme/fast: its cost shows as $0 and no cost limit applies to it' \
  +'! No price for acme/fast: its cost shows as $0 and no cost limit applies to it'
doc ok "an unpriced model" \
  +'[warn] unpriced model — no price for acme/fast: its cost shows as $0 and no cost limit applies to it. Set models.<id>.cost in the config'
SPEND_DAY=$(date -u -d 'yesterday' +%F) budget_status idle null 2 99 15 '[]'
st "an earlier day's spend" +'Spend:    today $0.00 / $15.00'
doc ok "an earlier day's spend" -'[warn] budget' +'[ok]   budget — $0.00 of $15.00 spent today (UTC)'
printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"%s","updated_at":"%s",%s}\n' \
  "$now" "$now" "$srv" > "$sf"
st "no budget data" -'Spend:'
doc ok "no budget data" -budget
ok "budget lines in status and doctor"

echo "== a rejected GitHub token; hostile status text"
hint='GitHub rejected the token. Run sudo abox github token to replace it.'
printf '{"state":"error","error":"%s","heartbeat":"%s","updated_at":"%s",%s}\n' "$hint" "$now" "$now" "$srv" > "$sf"
st "a rejected token" +"ERROR — $hint" +"✗ agentd: $hint" +'Next: sudo abox doctor'
doc fail "a rejected token" +"[fail] agentd — last cycle failed: $hint"
printf '{"state":"running","runs":[{"phase":"delivering","source":"github","thread":"o/r#8","repo":"o/r"}],"error":"%s","repo_host":{"name":"github","state":"error"},"heartbeat":"%s","updated_at":"%s",%s}\n' \
  "$hint" "$now" "$now" "$srv" > "$sf"
st "a run's rejected token" +"Warning:  $hint"
doc fail "a run's rejected token" +"[fail] github — $hint"

# root reads on a terminal what the service account wrote: no escape sequence may reach the screen
plain() { [[ "$2" != *$'\x1b'* && "$2" != *$'\a'* && "$2" != *$'\xc2\x9b'* ]] || { printf '%s\n' "$2" | od -c | head -5; fail "$1 printed a control character"; }; }
for state in running blocked; do
  jq -n --arg state "$state" --arg err $'tests \x1b]0;pwned\x07failed \xc2\x9b2J' --arg repo $'o/\x1b[2Jr' --arg now "$now" \
    '(if $state == "running" then {state:"running", runs:[{phase:"building", source:"github", thread:($repo+"#8"), repo:$repo}], error:$err}
      else {state:"idle", runs:[], last_outcome:{run_id:"r1", source:"github", thread:($repo+"#8"), repo:$repo, outcome:"blocked", reason:$err, at:$now}} end)
     + {heartbeat:$now, updated_at:$now, server:{url:"http://127.0.0.1:49380", version:"2.4.0", pid:123}}' > "$sf"
  LC_ALL=C st "a hostile status ($state)" +'tests ?]0;pwned?failed ?2J'
  plain "status ($state)" "$status"
  LC_ALL=C doc any "a hostile status ($state)"
  plain "doctor ($state)" "$out"
  json=$(LC_ALL=C "$CLI" doctor --json 2>&1 || true)
  [[ "$json" != *$'\xc2\x9b'* ]] || fail "doctor --json passed a C1 control character ($state)"
done

printf '{"state":"running","runs":[{"phase":"delivering","source":"github","thread":"o/r#8","repo":"o/r"}],"error":null,"heartbeat":"%s","updated_at":"%s",%s}\n' \
  "$now" "$now" "$srv" > "$sf"
st "a healthy run" -'Warning:'
doc ok "a healthy run" -"[fail] github" -"[warn] github"
ok "a rejected GitHub token is visible in status and doctor, hostile text is not"

echo "== the stalled-run row (limits.stall_min) and heartbeat"
ago() { date -u -d "$1 minutes ago" +%Y-%m-%dT%H:%M:%SZ; }
progress_status() { # <phase> <progress minutes ago|none> <heartbeat minutes ago> [<activity minutes ago>]
  local progress=""
  [[ "$2" != none ]] && progress=",\"last_progress_at\":\"$(ago "$2")\""
  [[ -n "${4:-}" ]] && progress+=",\"last_activity_at\":\"$(ago "$4")\""
  printf '{"state":"running","runs":[{"phase":"%s","source":"github","thread":"o/r#8","repo":"o/r","started_at":"%s"%s}],"heartbeat":"%s","updated_at":"%s",%s}\n' \
    "$1" "$(ago 60)" "$progress" "$(ago "$3")" "$now" "$srv" > "$sf"
}
progress_status building 20 0
doc fail "no progress for 20 minutes" +'[fail] progress — building: no output or cost for 20 min (limits.stall_min 10)' +'abox journal' \
  +'/abox stop' +'long-running tool call' +'nudges it once' +'[ok]   agentd — building (heartbeat'
conf '.limits.stall_min = 30'
doc ok "a 30 minute window, a 20 minute pause"
conf '.limits.stall_min = 0'
doc ok "the check off" +'[ok]   progress — building: last output or cost 20 min ago (limits.stall_min is 0: no stalled-run check)'
conf .
progress_status building 20 0 3
doc ok "activity 3 minutes ago wins over output 20 minutes ago" +'[ok]   progress — building: last agent activity 3 min ago'
progress_status building 2 0
doc ok "progress 2 minutes ago" +'[ok]   progress — building: last output or cost 2 min ago'
progress_status delivering 40 0
doc ok "a delivering run" -progress
progress_status building none 0
doc ok "no progress data" -progress
progress_status building 1 20
doc fail "a stale heartbeat" '~\[fail\] heartbeat — no heartbeat for [0-9]+s during building'
ok "progress and heartbeat are separate checks"

printf '{"state":"idle","runs":[],"last_outcome":{"run_id":"r1","source":"github","thread":"o/r#8","repo":"o/r","outcome":"blocked","reason":"tests failed","at":"%s"},"heartbeat":"%s","updated_at":"%s"}\n' \
  "$now" "$now" "$now" > "$sf"
st "a blocked last run" +'Last run: o/r#8 blocked — tests failed'
doc ok "a blocked last run" +'[warn] agentd — last run blocked: tests failed'
rm -f "$sf"
install -m 0644 /dev/null "$ROOT/etc/abox/STANDBY"
st "standby" +STANDBY
json=$("$CLI" doctor --json)
jq -e '.fail == 0 and (.checks | length) > 5' <<<"$json" >/dev/null || fail "doctor --json is not valid or incomplete: $json"

echo "== a stored gh token is a failure, and its value is never printed"
mkdir -p "$ABOX_HOME/.config/gh"
printf 'github.com:\n    user: tester\n    oauth_token: fake-oauth-token-not-real\n' > "$ABOX_HOME/.config/gh/hosts.yml"
doc fail "a stored gh token" +'code-host login' +'install and upgrade are refused until' +'gh auth logout --hostname github.com' \
  -fake-oauth-token-not-real
rm -rf "$ABOX_HOME/.config/gh" # the whole store: an empty one left 0755 is a path the web account reads
ok "a stored gh token fails doctor without disclosure"

echo "== the GitHub rows are the repo host's: same account, tests per repository, token reach and expiry"
# before it is bound, the GitHub rows say so once, a warning
conf '.repos = [$r]'
doc ok "no repo host bound" +'[warn] repo host — This box has no repo host, so no work starts. Run sudo abox ext add ' \
  -'[fail] github credential' -'token reach'
# the github extension's service (tests/lib/github-server.sh), started once; each case sets github_server_env
github_server_start || fail "the github extension's service did not start"
doc ok "a healthy token" +'[ok]   github credential — sealed; classic token accepted (login abox-test-bot)' \
  +"[ok]   same account — the token's account owns no configured repository" -'stranded issues' -'assignment cutover' -'repo host' \
  -"$GITHUB_SERVER_TOKEN"
github_server_env GH_REPO_OWNER=ABOX-Test-Bot
doc ok "a same-account token" '~\[warn\] same account.*owns o/r' +'Its own comments are ignored, so /abox typed as that account does nothing' \
  +'0 failure(s)'
github_server_env GH_SCOPES=read:user
doc fail "a token without the repo scope" +'[fail] github credential — The token has no repo scope. Run sudo abox github token to replace it with one that has the repo scope.' -'token reach'
github_server_env
ok "the repo host's rows, as given; a same-account token, case-insensitively; no stranded-issue row"

conf '.repos = [$r, ($r | .slug = "o/t" | .test = ["npm test"]), ($r | .slug = "o/off" | .enabled = false)]'
github_server_env GH_USER_REPOS=$'true\to/r\ntrue\tO/T\ntrue\to/off\nfalse\tx/readable-only'
doc ok "tests per repository; the configured reach" \
  +'[warn] tests o/r — no test command is configured, so every PR shows "No tests configured" and nothing gates the change. Set repos[].test in the config' \
  +'[ok]   tests o/t — 1 test command' -'tests o/off' \
  +'[ok]   token reach — the token can push only to configured repositories' -'token expiry'
github_server_env GH_USER_REPOS=$'true\to/r\ntrue\tother/unmanaged\ntrue\tteam/private-tool\nfalse\tx/readable-only'
doc ok "an over-broad token" \
  +'[warn] token reach — the token can push to 2 repositories abox does not manage: other/unmanaged, team/private-tool' \
  +'dedicated bot account' -fine-grained -x/readable-only
many=""
for i in $(seq 1 12); do many+="true"$'\t'"extra/r$i"$'\n'; done
github_server_env GH_USER_REPOS="$many"
doc ok "a very broad token" +'12 repositories abox does not manage' +'and 2 more'
github_server_env GH_USER_REPOS_FAIL=1
doc ok "an unavailable listing" +'[warn] token reach — could not list the repositories the token can reach' \
  -'can push only to configured'
expires() { github_server_env GH_TOKEN_EXPIRES="$(date -u -d "$1" '+%Y-%m-%d %H:%M:%S UTC')"; doc ok "a token expiring $1" "${@:2}"; }
expires '+30 days' '~\[ok\]   github token expiry — expires in (29|30) days \('
expires '+3 days' '~\[warn\] github token expiry — expires in [23] day\(s\) \(.*sudo abox github token to replace the token'
expires '+2 hours' '~\[warn\] github token expiry — expires in less than a day \(' -'expires in 0 day'
expires '2 days ago' '~\[warn\] github token expiry — the expiry date \(.*\) has passed' '!-[0-9] day'
github_server_env
ok "doctor reports tests per repository, token reach and token expiry from the repo host"

echo "== logs"
mkdir -p "$ROOT/var/log/abox"
printf 'hello log\n' > "$ROOT/var/log/abox/install-test.log"
ln -sfn "$ROOT/var/log/abox/install-test.log" "$ROOT/var/log/abox/latest.log"
grep -q 'hello log' <<<"$("$ABOX_TREE/bin/abox" logs -n 5)" || fail "logs did not tail the latest log"

echo "doctor tests passed"
