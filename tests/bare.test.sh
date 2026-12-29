#!/usr/bin/env bash
# The bare core: installed with --harness none --ext none and no credential, abox still works with
# minimal function and says what to add: no extension's unit, no harness, no server credential, no admin tree; the
# doctor warns (never fails); status names what is missing, also while paused; ext list offers the catalog; a model is
# refused; a repository is added with base main. Then the person adds a harness and a repo host, and the box is healthy.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-bare-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" HOME="$ROOT/home/tester" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
UNITS="$ROOT/etc/systemd/system"
CREDS="$ROOT/etc/credstore.encrypted"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

echo "== install with no harness, no extension and no credential"
if ! bash "$REPO/install.sh" --admin-user tester --harness none --ext none > "$ROOT/install.log" 2>&1; then
  tail -30 "$ROOT/install.log" >&2
  fail "the bare install failed"
fi
CLI="$ROOT/opt/abox/bin/abox"
# no unit of any extension in the catalog (a harness's included), no server credential, no admin tree
for manifest in "$REPO"/extensions/*/extension.json; do
  id=$(basename "$(dirname "$manifest")")
  if compgen -G "$UNITS/abox-$id*" > /dev/null; then
    fail "the bare box has a unit of $id: $(cd "$UNITS" && ls abox-"$id"*)"
  fi
done
if compgen -G "$CREDS/*server-password*" > /dev/null; then fail "the bare box has a server credential"; fi
missing "$HOME/.abox/opencode" "$ROOT/etc/abox/opencode-admin"
for config in "$ROOT/etc/abox/config.json" "$HOME/.abox/config.json"; do
  jq -e '(.extensions // {}) == {}' "$config" > /dev/null || fail "$config names an extension: $(jq -c .extensions "$config")"
done
exists "$UNITS/abox-agentd.service" "$UNITS/abox-web.service"
ok "no extension's unit, no harness, no server credential, no admin tree; agentd and the web are installed"

echo "== the doctor warns and names the providers, never fails"
out=$("$CLI" doctor) || { echo "$out"; fail "the doctor exited non-zero on the bare box"; }
grep -q '0 failure(s)' <<<"$out" || { echo "$out"; fail "the doctor failed on the bare box"; }
grep -qF '[warn] harness — This box has no harness, so no work starts. Run sudo abox ext add claude-code or sudo abox ext add opencode to add one' <<<"$out" \
  || { echo "$out"; fail "the doctor's harness row is not the warning that names the providers"; }
grep -qF '[warn] repo host — This box has no repo host, so no work starts. Run sudo abox ext add github to add one' <<<"$out" \
  || { echo "$out"; fail "the doctor's repo host row is not the warning that names github"; }
! grep -q 'model set' <<<"$out" || { echo "$out"; fail "the doctor says to set a model on a box with no harness"; }
ok "the doctor: 0 failures, the harness and repo host rows are warnings naming what to add"

echo "== status names what is missing, also while paused"
needs_said() { # $1: the case
  local text json
  text=$("$CLI" status) || fail "$1: status failed"
  grep -F 'This box has no harness, so no work starts. Run sudo abox ext add claude-code or sudo abox ext add opencode to add one' <<<"$text" | grep -q '!' \
    || { echo "$text"; fail "$1: status does not name the missing harness on a ! line"; }
  grep -F 'This box has no repo host, so no work starts. Run sudo abox ext add github to add one' <<<"$text" | grep -q '!' \
    || { echo "$text"; fail "$1: status does not name the missing repo host on a ! line"; }
  # no harness, no place for a model: nothing says to set one, which model set refuses
  ! grep -q 'model set' <<<"$text" || { echo "$text"; fail "$1: status says to set a model on a box with no harness"; }
  json=$("$CLI" status --json) || fail "$1: status --json failed"
  jq -e '[.needs[] | {contract, providers}] == [{"contract":"agent-harness@1","providers":["claude-code","opencode"]},{"contract":"repo-host@1","providers":["github"]}]' <<<"$json" > /dev/null \
    || { echo "$json"; fail "$1: status --json's needs are not the harness and the repo host with their providers"; }
}
was_paused=false
[[ ! -e "$ROOT/etc/abox/STANDBY" ]] || was_paused=true
rm -f "$ROOT/etc/abox/STANDBY"
needs_said "not paused"
touch "$ROOT/etc/abox/STANDBY"
needs_said "paused"
grep -q 'standby' <<<"$("$CLI" status)" || fail "the status of a box on standby does not say standby"
$was_paused || rm -f "$ROOT/etc/abox/STANDBY" # as the installer left it
ok "status and status --json name the harness and the repo host to add, running or paused"

echo "== ext list offers the catalog"
out=$("$CLI" ext list)
# each row: ID VERSION STATE ORIGIN RISK PROVIDES NAME
for row in '^opencode +.* available +.* agent-harness@1 ' '^claude-code +.* available +.* agent-harness@1 ' \
    '^github +.* available +.* repo-host@1,trigger@1 ' '^docker +.* available '; do
  grep -qE "$row" <<<"$out" || { echo "$out"; fail "ext list has no row $row"; }
done
if grep -E '^(claude-code|docker|github|hindsight|mise|opencode) ' <<<"$out" | grep -vqE '^[^ ]+ +[^ ]+ +available '; then
  echo "$out"; fail "ext list shows a catalog extension that is not available on the bare box"
fi
ok "ext list: the catalog available, with what each provides"

echo "== a model is refused, nothing written"
before=$(cat "$HOME/.abox/config.json" "$ROOT/etc/abox/config.json" | sha256sum)
if out=$("$CLI" model set default deepseek/deepseek-flash 2>&1); then fail "a model was set on a box with no harness: $out"; fi
grep -qF 'This box has no harness, so no model can be set. Run sudo abox ext add' <<<"$out" \
  || fail "the refusal does not name ext add: $out"
grep -qF 'sudo abox ext add opencode' <<<"$out" || fail "the refusal does not name opencode: $out"
[[ "$(cat "$HOME/.abox/config.json" "$ROOT/etc/abox/config.json" | sha256sum)" == "$before" ]] || fail "the refused model set wrote a configuration"
ok "model set: refused, naming ext add, nothing written"

echo "== a repository is added with base main and the warning"
out=$("$CLI" repos add o/r --yes 2>&1) || { echo "$out"; fail "repos add failed on the bare box"; }
grep -qF 'added o/r (base main)' <<<"$out" || fail "repos add did not add o/r with base main: $out"
grep -qF 'his box has no repo host. Run sudo abox ext add github to add one' <<<"$out" || fail "repos add did not warn that no repo host is installed: $out"
jq -e '.repos | map(select(.slug == "o/r" and .base == "main")) | length == 1' "$HOME/.abox/config.json" > /dev/null \
  || fail "o/r is not in the admin's configuration with base main"
ok "repos add: base main, the warning names github"

echo "== the person adds a harness and a repo host (the box stays paused: no model key)"
"$CLI" ext add opencode --yes > "$ROOT/add-opencode.log" 2>&1 || { tail -30 "$ROOT/add-opencode.log" >&2; fail "ext add opencode failed"; }
exists "$UNITS/abox-opencode.service" "$CREDS/abox-opencode-server-password.cred"
"$CLI" ext add github --set auth=token --yes > "$ROOT/add-github.log" 2>&1 || { tail -30 "$ROOT/add-github.log" >&2; fail "ext add github failed"; }
# the token is tested before it is sealed (sudo abox github token): against the suites' fake GitHub API
. "$REPO/tests/lib/github-server.sh"
github_server_env || fail "the fake GitHub API did not start"
printf 'fake-gh-token-test\n' > "$ROOT/gh.token" && chmod 600 "$ROOT/gh.token"
ABOX_GITHUB_API="http://127.0.0.1:$(cat "$GITHUB_SERVER_DIR/port")" "$CLI" github token --token-file "$ROOT/gh.token" > "$ROOT/auth.log" 2>&1 \
  || { tail -30 "$ROOT/auth.log" >&2; fail "github token failed"; }
exists "$UNITS/abox-github.service" "$UNITS/abox-github-repo-host-1.socket" "$UNITS/abox-github-trigger-1.socket"
# the stub systemd starts no service: the github extension's own server listens on its two sockets, as its unit would
github_server_start "$ROOT/run/abox-svc/trigger-1/github.sock" "$ROOT/run/abox-svc/repo-host-1/github.sock" \
  || fail "the github extension's server did not listen"
out=$("$CLI" doctor) || { echo "$out"; fail "the doctor exited non-zero after the adds"; }
grep -q '0 failure(s)' <<<"$out" || { echo "$out"; fail "the doctor failed after adding a harness and a repo host"; }
if grep -qF 'This box has no harness' <<<"$out" || grep -qF 'This box has no repo host' <<<"$out" || grep -qF 'its socket is not there' <<<"$out"; then
  echo "$out"; fail "the doctor still says something is missing"
fi
grep -q '"needs"' <<<"$("$CLI" status --json)" && fail "status --json still has needs after the adds"
ok "ext add opencode and github: the harness unit and the repo host's sockets appear, the doctor has no failure"

echo "bare tests passed"
