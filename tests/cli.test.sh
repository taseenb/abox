#!/usr/bin/env bash
# Operational CLI: one manual agentd cycle, auth status/test, standby on/off, export/backup/restore, no secret disclosure.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-cli-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
# shellcheck source=lib/github-server.sh
. "$REPO/tests/lib/github-server.sh"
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

echo "== version, and what the client CLI reads"
[[ "$("$CLI" version)" == "abox $(cat "$REPO/VERSION")" ]] || fail "version prints abox <VERSION>"
out=$("$CLI" version --json)
[[ "$(wc -l <<<"$out")" -eq 1 ]] || fail "version --json is one line: $out"
jq -e --arg v "$(cat "$REPO/VERSION")" \
  '(keys | sort) == ["api", "config_schema", "instance_schema", "version"] and .version == $v and .api == 1 and .config_schema == 4 and .instance_schema == 1' \
  <<<"$out" >/dev/null || fail "version --json is not the object the client expects: $out"
ok "version --json is {version, api, config_schema, instance_schema}"

echo "== standby on/off"
out=$("$CLI" status -v)
grep -q 'STANDBY' <<<"$out" || fail "status did not show the default standby"
grep -qF 'Agents      ● standby' <<<"$out" || fail "status did not say the box is on standby"
grep -q 'abox-opencode.service' <<<"$out" || fail "status did not show the OpenCode server"
grep -q 'abox-agentd.service' <<<"$out" || fail "status did not show the daemon"
"$CLI" standby off >/dev/null
[[ ! -e "$ROOT/etc/abox/STANDBY" ]] || fail "standby off did not remove STANDBY"
"$CLI" standby on >/dev/null
exists "$ROOT/etc/abox/STANDBY"
ok "standby on and off converge the standby file"

echo "== config validate uses the tool tree's Node, not the caller's PATH"
out=$(env PATH="$STUBS:/usr/bin:/bin" "$CLI" config validate 2>&1) \
  || { echo "$out"; fail "config validate failed without Node on PATH"; }
grep -q 'rendered opencode configuration' <<<"$out" \
  || fail "config validate skipped the OpenCode schema check"
ok "config validate works under sudo-like PATHs"

echo "== one dry cycle works while paused"
# the github extension's service (tests/lib/github-server.sh), once for the suite on its two sockets
github_server_start "$ROOT/run/abox-svc/trigger-1/github.sock" "$ROOT/run/abox-svc/repo-host-1/github.sock" \
  || fail "the github extension's service did not start on its sockets"
mkdir -p "$ROOT/home/abox/.local/state/abox"
live='{"pid":4242,"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#1","repo":"o/r"}],"heartbeat":"2020-01-01T00:00:00Z"}'
printf '%s\n' "$live" > "$ROOT/home/abox/.local/state/abox/status.json"
out=$("$CLI" run --dry-run --ignore-pause 2>&1) || { echo "$out"; github_server_log; fail "abox run failed"; }
grep -q '"msg":"cycle complete"' <<<"$out" || { echo "$out"; github_server_log; fail "the cycle did not complete"; }
[[ "$(cat "$ROOT/home/abox/.local/state/abox/status.json")" == "$live" ]] \
  || fail "the dry run replaced the daemon's status.json"
rm -f "$ROOT/home/abox/.local/state/abox/status.json"
if grep -qF -e "$GITHUB_SERVER_TOKEN" -e fake-llm-key-test <<<"$out$(github_server_log)"; then
  fail "the run output or the github service's log disclosed a credential"
fi
ok "abox run executes one discovery cycle through the providers' sockets, without a timer and without disclosure"

echo "== auth status and probes"
out=$("$CLI" auth status)
grep -q 'abox-github-token.cred' <<<"$out" || fail "auth status does not show the gh credential"
grep -q 'abox-provider-deepseek.cred' <<<"$out" || fail "auth status does not show the provider credential"
grep -q 'abox-opencode-server-password.cred' <<<"$out" \
  || fail "auth status does not show the generated server password"
if grep -q 'fake-gh-token-test\|fake-llm-key-test\|testpassword' <<<"$out"; then
  fail "auth status printed a secret"
