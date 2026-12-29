#!/usr/bin/env bash
# Records doctor, status and run scenarios into OUTDIR (Memory on). Linux gate container, dist/ built:
# bash scripts/golden/replay.sh diag
#
# The doctor's log directory is emptied before every case: its check counts the *.log files, which would otherwise vary
# with timing.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
OUT=${1:?usage: diag-verbs.sh OUTDIR}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
for g in doctor doctor-json fix status run; do
  rm -rf "${OUT:?}/$g"
  mkdir -p "$OUT/$g"
done

STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-golden-diag.XXXXXX)
SRC=$(mktemp -d /tmp/abox-golden-diag-src.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log" ABOX_TEST_HOSTNAME=box1
export PATH="$STUBS:$PATH" LC_ALL=C.UTF-8 TZ=UTC
export HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'
unset OPENCODE_BIN_PATH SUDO_USER \
  GH_REPO_OWNER GH_USER_REPOS GH_TOKEN_EXPIRES GH_SCOPES CURL_FAIL \
  ABOX_TEST_SERVER_LIVE ABOX_TEST_WEB_LIVE DOCKER_UNAVAILABLE
trap 'chmod -R u+w "$ROOT" 2>/dev/null; rm -rf "$ROOT" "$SRC"' EXIT
# shellcheck source=scripts/golden/host.sh
source "$REPO/scripts/golden/host.sh"
# shellcheck source=scripts/golden/case.sh
source "$REPO/scripts/golden/case.sh"
# shellcheck source=tests/release-tree.sh
. "$REPO/tests/release-tree.sh"
release_tree "$SRC"

mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf '# not a real credential\ngithub_token=fake-gh-token-one\nprovider_deepseek=fake-llm-key-one\n' > "$ROOT/secret.env"

normalize() {
  local live=${LIVE_PORT:-__no-live-port__}
  sed -E \
    -e "s#$SRC#<REPO>#g" \
    -e "s#$OUT#<OUT>#g" \
    -e "s#$ROOT#<ROOT>#g" \
    -e "s#$REPO#<REPO>#g" \
    -e "s#$live#<LIVE_PORT>#g" \
    -e 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<UUID>/g' \
    -e 's/abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+/abox-probe-<NAME>-<PID>-<RAND>/g' \
    -e 's/doctor-[0-9]{8}T[0-9]{6}Z\.log/doctor-<STAMP>.log/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z/<TIME>/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} UTC/<DATE>/g' \
    -e 's/[0-9]{4}-[0-9]{2}-[0-9]{2}\\ [0-9]{2}:[0-9]{2}:[0-9]{2}\\ UTC/<DATE>/g' \
    -e 's/pid [0-9]+/pid <PID>/g' \
    -e 's/^(  \[ok\] +architecture — ).*$/\1<ARCH>/' \
    -e 's/^(      "detail": ")(aarch64|x86_64)(")$/\1<ARCH>\3/' \
    -e 's/last poll [0-9]+s ago/last poll <N>s ago/g' \
    -e 's/status written [0-9]+s ago/status written <N>s ago/g' \
    -e 's/\([0-9]+s ago\)/(<N>s ago)/g' \
    -e 's/for [0-9]+s \(/for <N>s (/g' \
    -e 's/no heartbeat for [0-9]+s/no heartbeat for <N>s/g' \
    -e 's/no completed cycle for [0-9]+s/no completed cycle for <N>s/g' \
    -e 's/\(heartbeat [0-9]+s ago\)/(heartbeat <N>s ago)/g' \
    -e 's/last cycle [0-9]+s ago/last cycle <N>s ago/g' \
    -e 's/expires in [0-9]+ days/expires in <N> days/g' \
    -e 's/expires in [0-9]+ day\(s\)/expires in <N> day(s)/g' \
    -e 's#/tmp/abox-probe-creds\.[A-Za-z0-9]+#<CREDDIR>#g' \
    -e 's#/tmp/abox-probe-[0-9]+#/tmp/abox-probe-<N>#g'
}

# a pipe, so the doctor's `exec > >(tee)` has flushed before the file is read
capture_streams() {
  set +e
  "${CLI[@]}" "$@" 2> "$ROOT/c.err" | cat > "$ROOT/c.out"
  CAP_CODE=${PIPESTATUS[0]}
  set -e
}

cap() {
  local name=$1
  shift
  : > "$TEST_LOG"
  rm -f "$TEST_LOG".*-failed
  capture_streams "$@"
  write_case "$name" "$@"
}

cap_env() {
  local name=$1 kv
  shift
  local -a envs=() args=() gh=()
  while [[ $# -gt 0 && "$1" == *=* ]]; do envs+=("$1"); shift; done
  args=("$@")
  # the fake API answers the github extension's service (the doctor reads GitHub through cli's binding)
  for kv in "${envs[@]}"; do [[ $kv != GH_* ]] || gh+=("$kv"); done
  github_server_env "${gh[@]}"
  : > "$TEST_LOG"
  rm -f "$TEST_LOG".*-failed
  set +e
  env "${envs[@]}" "${CLI[@]}" "${args[@]}" 2> "$ROOT/c.err" | cat > "$ROOT/c.out"
  CAP_CODE=${PIPESTATUS[0]}
  set -e
  github_server_env
  write_case "$name" "${envs[@]}" "${args[@]}"
}

doc() {
  local name=$1
  shift
  rm -rf "$ABOX_LOG_DIR"
  mkdir -p "$ABOX_LOG_DIR"
  cap "doctor/$name" doctor "$@"
}

doc_env() {
  local name=$1
  shift
  rm -rf "$ABOX_LOG_DIR"
  mkdir -p "$ABOX_LOG_DIR"
  cap_env "doctor/$name" "$@"
}

docjson() {
  local name=$1
  shift
  rm -rf "$ABOX_LOG_DIR"
  mkdir -p "$ABOX_LOG_DIR"
  cap "doctor-json/$name" doctor --json "$@"
}

docjson_env() {
  local name=$1
  shift
  rm -rf "$ABOX_LOG_DIR"
  mkdir -p "$ABOX_LOG_DIR"
  cap_env "doctor-json/$name" "$@"
}

fix() {
  local name=$1
  shift
  rm -rf "$ABOX_LOG_DIR"
  mkdir -p "$ABOX_LOG_DIR"
  cap "fix/$name" doctor --fix "$@"
  write_calls "fix/$name"
}

unset OPENCODE_BIN_PATH
bash "$SRC/install.sh" --admin-user tester $(bash "$SRC/tests/lib/credential-args.sh" "$ROOT/secret.env") --ext hindsight > "$ROOT/install.log" 2>&1 || {
  tail -40 "$ROOT/install.log" >&2
  echo "diag-verbs: the install failed" >&2
  exit 1
}
ABOX_HOME="$ROOT/home/abox"
ABOX_TREE="$ROOT/opt/abox"
ABOX_ETC="$ROOT/etc/abox"
ABOX_INSTANCE="$ABOX_ETC/instance.json"
SYSTEMD="$ROOT/etc/systemd/system"
TEST_SYSTEMD="$ROOT/var/lib/abox-test-systemd"
ABOX_LOG_DIR="$ROOT/var/log/abox"
SF="$ABOX_HOME/.local/state/abox/status.json"
CLI=("$ABOX_TREE/bin/abox")
mkdir -p "$ABOX_TREE/dist"
cp -p "$REPO"/dist/abox-testhooks_* "$ABOX_TREE/dist/" 2>/dev/null || true
# the github extension's service on cli's socket, once: the doctor's GitHub rows are its answers
# shellcheck source=tests/lib/github-server.sh
. "$REPO/tests/lib/github-server.sh"
github_server_start || { echo "diag-verbs: the github extension's service did not start" >&2; exit 1; }

echo "== doctor: the healthy world" >&2
doc healthy
docjson healthy

echo "== doctor: the binary" >&2
# the real binary is kept outside the tree: the CLI under test is that binary
CLI_KEEP=("${CLI[@]}")
cp -p "$ABOX_TREE/bin/abox" "$ROOT/abox.real"
CLI=("$ROOT/abox.real")
# mv, not cp: the kernel refuses a write to a binary open for execution (ETXTBSY)
mv "$ABOX_TREE/bin/abox" "$ROOT/binary.keep"
printf '#!/bin/sh\necho "abox 9.9.9"\n' > "$ABOX_TREE/bin/abox"
chmod 0755 "$ABOX_TREE/bin/abox"
doc wrong-binary
rm -f "$ABOX_TREE/bin/abox"
mv "$ROOT/binary.keep" "$ABOX_TREE/bin/abox"
CLI=("${CLI_KEEP[@]}")

echo "== doctor: manifest drift, --fix, and the clean world again" >&2
chmod 0700 "$ABOX_TREE/bin"
doc manifest-drift
docjson manifest-drift
fix drift
doc after-drift

echo "== doctor: a missing web unit, --fix restores it" >&2
rm -f "$SYSTEMD/abox-web.service"
doc missing-web-unit
fix web-unit
doc after-web-unit

echo "== doctor: an inactive server unit whose socket is down (nothing starts it), --fix starts its socket" >&2
# the server starts on use: inactive while its socket listens, it is idle, no problem
: > "$TEST_SYSTEMD/inactive/abox-opencode.service"
: > "$TEST_SYSTEMD/inactive/abox-opencode-agent-harness-1.socket"
doc inactive-server
fix inactive-server
doc after-inactive-server

echo "== doctor: a static unit fails even though is-enabled exits 0" >&2
: > "$TEST_SYSTEMD/static/abox-web.service"
doc static-unit
rm -f "$TEST_SYSTEMD/static/abox-web.service"
doc after-static-unit

echo "== doctor: the live harness probe" >&2
# the harness on its socket: the agent-harness@1 fake; the doctor's probe asks it health, then the models
HARNESS_SOCKET="$ROOT/run/abox-svc/agent-harness-1/opencode.sock"
mkdir -p "$(dirname "$HARNESS_SOCKET")"
cat > "$ROOT/fake-harness.mts" <<EOF
import { fakeAgentHarness, serveHarness } from "$REPO/contracts/agent-harness@1/fake.ts";
await serveHarness(process.argv[2], fakeAgentHarness({ health: { harness: "opencode", version: "2.4.0", instance: "4242" } }));
EOF
"$REPO/runner/node_modules/.bin/tsx" "$ROOT/fake-harness.mts" "$HARNESS_SOCKET" &
FAKE_PID=$!
trap 'github_server_stop; kill "$FAKE_PID" 2>/dev/null || true; chmod -R u+w "$ROOT" 2>/dev/null; rm -rf "$ROOT" "$SRC"' EXIT
for _ in $(seq 1 100); do
  [[ -S "$HARNESS_SOCKET" ]] && break
  sleep 0.1
done
[[ -S "$HARNESS_SOCKET" ]] || { echo "diag-verbs: the fake harness did not start" >&2; exit 1; }
LIVE=(ABOX_TEST_SERVER_LIVE=1)
# the probe asks a harness that runs: an idle one is not asked
rm -f "$TEST_SYSTEMD/inactive/abox-opencode.service"

doc_env live "${LIVE[@]}" doctor
docjson_env live "${LIVE[@]}" doctor --json

deployed="$ABOX_ETC/config.json"
cp "$deployed" "$ROOT/deployed.keep"
jq '.extensions.opencode.models.roles = {reviewer: "fake/unusable"}' "$ROOT/deployed.keep" > "$deployed"
doc_env live-role-missing "${LIVE[@]}" doctor
cp "$ROOT/deployed.keep" "$deployed"
: > "$TEST_SYSTEMD/inactive/abox-opencode.service"

kill "$FAKE_PID" 2>/dev/null || true
wait "$FAKE_PID" 2>/dev/null || true
rm -f "$HARNESS_SOCKET"
fix after-live
doc after-live

echo "== doctor: a gh auth store in the service account's home" >&2
mkdir -p "$ABOX_HOME/.config/gh"
cat > "$ABOX_HOME/.config/gh/hosts.yml" <<'EOF'
github.com:
    user: tester
    oauth_token: fake-oauth-token-not-real
EOF
doc gh-hosts
# an empty ~/.config/gh left 0755 is a path the web account reads
rm -rf "$ABOX_HOME/.config/gh"
doc after-gh-hosts

echo "== doctor: the same account, tests, reach and expiry warnings" >&2
cp "$ABOX_ETC/config.json" "$ROOT/config.before-cutover"
jq '.repos = [{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]' \
  "$ROOT/config.before-cutover" > "$ABOX_ETC/config.json"
doc_env cutover-same-account GH_REPO_OWNER=ABOX-Test-Bot doctor
cp "$ROOT/config.before-cutover" "$ABOX_ETC/config.json"

cp "$ABOX_ETC/config.json" "$ROOT/config.before-f8"
jq '.repos = [
      {"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/t","base":"main","setup":[],"test":["npm test"],"timeout_min":30,"enabled":true},
      {"slug":"o/off","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":false}]' \
  "$ROOT/config.before-f8" > "$ABOX_ETC/config.json"
doc tests-per-repo

doc_env reach-ok GH_USER_REPOS=$'true\to/r\ntrue\tO/T\ntrue\to/off\nfalse\tx/readable-only' doctor
doc_env reach-broad GH_USER_REPOS=$'true\to/r\ntrue\tother/unmanaged\ntrue\tteam/private-tool\nfalse\tx/readable-only' doctor
many=""
for i in $(seq 1 12); do many+="true"$'\t'"extra/r$i"$'\n'; done
doc_env reach-many GH_USER_REPOS="$many" doctor
doc_env reach-unavailable GH_USER_REPOS_FAIL=1 doctor

doc expiry-none
doc_env expiry-month GH_TOKEN_EXPIRES="$(date -u -d '+30 days' '+%Y-%m-%d %H:%M:%S UTC')" doctor
doc_env expiry-week GH_TOKEN_EXPIRES="$(date -u -d '+3 days' '+%Y-%m-%d %H:%M:%S UTC')" doctor
doc_env expiry-today GH_TOKEN_EXPIRES="$(date -u -d '+2 hours' '+%Y-%m-%d %H:%M:%S UTC')" doctor
doc_env expiry-past GH_TOKEN_EXPIRES="$(date -u -d '2 days ago' '+%Y-%m-%d %H:%M:%S UTC')" doctor
# a classic token with a scope abox does not ask for: the scopes warning
doc_env scopes-extra GH_SCOPES='read:org, repo, workflow' doctor
cp "$ROOT/config.before-f8" "$ABOX_ETC/config.json"

echo "== doctor: logs, a web UI turned off on purpose" >&2
rm -rf "$ABOX_LOG_DIR"
cap doctor-json/logs-missing doctor --json

systemctl disable --now abox-web.service >/dev/null 2>&1 || true
jq '.web.enabled = false' "$ABOX_INSTANCE" > "$ROOT/instance.keep" && cp "$ROOT/instance.keep" "$ABOX_INSTANCE"
doc web-disabled
fix web-disabled
jq '.web.enabled = true' "$ABOX_INSTANCE" > "$ROOT/instance.keep" && cp "$ROOT/instance.keep" "$ABOX_INSTANCE"
systemctl enable abox-web.service >/dev/null 2>&1 || true
systemctl start abox-web.service >/dev/null 2>&1 || true
doc after-web-disabled

fix second

echo "== doctor: a manifest that is not abox/instance@1" >&2
cp "$ABOX_INSTANCE" "$ROOT/instance.good"
printf '{"schema":"not-abox/instance@1"}\n' > "$ABOX_INSTANCE"
doc invalid-manifest
docjson invalid-manifest
cp "$ROOT/instance.good" "$ABOX_INSTANCE"

echo "== status: the daemon's states" >&2
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
future=$(date -u -d '+5 minutes' +%Y-%m-%dT%H:%M:%SZ)
ago() { date -u -d "$1 minutes ago" +%Y-%m-%dT%H:%M:%SZ; }
srv='"server":{"url":"http://127.0.0.1:49380","version":"2.4.0","pid":123}'
mkdir -p "$(dirname "$SF")"

cap status/paused status                                   # the installer leaves the kill switch in place
printf '{"state":"idle","heartbeat":"%s","updated_at":"%s",%s}\n' "$now" "$now" "$srv" > "$SF"
cap status/paused-with-status status
rm -f "$ABOX_ETC/STANDBY" "$SF"
cap status/no-status status
doc no-status
home_mode=$(stat -c %a "$ABOX_HOME")
chmod 000 "$ABOX_HOME"
cap status/needs-root-closed-home status
chmod "$home_mode" "$ABOX_HOME"

printf '{"state":"idle","heartbeat":"%s","updated_at":"%s",%s}\n' "$now" "$now" "$srv" > "$SF"
cap status/idle status
doc idle
for phase in triaging scanning building correcting delivering; do
  printf '{"state":"running","runs":[{"phase":"%s","source":"github","thread":"o/r#8","repo":"o/r","started_at":"%s"}],"heartbeat":"%s","updated_at":"%s",%s}\n' \
    "$phase" "$(ago 60)" "$now" "$now" "$srv" > "$SF"
  cap "status/working-$phase" status
done
doc working
printf '{"state":"idle","runs":[],"last_outcome":{"run_id":"r1","source":"github","thread":"o/r#8","repo":"o/r","outcome":"blocked","reason":"tests failed","at":"%s"},"heartbeat":"%s","updated_at":"%s"}\n' \
  "$now" "$now" "$now" > "$SF"
cap status/blocked status
doc blocked
printf '{"state":"error","error":"GitHub rejected the token: sudo abox auth set github_token","heartbeat":"%s","updated_at":"%s",%s}\n' \
  "$now" "$now" "$srv" > "$SF"
cap status/error status
doc error
printf '{"state":"paused","heartbeat":"%s","updated_at":"%s"}\n' "$now" "$now" > "$SF"
cap status/paused-state status
printf '{"state":"booting","heartbeat":"%s","updated_at":"%s"}\n' "$now" "$now" > "$SF"
cap status/unknown-state status
docjson unknown-state

printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","change":"o/r#34","session_id":"ses_test","started_at":"%s"}],"heartbeat":"%s","updated_at":"%s",%s,"models":{"triage":"deepseek/deepseek-flash","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"},"rate_limited_until":"%s","rate_limit_attempts":2,"rate_limit_scope":"issue discovery"}\n' \
  "$(ago 60)" "$now" "$now" "$srv" "$future" > "$SF"
cap status/working-full status
doc rate-limited
printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"%s","updated_at":"%s",%s,"models":{"triage":"deepseek/deepseek-flash","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}\n' \
  "$now" "$now" "$srv" > "$SF"
cap status/model-shared status
printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"%s","updated_at":"%s",%s,"models":{"triage":"deepseek/deepseek-pro","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}\n' \
  "$now" "$now" "$srv" > "$SF"
cap status/model-roles status

budget_status() { # <case> <state: running|idle> <cost_usd|null> <budget_run> <spend_today> <budget_day> <unpriced models json>
  local unpriced=false runs='[]'
  [[ "$7" != "[]" ]] && unpriced=true
  [[ "$2" == running ]] && runs="[{\"phase\":\"building\",\"source\":\"github\",\"thread\":\"o/r#8\",\"repo\":\"o/r\",\"cost_usd\":$3,\"cost_unpriced\":$unpriced}]"
  printf '{"state":"%s","runs":%s,"heartbeat":"%s","updated_at":"%s",%s,"budget_run_usd":%s,"spend_today_usd":%s,"spend_day":"%s","budget_day_usd":%s,"unpriced_models":%s}\n' \
    "$2" "$runs" "$now" "$now" "$srv" "$4" "$5" "${SPEND_DAY:-$(date -u +%F)}" "$6" "$7" > "$SF"
  cap "status/$1" status
}
budget_status spend-run running 0.0318 2 0.42 15 '[]'
budget_status spend-idle idle null 2 0.42 15 '[]'
budget_status spend-no-limit running 0.0318 0 0.42 0 '[]'
budget_status spend-subcent running 0.0071 2 0.0071 15 '[]'
budget_status unpriced running 0 2 0 15 '["acme/fast"]'
SPEND_DAY=$(date -u -d 'yesterday' +%F) budget_status spend-yesterday idle null 2 99 15 '[]'

# model_problem is a STRING in status.json
printf '{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r"}],"heartbeat":"%s","updated_at":"%s",%s,"model_problem":"no model is configured: sudo abox model set default PROVIDER/MODEL"}\n' \
  "$now" "$now" "$srv" > "$SF"
cap status/model-problem status

progress_status() { # <case> <phase> <progress minutes ago|none> <heartbeat minutes ago>
  local progress=""
  [[ "$3" != none ]] && progress=",\"last_progress_at\":\"$(ago "$3")\""
  printf '{"state":"running","runs":[{"phase":"%s","source":"github","thread":"o/r#8","repo":"o/r","started_at":"%s"%s}],"heartbeat":"%s","updated_at":"%s",%s}\n' \
    "$2" "$(ago 60)" "$progress" "$(ago "$4")" "$now" "$srv" > "$SF"
  cap "status/$1" status
}
progress_status progress-stalled building 20 0
doc progress-stalled
progress_status progress-ok building 2 0
doc progress-ok
progress_status progress-delivering delivering 40 0
cap status/progress-delivering status
progress_status heartbeat-stale building 1 20
cap status/heartbeat-stale status
doc heartbeat-stale

printf '{"state":"running","runs":[{"phase":"delivering","source":"github","thread":"o/r#8","repo":"o/r"}],"error":"GitHub rejected the token: sudo abox auth set github_token","heartbeat":"%s","updated_at":"%s",%s}\n' \
  "$now" "$now" "$srv" > "$SF"
cap status/working-with-error status
doc working-with-error

# escape sequences in a status file must not reach the terminal
for state in working blocked; do
  jq -n --arg state "$state" --arg err $'tests \x1b]0;pwned\x07failed \xc2\x9b2J' --arg repo $'o/\x1b[2Jr' --arg now "$now" \
    '(if $state == "working" then {state:"running", runs:[{phase:"building", source:"github", thread:($repo+"#8"), repo:$repo}], error:$err}
      else {state:"idle", runs:[], last_outcome:{run_id:"r1", source:"github", thread:($repo+"#8"), repo:$repo, outcome:"blocked", reason:$err, at:$now}} end)
     + {heartbeat:$now, updated_at:$now, server:{url:"http://127.0.0.1:49380", version:"2.4.0", pid:123}}' > "$SF"
  cap "status/c1-escapes-$state" status
  doc "c1-escapes-$state"
done
docjson c1-escapes-working

rm -f "$SF"
printf '{"state":"idle","heartbeat":"%s","updated_at":"%s",%s}\n' "$now" "$now" "$srv" > "$SF"
# an extension's record gone, and Memory down: its unit not active (its /health is asked as root only, so nothing
# shows here)
cp -p "$ABOX_ETC/instance.json" "$ROOT/instance.before-off"
jq 'del(.extensions.hindsight)' "$ROOT/instance.before-off" > "$ABOX_ETC/instance.json"
doc hindsight-off
cp -p "$ROOT/instance.before-off" "$ABOX_ETC/instance.json"
: > "$TEST_SYSTEMD/inactive/abox-hindsight.service"
doc hindsight-down
rm -f "$TEST_SYSTEMD/inactive/abox-hindsight.service"
cap_env status/docker-unreachable DOCKER_UNAVAILABLE=1 status

mv "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred" "$ROOT/provider.keep"
cap status/model-no-key status
mv "$ROOT/provider.keep" "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
cp "$ABOX_ETC/config.json" "$ROOT/config.before-model"
jq '.extensions.opencode.models.default = "" | .extensions.opencode.models.small = ""' "$ROOT/config.before-model" > "$ABOX_ETC/config.json"
cap status/no-model status
cp "$ROOT/config.before-model" "$ABOX_ETC/config.json"

P1="$ROOT/phase1"
mkdir -p "$P1/etc/abox" "$P1/opt"
ln -s "$ABOX_TREE" "$P1/opt/abox"
jq -n --arg id "$(cat /proc/sys/kernel/random/uuid 2>/dev/null || echo 00000000-0000-4000-8000-000000000000)" \
  '{schema:"abox/instance@1", schema_version:1, install_id:$id,
    account:{name:"abox", uid:1001, group:"abox", home:"/home/abox", marker:"abox-service-account"},
    packages:[]}' > "$P1/etc/abox/instance.json"
( export ABOX_ROOT="$P1" HOME="$ROOT/home/tester"
  cap status/phase1 status )
rm -rf "$P1"

# a fake wrapper stands in: no cycle runs, and the systemd-run argv is what is pinned
echo "== run: the systemd-run argv, with and without --dry-run" >&2
rm -f "$SF"
cp -p "$ABOX_TREE/bin/agentd-wrapper" "$ROOT/wrapper.keep"
cat > "$ABOX_TREE/bin/agentd-wrapper" <<'EOF'
#!/bin/sh
printf 'agentd-wrapper: %s\n' "$*"
EOF
chmod 0755 "$ABOX_TREE/bin/agentd-wrapper"
cap run/dry-run run --dry-run
write_calls run/dry-run
cap run/once run
write_calls run/once
cap run/dry-run-ignore-pause run --dry-run --ignore-pause
write_calls run/dry-run-ignore-pause
cp -p "$ROOT/wrapper.keep" "$ABOX_TREE/bin/agentd-wrapper"

cap doctor/bogus-option doctor --bogus

echo "diag-verbs: wrote $(find "$OUT" -name '*.txt' | wc -l) files under $OUT" >&2