fi
# auth test runs the github extension's op named test (its GitHub here: a closed loopback port, so it fails)
out=$(ABOX_GITHUB_API=http://127.0.0.1:9 "$CLI" auth test github 2>&1) && { echo "$out"; fail "a token GitHub never saw passed"; }
grep -qF '✗ github: ' <<<"$out" || { echo "$out"; fail "auth test github did not print the extension's row"; }
grep -qF -e "$GITHUB_SERVER_TOKEN" <<<"$out$(github_server_log)" && fail "auth test or the github service's log disclosed the token"
ok "auth status shows presence only and auth test runs the github extension's test op"

echo "== auth set refuses the github extension's token: its op tests and seals it"
# github_token's set_by is the extension's set_token: auth set reads no value, seals nothing and restarts nothing
cred="$ROOT/etc/credstore.encrypted/abox-github-token.cred"
exists "$cred"
[[ ! -e "$ROOT/etc/credstore.encrypted/abox-gh-token.cred" ]] || fail "the chassis's gh_token was sealed"
sealed_before=$(cat "$cred")
before=$(wc -l < "$TEST_LOG")
printf 'github_token=fake-gh-token-rotated\n' > "$ROOT/rotate.env"
if out=$(SYSTEMD_CREDS_SEALED=rotated "$CLI" auth set github_token --secret-file "$ROOT/rotate.env" 2>&1); then
  echo "$out"; fail "auth set github_token was accepted"
fi
grep -qF 'github_token is tested before it is sealed. Run sudo abox github token' <<<"$out" || { echo "$out"; fail "auth set's refusal does not name abox github token"; }
[[ "$(cat "$cred")" == "$sealed_before" ]] || fail "a refused auth set replaced the token"
tail -n +"$((before + 1))" "$TEST_LOG" | grep -q '^systemctl restart ' && { tail -n +"$((before + 1))" "$TEST_LOG"; fail "a refused auth set restarted a service"; }
# No token reached a command line or a log.
if grep -q 'fake-gh-token-rotated' "$TEST_LOG"; then fail "a token reached a command line"; fi
ok "auth set refuses github_token, names abox github token, and changes nothing"

echo "== github token on the box replaces the sealed token, tested first, and restarts its service, not agentd"
# the token reaches set_token on its standard input only; a token the fake GitHub refuses leaves the sealed one
api="http://127.0.0.1:$(cat "$GITHUB_SERVER_DIR/port")"
sysd="$ROOT/var/lib/abox-test-systemd"
restarts() { tail -n +"$(( $2 + 1 ))" "$TEST_LOG" | grep -c "^systemctl restart $1\$" || true; }
printf 'fake-gh-token-rotated\n' > "$ROOT/rotate.token"
sealed_before=$(cat "$cred")
before=$(wc -l < "$TEST_LOG")
github_server_env GH_UNAUTHORIZED=1
if out=$(ABOX_GITHUB_API="$api" SYSTEMD_CREDS_SEALED=refused "$CLI" github token --token-file "$ROOT/rotate.token" 2>&1); then
  echo "$out"; fail "github token sealed a token GitHub refused"
fi
[[ "$(cat "$cred")" == "$sealed_before" ]] || fail "a token GitHub refused replaced the sealed one"
[[ "$(restarts abox-github.service "$before")" == 0 ]] || { tail -n +"$((before + 1))" "$TEST_LOG"; fail "a refused token restarted the github extension's service"; }
github_server_env
rm -f "$sysd/inactive/abox-agentd.service"
before=$(wc -l < "$TEST_LOG")
out=$(ABOX_GITHUB_API="$api" SYSTEMD_CREDS_SEALED=rotated "$CLI" github token --token-file "$ROOT/rotate.token" 2>&1) \
  || { echo "$out"; github_server_log; fail "github token failed"; }
grep -qx 'sealed-by-the-test-stub rotated' "$cred" || fail "the token is not the new seal's"
grep -qF "Delete its file from this machine: rm $ROOT/rotate.token" <<<"$out" || { echo "$out"; fail "github token did not name its file to delete"; }
[[ "$(restarts abox-github.service "$before")" == 1 ]] || { tail -n +"$((before + 1))" "$TEST_LOG"; fail "the github extension's service was not restarted"; }
[[ "$(restarts abox-agentd.service "$before")" == 0 ]] || { tail -n +"$((before + 1))" "$TEST_LOG"; fail "agentd was restarted by github token"; }
# No token reached a command line, a log or the output.
if grep -q 'fake-gh-token-rotated' "$TEST_LOG" || grep -qF 'fake-gh-token-rotated' <<<"$out"; then fail "the token was disclosed"; fi
ok "sudo abox github token tests the token, replaces the sealed one and restarts the github extension's service alone"

echo "== provider test probes every distinct model of a provider"
deployed="$ROOT/etc/abox/config.json"
cp "$deployed" "$ROOT/deployed.keep"
jq '.providers.deepseek.models.pro = {modelID: "deepseek-pro"}
    | .extensions.opencode.models.roles = {reviewer: "deepseek/deepseek-pro", builder: "deepseek/deepseek-flash"}' \
  "$ROOT/deployed.keep" > "$deployed"
if CURL_MODELS_BODY='{"object":"list","data":[{"id":"deepseek-flash"}]}' \
    "$CLI" provider test > "$ROOT/llm-roles.log" 2>&1; then
  fail "provider test passed although a role model is not listed by the provider"
fi
grep -q 'model deepseek-pro is not listed by the provider' "$ROOT/llm-roles.log" \
  || fail "the unlisted role model was not named: $(cat "$ROOT/llm-roles.log")"
out=$(CURL_MODELS_BODY='{"object":"list","data":[{"id":"deepseek-flash"},{"id":"deepseek-pro"}]}' \
  "$CLI" -v provider test) || fail "provider test failed although the provider lists both models"
grep -q 'llm: ok (deepseek-flash, deepseek-pro)' <<<"$out" \
  || fail "the distinct models (default first, no duplicates) were not probed: $out"
jq '.providers.deepseek.models.fast = {modelID: "deepseek-chat"}
    | .extensions.opencode.models.roles = {builder: "deepseek/fast"}' "$ROOT/deployed.keep" > "$deployed"
out=$(CURL_MODELS_BODY='{"object":"list","data":[{"id":"deepseek-flash"},{"id":"deepseek-chat"}]}' \
  "$CLI" -v provider test) || fail "a role configured by model key was not resolved to its modelID"
grep -q 'llm: ok (deepseek-flash, deepseek-chat)' <<<"$out" \
  || fail "the key was probed instead of its modelID: $out"
if CURL_MODELS_BODY='{"object":"list","data":[{"id":"deepseek-flash"}]}' \
    "$CLI" provider test > "$ROOT/llm-alias.log" 2>&1; then
  fail "provider test passed although the modelID behind a role key is not listed"
fi
grep -q 'model deepseek-chat is not listed by the provider' "$ROOT/llm-alias.log" \
  || fail "the modelID behind the key was not named: $(cat "$ROOT/llm-alias.log")"
cp "$ROOT/deployed.keep" "$deployed"
ok "the default and each distinct role model are checked against the provider's list"

echo "== export is non-secret and machine readable"
"$CLI" export --dir "$ROOT/export" >/dev/null || fail "export failed"
exists "$ROOT/export/abox-export.json"
jq -e '.schema == "abox/export@1" and .config.repos == []' "$ROOT/export/abox-export.json" >/dev/null \
  || fail "the export schema or config is wrong"
if jq -e '.. | objects | has("github_token") or has("provider_deepseek") or has("hindsight_db_password")' \
    "$ROOT/export/abox-export.json" >/dev/null 2>&1; then
  fail "the export contains a credential value"
fi
if grep -q 'fake-gh-token-test\|fake-llm-key-test\|testpassword' "$ROOT/export/abox-export.json"; then
  fail "the export contains a secret"
fi
ok "export writes config + a sanitized manifest"

echo "== history: one line per run from runs.jsonl"
state_dir="$ROOT/home/abox/.local/state/abox"
mkdir -p "$state_dir"
out=$("$CLI" history)
grep -q 'no runs recorded yet' <<<"$out" || { echo "$out"; fail "history did not say there are no runs"; }
[[ "$("$CLI" history --json)" == "[]" ]] || fail "history --json of no runs was not []"
cat > "$state_dir/runs.jsonl" <<'EOF'
{"ts":"2020-11-01T10:00:00.000Z","run_id":"r1","source":"github","thread":"o/a#3","repo":"o/a","stage":"run_started","trigger":{"comment_id":1,"comment_kind":"issue","author":"alice"}}
{"ts":"2020-11-01T10:00:02.000Z","run_id":"r1","source":"github","thread":"o/a#3","repo":"o/a","stage":"triage_started","model":"deepseek/deepseek-pro"}
{"ts":"2020-11-01T10:01:00.000Z","run_id":"r1","source":"github","thread":"o/a#3","repo":"o/a","stage":"build_started","model":"deepseek/deepseek-flash"}
{"ts":"2020-11-01T10:04:12.000Z","run_id":"r1","source":"github","thread":"o/a#3","repo":"o/a","stage":"run_finished","verdict":"delivered","change":"o/a#34","cost_total_usd":0.3141,"review_rounds":2,"last_review_verdict":"changes_requested","review_limit":"stopped","sessions":[{"agent":"lead","parent":null,"model":"deepseek/deepseek-flash","cost_usd":0.2},{"agent":"builder","parent":"s1","model":"deepseek/flash","cost_usd":0.1141}]}
{"ts":"2020-11-01T11:00:00.000Z","run_id":"r2","source":"github","thread":"o/b#8","repo":"o/b","stage":"run_started","trigger":{"comment_id":2,"comment_kind":"issue","author":"bob"}}
{"ts":"2020-11-01T11:00:09.000Z","run_id":"r2","source":"github","thread":"o/b#8","repo":"o/b","stage":"blocked","reason":"tests failed: `npm test` (exit 1)\n\nFAIL a.test","cost_total_usd":0.05}
this line is torn by a crash and is not json
{"ts":"2020-11-01T12:00:00.000Z","run_id":"r3","source":"github","thread":"o/a#3","repo":"o/a","stage":"run_started","correction":true,"trigger":{"comment_id":3,"comment_kind":"pull","author":"alice"}}
EOF
out=$("$CLI" history) || { echo "$out"; fail "history failed on a file with a torn line"; }
grep -qE '^TIME \(UTC\) +RUN +REPO#ISSUE +TRIGGER +OUTCOME +PR +DURATION +COST +REVIEW +HARNESS +MODELS$' <<<"$out" || { echo "$out"; fail "history has no header"; }
grep -qE '^2020-11-01 10:00 +r1 +o/a#3 +alice +delivered +#34 +4m12s +\$0\.31 +2/changes_requested +- +deepseek/deepseek-flash,deepseek/deepseek-pro,deepseek/flash$' <<<"$out" \
  || { echo "$out"; fail "the delivered run is not summarised on one line"; }
grep -qE '^2020-11-01 11:00 +r2 +o/b#8 +bob +blocked +- +[0-9]+s +\$0\.05 +- ' <<<"$out" || { echo "$out"; fail "the blocked run is not summarised"; }
grep -qE '^2020-11-01 12:00 +r3 +o/a#3 +alice +fix: running' <<<"$out" || { echo "$out"; fail "the open correction is not summarised"; }
[[ "$(grep -c 'o/' <<<"$out")" == 3 ]] || { echo "$out"; fail "history did not show exactly three runs"; }
[[ "$(grep -n 'o/a#3 ' <<<"$out" | head -1 | cut -d: -f1)" -lt "$(grep -n 'o/b#8' <<<"$out" | cut -d: -f1)" ]] || fail "history is not oldest first"

out=$("$CLI" history -n 1)
grep -q 'fix: running' <<<"$out" || fail "history -n 1 did not keep the newest run"
if grep -q 'o/b#8' <<<"$out"; then fail "history -n 1 showed an older run"; fi
out=$("$CLI" history --repo o/b)
grep -q 'o/b#8' <<<"$out" || fail "history --repo did not show that repository"
if grep -q 'o/a#3' <<<"$out"; then fail "history --repo showed another repository"; fi
out=$("$CLI" history --repo o/none)
grep -q '^no runs of o/none in ' <<<"$out" || fail "history --repo of an unknown repository was not empty"
out=$("$CLI" history --repo O/B)
grep -q 'o/b#8' <<<"$out" || fail "history --repo did not ignore the case of a slug"

json=$("$CLI" history --json)
jq -e 'length == 3
  and .[0].outcome == "delivered" and .[0].change == "o/a#34" and .[0].duration_s == 252 and .[0].cost_usd == 0.3141 and .[0].trigger == "alice"
  and .[0].models == ["deepseek/deepseek-flash","deepseek/deepseek-pro","deepseek/flash"]
  and .[0].review_rounds == 2 and .[0].last_review_verdict == "changes_requested" and .[0].review_limit == "stopped"
  and .[1].review_rounds == null and .[1].last_review_verdict == null and .[1].review_limit == null
  and .[1].outcome == "blocked" and (.[1].reason | startswith("tests failed: `npm test`")) and (.[1].reason | contains("\n") | not)
  and .[2].kind == "correction" and .[2].outcome == "running"
  and .[2].duration_s > 31536000' <<<"$json" >/dev/null \
  || { echo "$json"; fail "history --json has the wrong shape"; }
if "$CLI" history -n many >/dev/null 2>&1; then fail "history accepted a non-numeric count"; fi
if "$CLI" history --bogus >/dev/null 2>&1; then fail "history accepted an unknown option"; fi
ok "history summarises runs, tolerates a torn line, filters and counts"

echo "== history survives a bad line and never prints control characters"
# root reads the service account's runs.jsonl on a terminal: no escape sequence may reach the screen.
cat > "$state_dir/runs.jsonl" <<'EOF'
{"ts":"2020-11-01T10:00:00.000Z","run_id":"h1","source":"github","thread":"o/a#1","repo":"o/a","stage":"run_started","trigger":{"comment_id":1,"comment_kind":"issue","author":"x\u001b]0;pwned\u0007y\u009bz"}}
{"ts":"2020-11-01T10:00:05.000Z","run_id":"h1","source":"github","thread":"o/a#1","repo":"o/a","stage":"blocked","reason":"tests failed: \u001b[31mred\u001b[0m","cost_total_usd":0.01}
{"ts":"yesterday","run_id":"h2","source":"github","thread":"o/a#2","repo":"o/a","stage":"run_started"}
{"ts":"2020-11-01T11:00:00.000Z","run_id":"h3","source":"github","thread":"o/e\u001b[2Jvil#3","repo":"o/e\u001b[2Jvil","stage":"run_started"}
EOF
out=$(LC_ALL=C "$CLI" history) || { echo "$out"; fail "history failed on a file with a bad timestamp"; }
grep -q 'o/a#1' <<<"$out" || { echo "$out"; fail "a good run was hidden by a bad line"; }
if grep -q 'o/a#2' <<<"$out"; then fail "a run with an invalid timestamp was listed"; fi
[[ "$out" != *$'\x1b'* && "$out" != *$'\a'* && "$out" != *$'\xc2\x9b'* ]] || { printf '%s\n' "$out" | od -c | head; fail "history printed a control character"; }
grep -q 'x?]0;pwned?y?z' <<<"$out" || { echo "$out"; fail "the hostile trigger was not shown as plain text"; }
grep -q 'o/e?\[2Jvil#3' <<<"$out" || { echo "$out"; fail "the hostile repository name was not shown as plain text"; }
json=$(LC_ALL=C "$CLI" history --json)
[[ "$json" != *$'\xc2\x9b'* ]] || fail "history --json passed a C1 control character"
jq -e 'length == 2 and .[0].trigger == "x?]0;pwned?y?z" and (.[0].reason | startswith("tests failed: ?[31mred?[0m"))' <<<"$json" >/dev/null \
  || { echo "$json"; fail "history --json did not sanitise the fields"; }
ok "history tolerates a bad timestamp and prints no control characters"

echo "== history tolerates a sessions list of the wrong shape"
cat > "$state_dir/runs.jsonl" <<'EOF'
{"ts":"2020-11-01T10:00:00.000Z","run_id":"s1","source":"github","thread":"o/a#1","repo":"o/a","stage":"run_started"}
{"ts":"2020-11-01T10:01:00.000Z","run_id":"s1","source":"github","thread":"o/a#1","repo":"o/a","stage":"run_finished","verdict":"delivered","sessions":["x",7,null,{"model":5},{"model":"o/m"}]}
{"ts":"2020-11-01T11:00:00.000Z","run_id":"s2","source":"github","thread":"o/b#2","repo":"o/b","stage":"run_started"}
{"ts":"2020-11-01T11:01:00.000Z","run_id":"s2","source":"github","thread":"o/b#2","repo":"o/b","stage":"run_finished","verdict":"delivered","sessions":{"a":{"model":"p/q"}}}
{"ts":"2020-11-01T12:00:00.000Z","run_id":"s3","source":"github","thread":"o/c#3","repo":"o/c","stage":"run_started"}
{"ts":"2020-11-01T12:01:00.000Z","run_id":"s3","source":"github","thread":"o/c#3","repo":"o/c","stage":"run_finished","verdict":"delivered","sessions":"none"}
EOF
out=$("$CLI" history) || { echo "$out"; fail "history failed on a sessions list of the wrong shape"; }
[[ "$(grep -c 'o/' <<<"$out")" == 3 ]] || { echo "$out"; fail "a malformed sessions list hid a run"; }
json=$("$CLI" history --json)
jq -e 'length == 3 and .[0].models == ["o/m"] and .[1].models == ["p/q"] and .[2].models == []' <<<"$json" >/dev/null \
  || { echo "$json"; fail "history --json did not keep only the models of well-formed sessions"; }
ok "history keeps every run when a sessions list has the wrong shape"

echo "== the unprivileged view says the run state needs root"
if [[ "$(id -u)" != 0 ]]; then
  rm -f "$ROOT/etc/abox/STANDBY"
  chmod 000 "$ROOT/home/abox"
  out=$("$CLI" status -v)
  chmod 755 "$ROOT/home/abox"
  grep -qF 'Agentd:   run state needs root: sudo abox status' <<<"$out" || { echo "$out"; fail "status did not say the run state needs root"; }
  grep -qF 'Agents      the run state needs root' <<<"$out" || { echo "$out"; fail "the agents' row did not say the run state needs root"; }
  if grep -q 'no status yet' <<<"$out"; then fail "status called an unreadable state 'no status yet'"; fi
  grep -q 'abox-agentd.service' <<<"$out" || fail "the unit lines are no longer shown"
  chmod 000 "$ROOT/home/abox"
  if out=$("$CLI" history 2>&1); then chmod 755 "$ROOT/home/abox"; fail "history succeeded without access to the state"; fi
  chmod 755 "$ROOT/home/abox"
  grep -qF 'run history needs root. Run sudo abox history' <<<"$out" || { echo "$out"; fail "history did not say it needs root"; }
  rm -f "$state_dir/status.json"
  out=$("$CLI" status -v)
  grep -qF 'Agentd:   no status yet' <<<"$out" || { echo "$out"; fail "a readable state with no status file lost its message"; }
  "$CLI" standby on >/dev/null
fi
ok "status and history tell an unprivileged reader that the state needs root"

echo "== standby says what it does not do"
"$CLI" standby off >/dev/null
out=$("$CLI" standby on)
grep -qF 'The box is on standby: it starts no new work, and the running tasks go on.' <<<"$out" || fail "standby on lost its confirmation"
grep -qF 'abox stop TASK' <<<"$out" || { echo "$out"; fail "standby on did not point to abox stop TASK"; }
grep -qF 'agentd acts on a stop at its next tick, even on standby.' <<<"$out" || { echo "$out"; fail "standby on did not say a stop is acted on"; }
"$CLI" --help | grep -q 'history' || fail "usage does not list history"
ok "standby on states that a running task goes on"

echo "== a dry run does not take the single-instance lock"
# The service holds agentd.lock: a dry run works beside it; any other run fails loudly.
lock_state="$ROOT/lock-state"
mkdir -p "$lock_state/logs"
# the wrapper runs the tree's node with tsx's loader (one process): a tree of its own fakes both
wtree="$ROOT/wrapper-tree"
mkdir -p "$wtree/node/current/bin" "$wtree/runner/node_modules/tsx/dist"
printf '#!/bin/sh\necho "ran: $*"\n' > "$wtree/node/current/bin/node"
chmod +x "$wtree/node/current/bin/node"
: > "$wtree/runner/node_modules/tsx/dist/loader.mjs"
( flock -n 9 || exit 1; : > "$lock_state/held"; exec sleep 60 ) 9>"$lock_state/agentd.lock" &
holder=$!
for _ in $(seq 1 50); do [[ -e "$lock_state/held" ]] && break; sleep 0.1; done
[[ -e "$lock_state/held" ]] || { kill "$holder" 2>/dev/null || true; fail "the test could not take the lock"; }
wrapper() { ABOX_AGENTD_STATE="$lock_state" ABOX_TREE="$wtree" ABOX_AGENTD_ENTRY=entry.ts sh "$REPO/bin/agentd-wrapper" "$@" 2>&1; }
out=$(wrapper --dry-run --ignore-pause) || { kill "$holder" 2>/dev/null || true; echo "$out"; fail "a dry run was refused while the service holds the lock"; }
grep -qxF "ran: --import file://$wtree/runner/node_modules/tsx/dist/loader.mjs entry.ts --dry-run --ignore-pause" <<<"$out" \
  || { kill "$holder" 2>/dev/null || true; echo "$out"; fail "the dry run did not reach the daemon through node and tsx's loader"; }
if out=$(wrapper --once); then kill "$holder" 2>/dev/null || true; fail "a second instance was allowed to run beside the service"; fi
grep -q 'agentd is running: pause it and stop it first (another agentd instance holds ' <<<"$out" || { kill "$holder" 2>/dev/null || true; echo "$out"; fail "the lock refusal lost its message"; }
if out=$(wrapper); then kill "$holder" 2>/dev/null || true; fail "the service itself started beside another"; fi
kill "$holder" 2>/dev/null || true
wait "$holder" 2>/dev/null || true
out=$(wrapper --once) || { echo "$out"; fail "a normal run was refused with the lock free"; }
ok "the dry run is exempt from the lock, every other start still needs it"

echo "== journal and logs"
"$CLI" journal -n 1 >/dev/null || fail "journal failed"
"$CLI" logs -n 1 >/dev/null || fail "logs failed"
ok "journal and logs are available"

echo "== repos: the abox binary edits the admin's file only, and keeps it the admin's"
SRC="$HOME/.abox/config.json"
cp "$SRC" "$ROOT/repos-before.json"
: > "$TEST_LOG"
out=$("$CLI" repos add o/r --setup 'npm ci' --yes) || { echo "$out"; fail "repos add failed"; }
grep -qx 'added o/r (base main)' <<<"$out" || fail "repos add did not say what it added: $out"
# asked on its socket in /run/abox-svc: the github extension's API call, never a probe unit of the chassis's
grep -qx 'github GET /repos/o/r' "$TEST_LOG" || { cat "$TEST_LOG"; fail "GitHub was not asked through the repo host"; }
grep -q '^systemd-run .*probe gh' "$TEST_LOG" && fail "the chassis probed GitHub itself"
grep -qF -e fake-gh-token-test -e "$GITHUB_SERVER_TOKEN" "$TEST_LOG" && fail "the token reached a command line"
jq -e '.repos == [{slug: "o/r", base: "main", setup: ["npm ci"], test: [], timeout_min: 60, enabled: true}]' "$SRC" >/dev/null \
  || fail "the entry is not the default one: $(cat "$SRC")"
[[ "$(stat -c '%a %U' "$SRC")" == "600 $(id -un)" ]] || fail "the admin's file changed hands or mode: $(stat -c '%a %U' "$SRC")"
[[ "$("$CLI" repos list)" == $'REPO  PROJECT  BASE  ENABLED\no/r   -        main  yes' ]] || fail "repos list: $("$CLI" repos list)"
"$CLI" config validate >/dev/null || fail "config validate after repos add"
"$CLI" repos remove o/r --yes | grep -qx 'removed o/r' || fail "repos remove"
cmp -s "$SRC" "$ROOT/repos-before.json" || fail "add then remove did not give back the same bytes"
if out=$("$CLI" repos add 'o/x' --base dev --bogus 2>&1); then fail "an unknown option was accepted"; fi
grep -q 'usage: abox repos add' <<<"$out" || fail "the unknown option is not a usage error: $out"
cmp -s "$SRC" "$ROOT/repos-before.json" || fail "a refused add changed the file"
[[ ! -e "$ROOT/opt/abox/lib/repos.sh" ]] || fail "lib/repos.sh was installed"
ok "add (asked through the repo host), list, validate, remove; the file keeps its owner, mode and bytes; no token in argv"

echo "cli tests passed"
