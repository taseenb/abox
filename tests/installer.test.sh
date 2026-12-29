#!/usr/bin/env bash
# Account and uninstall edge cases: generated names, marker proof, keep/purge precedence.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
export ABOX_TEST=1
export ABOX_TEST_PATH="$STUBS"
export PATH="$STUBS:$PATH"
export ABOX_ADMIN_USER=tester
ROOTS=()
cleanup() { rm -rf "${ROOTS[@]}"; }
trap cleanup EXIT

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

new_root() {
  local root admin_home
  root=$(mktemp -d /tmp/abox-account-test.XXXXXX)
  ROOTS+=("$root")
  export ABOX_ROOT="$root"
  export TEST_LOG="$root/test.log"
  admin_home="$root/home/tester"
  export HOME="$admin_home"
  mkdir -p "$admin_home" "$root/etc"
  printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$admin_home" \
    > "$root/etc/passwd"
  printf 'root:x:0:\ntester:x:1000:\n' > "$root/etc/group"
  printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$root/test-secrets.env"
  ROOT=$root
  ABOX_HOME="$root/home/abox"
  ADMIN_HOME="$admin_home"
  ADMIN_CONFIG="$admin_home/.abox/config.json"
  export ROOT ABOX_HOME ADMIN_HOME ADMIN_CONFIG
}

passwd_add() {
  printf '%s\n' "$1" >> "$ROOT/etc/passwd"
  printf '%s\n' "$2" >> "$ROOT/etc/group"
}

# A full stubbed install costs ~7 s: build a healthy installed root once and clone it at the same absolute path.
SANDBOX=""
FIXTURE=""
sandbox_env() {
  export ABOX_ROOT="$SANDBOX" TEST_LOG="$SANDBOX/test.log" HOME="$SANDBOX/home/tester"
  ROOT=$SANDBOX
  ABOX_HOME="$SANDBOX/home/abox"
  ADMIN_HOME="$SANDBOX/home/tester"
  ADMIN_CONFIG="$ADMIN_HOME/.abox/config.json"
  export ROOT ABOX_HOME ADMIN_HOME ADMIN_CONFIG
}

install_fixture() {
  local base
  base=$(mktemp -d /tmp/abox-account-fixture.XXXXXX)
  ROOTS+=("$base")
  SANDBOX="$base/sandbox"
  FIXTURE="$base/image"
  mkdir -p "$SANDBOX/home/tester" "$SANDBOX/etc"
  printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' \
    "$SANDBOX/home/tester" > "$SANDBOX/etc/passwd"
  printf 'root:x:0:\ntester:x:1000:\n' > "$SANDBOX/etc/group"
  printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' \
    > "$SANDBOX/test-secrets.env"
  sandbox_env
  if ! bash "$REPO/install.sh" --admin-user tester \
        $(bash "$REPO/tests/lib/credential-args.sh" "$SANDBOX/test-secrets.env") >/dev/null 2>&1; then
    fail "could not build the installed-sandbox fixture"
  fi
  cp -a "$SANDBOX" "$FIXTURE"
}

use_fixture() {
  [[ -d "$FIXTURE" ]] || install_fixture
  rm -rf "$SANDBOX"
  cp -a "$FIXTURE" "$SANDBOX"
  : > "$SANDBOX/test.log"
  sandbox_env
}


echo "== a pre-existing unmarked abox account is never adopted"
new_root
passwd_add 'abox:x:1001:1001:somebody else:/home/abox:/bin/bash' 'abox:x:1001:'
if ! bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install.log" 2>&1; then
  tail -30 "$ROOT/install.log" >&2
  fail "install failed"
fi
name=$(jq -r '.account.name' "$ROOT/etc/abox/instance.json")
[[ "$name" == "abox-2" ]] || fail "expected abox-2, got $name"
getent passwd abox-2 | grep -q 'abox-service-account' || fail "abox-2 has no marker"
getent passwd abox | grep -q 'somebody else' || fail "the unmarked account was modified"
if ! bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install2.log" 2>&1; then
  tail -30 "$ROOT/install2.log" >&2
  fail "reinstall failed"
fi
[[ "$(jq -r '.account.name' "$ROOT/etc/abox/instance.json")" == "abox-2" ]] \
  || fail "reinstall did not reuse abox-2"
ok "collision uses abox-2 and is stable across reinstalls"

echo "== --keep-account keeps only the account"
bash "$REPO/uninstall.sh" --keep-account >/dev/null
missing "$ROOT/opt/abox"
getent passwd abox-2 >/dev/null || fail "--keep-account removed the account"
exists "$ROOT/home/abox-2/workspace"
ok "--keep-account retains the account and home, removes the tree"

echo "== workspace removal needs confirmation or --keep-workspace"
use_fixture
AGENTS_HOME=$(jq -r '.agent_account.home' "$ROOT/etc/abox/instance.json")
mkdir -p "$AGENTS_HOME/workspace/o__r/.git"
if bash "$REPO/uninstall.sh" >/dev/null 2>&1; then
  fail "uninstall removed a workspace without confirmation"
fi
exists "$ROOT/etc/abox/instance.json"
ok "workspace clones block unconfirmed removal"
bash "$REPO/uninstall.sh" --keep-workspace "$ROOT/kept" >/dev/null
exists "$ROOT/kept/o__r/.git"
getent passwd abox >/dev/null 2>&1 && fail "account survived --keep-workspace"
ok "--keep-workspace copies clones and still removes the account"

echo "== --purge-data requires --yes; --keep-account wins over --purge-all"
use_fixture
if bash "$REPO/uninstall.sh" --purge-data >/dev/null 2>&1; then
  fail "--purge-data ran without --yes"
fi
exists "$ROOT/etc/abox/instance.json"
ok "--purge-data refuses without --yes"
bash "$REPO/uninstall.sh" --purge-all --yes --keep-account >/dev/null
getent passwd abox >/dev/null || fail "--keep-account did not win over --purge-all"
missing "$ROOT/var/log/abox"
missing "$ADMIN_CONFIG"
missing "$ROOT/var/lib/abox/retained.json"
ok "--keep-account keeps the account while --purge-all removes logs/config"


echo "== credential provenance survives uninstall --keep-credentials"
use_fixture
key=$(jq -r '.secrets.key' "$ROOT/etc/abox/instance.json")
[[ "$key" == host ]] || fail "the fixture's credentials are not sealed with the host key: $key"
bash "$REPO/uninstall.sh" --yes --keep-credentials >/dev/null
jq -e --arg k "$key" '.credential_key == $k' "$ROOT/var/lib/abox/retained.json" >/dev/null \
  || fail "the retained record has no key mode: $(cat "$ROOT/var/lib/abox/retained.json")"
if ! SECRET_KEY_MODE=tpm2 bash "$REPO/install.sh" --admin-user tester --non-interactive > "$ROOT/install2.log" 2>&1; then
  tail -30 "$ROOT/install2.log" >&2
  fail "reinstall failed"
fi
jq -e --arg k "$key" '.secrets.key == $k' "$ROOT/etc/abox/instance.json" >/dev/null \
  || { cat "$ROOT/var/lib/abox/retained.json" 2>/dev/null; grep -iE 'password|seal|credential|opencode' "$ROOT/install2.log" | head -30; fail "the reinstall did not record the kept credentials' key mode: $(jq -c .secrets "$ROOT/etc/abox/instance.json")"; }
out=$("$ROOT/opt/abox/bin/abox" doctor 2>&1 || true)
grep -qE "credential sealing +— key mode $key(\.| \(|\$)" <<<"$out" \
  || { grep -i "sealing" <<<"$out"; fail "the doctor does not say the kept credentials' key mode"; }
provenance() {
  jq -r --arg n "$1" '.secrets.items[]? | select(.name == $n) | .provenance' \
    "$ROOT/etc/abox/instance.json"
}
for cred in github_token provider_deepseek opencode_server_password; do
  [[ "$(provenance "$cred")" == "created" ]] \
    || fail "$cred was not re-recorded as created after --keep-credentials"
done
ok "kept credentials keep their provenance and their key mode across a reinstall that seals nothing"

echo "== a default uninstall can still remove them"
bash "$REPO/uninstall.sh" --yes >/dev/null
grep -q 'systemctl reset-failed abox-\*' "$TEST_LOG" \
  || fail "a removed unit was left behind as a failed entry"
# the github token stays with its data; --purge-data or --purge-retained removes it
exists "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
missing "$ROOT/etc/credstore.encrypted/abox-provider-deepseek.cred"
missing "$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred"
ok "reinstalled credentials are removable"

echo "== an install waits for apt or dpkg before it changes anything"
# a holder of the dpkg frontend lock for three seconds: the install names it, then goes on once it is free
use_fixture
mkdir -p "$ROOT/var/lib/dpkg"
rm -f "$ROOT/lock.held"
python3 - "$ROOT/var/lib/dpkg/lock-frontend" "$ROOT/lock.held" <<'PY' &
import fcntl, sys, time
f = open(sys.argv[1], "a+")
fcntl.lockf(f, fcntl.LOCK_EX)
open(sys.argv[2], "w").close()
time.sleep(3)
PY
holder=$!
for _ in $(seq 1 50); do [[ -e "$ROOT/lock.held" ]] && break; sleep 0.1; done
[[ -e "$ROOT/lock.held" ]] || fail "the lock holder did not take the lock"
if ! bash "$REPO/install.sh" --admin-user tester -v $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install-apt.log" 2>&1; then
  tail -30 "$ROOT/install-apt.log" >&2
  fail "the install did not go on once apt was done"
fi
wait "$holder" || true
grep -qF "waiting for apt or dpkg to finish ($ROOT/var/lib/dpkg/lock-frontend is held by python3 (pid $holder))" "$ROOT/install-apt.log" \
  || { head -40 "$ROOT/install-apt.log" >&2; fail "the install did not say who holds the lock"; }
order=$(grep -nE 'preflight passed|waiting for apt or dpkg|apt and dpkg are done|^== instance manifest' "$ROOT/install-apt.log" | cut -d: -f2-)
[[ "$order" == *"preflight passed"*"waiting for apt or dpkg"*"apt and dpkg are done"*"== instance manifest"* ]] \
  || fail "the wait is not between the preflight and the first change: $order"
ok "the install waits for a held apt lock after its preflight, says who holds it, and goes on once it is free"

echo "== package provenance survives a reinstall"
use_fixture
bash "$REPO/uninstall.sh" --yes --keep-credentials >/dev/null
jq -e '.packages[] | select(.name == "rsync" and .provenance == "created")' \
  "$ROOT/var/lib/abox/retained.json" >/dev/null \
  || fail "retained state did not remember the created base package"
if ! DPKG_INSTALLED=rsync bash "$REPO/install.sh" --admin-user tester \
      $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install2.log" 2>&1; then
  tail -30 "$ROOT/install2.log" >&2
  fail "reinstall failed"
fi
jq -e '.packages[] | select(.name == "rsync" and .provenance == "created")' \
  "$ROOT/etc/abox/instance.json" >/dev/null \
  || fail "a reinstall downgraded a created package to pre-existing"
ok "package provenance is kept across a reinstall"
PURGE_BIN="$ROOT/purge-bin"
mkdir -p "$PURGE_BIN"
cp "$(command -v rsync)" "$PURGE_BIN/rsync"
if ! APT_BIN_DIR="$PURGE_BIN" PATH="$PURGE_BIN:$PATH" \
      bash "$REPO/uninstall.sh" --yes --purge-packages > "$ROOT/uninstall-purge.log" 2>&1; then
  tail -30 "$ROOT/uninstall-purge.log" >&2
  fail "--purge-packages failed when it removed rsync"
fi
grep -q 'apt-get remove -y rsync' "$TEST_LOG" || fail "--purge-packages did not remove the created package"
missing "$PURGE_BIN/rsync"
exists "$ROOT/var/lib/abox/retained.json"
ok "--purge-packages removes a created base package and writes the retained record"

echo "== --purge-packages removes the Docker packages abox created, never an adopted engine"
docker_records() {
  use_fixture
  inst="$ROOT/etc/abox/instance.json"
  jq --arg src "$ROOT/etc/apt/sources.list.d/docker.list" \
    '.packages += [{name:"docker-ce",provenance:"created"},
                    {name:"containerd.io",provenance:"created"},
                    {name:"docker.io",provenance:"pre-existing"}]
      | .apt_sources += [{path:$src,provenance:"created"}]' \
    "$inst" > "$inst.new" && mv "$inst.new" "$inst"
  mkdir -p "$ROOT/etc/apt/sources.list.d"
  printf 'deb https://download.docker.com/linux/debian nodistro stable\n' \
    > "$ROOT/etc/apt/sources.list.d/docker.list"
}
docker_records
out=$(bash "$REPO/uninstall.sh" --dry-run --purge-packages -v)
grep -q 'would: apt-get remove -y docker-ce' <<<"$out" || fail "--purge-packages did not plan the created engine's removal"
grep -q 'would: apt-get remove -y docker.io' <<<"$out" && fail "--purge-packages planned to remove an adopted engine"
out=$(bash "$REPO/uninstall.sh" --dry-run -v)
grep -q 'would keep packages:.*docker-ce' <<<"$out" || fail "an uninstall without --purge-packages did not keep the created engine"
bash "$REPO/uninstall.sh" --yes --purge-packages >/dev/null
grep -q 'apt-get remove -y docker-ce' "$TEST_LOG" || fail "--purge-packages kept the created package"
grep -q 'apt-get remove -y containerd.io' "$TEST_LOG" || fail "--purge-packages kept containerd"
grep -q 'apt-get remove -y docker.io' "$TEST_LOG" && fail "--purge-packages touched a pre-existing engine"
grep -q 'apt-get remove -y rsync' "$TEST_LOG" || fail "--purge-packages did not remove the base tool"
missing "$ROOT/etc/apt/sources.list.d/docker.list"
ok "--purge-packages removes the created Docker packages and source only"

echo "== an uninstall without --purge-packages keeps Docker, provenance included"
docker_records
bash "$REPO/uninstall.sh" --yes >/dev/null
grep -q 'apt-get remove -y docker-ce' "$TEST_LOG" && fail "an uninstall without --purge-packages removed Docker"
exists "$ROOT/etc/apt/sources.list.d/docker.list"
jq -e '.packages[] | select(.name == "docker-ce" and .provenance == "created")' \
  "$ROOT/var/lib/abox/retained.json" >/dev/null \
  || fail "the kept Docker package lost its provenance"
jq -e '.apt_sources[] | select(.path | test("docker"))' \
  "$ROOT/var/lib/abox/retained.json" >/dev/null \
  || fail "the kept Docker apt source lost its provenance"
ok "an uninstall keeps Docker and its apt source, provenance included"

echo "== the install validates with the github extension's test op and says how to replace a refused token"
new_root
if ! bash "$REPO/install.sh" --non-interactive --admin-user tester -v \
      $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install-validate.log" 2>&1; then
  tail -30 "$ROOT/install-validate.log" >&2
  fail "a token the extension's test refused stopped the install"
fi
grep -q 'sudo abox auth test github' "$ROOT/install-validate.log" || fail "the install did not run the extension's test op"
if ! grep -q 'extension github: its credentials pass the test' "$ROOT/install-validate.log"; then
  grep -Eq 'seal others \(sudo abox github (app|token), or the extension' "$ROOT/install-validate.log" \
    || fail "a token that did not pass is not said with how to replace it"
fi
grep -q 'abox install complete' "$ROOT/install-validate.log" || fail "the install did not finish"
grep -q 'fake-gh-token' "$ROOT/install-validate.log" && fail "a credential's value reached the install log"
ok "the install validates with the github extension's test op and finishes"

echo "== --check works when jq is absent"
use_fixture
NOJQ="$ROOT/no-jq-bin"
mkdir -p "$NOJQ"
for cmd in bash sh env uname id cat cut sed grep tr wc head tail awk mktemp date \
           dirname basename ls stat df install openssl tar base64 numfmt readlink; do
  src=$(command -v "$cmd" 2>/dev/null || true)
  [[ -n "$src" ]] && ln -sf "$src" "$NOJQ/$cmd"
done
if ! out=$(PATH="$NOJQ:$STUBS" bash "$REPO/install.sh" --admin-user tester --check 2>&1); then
  printf '%s\n' "$out" >&2
  fail "--check failed on a host without jq"
fi
grep -q '0 failure(s)' <<<"$out" \
  || { printf '%s\n' "$out" >&2; fail "a missing jq was reported as a failure"; }
grep -q '\[ok\]   instance manifest' <<<"$out" && grep -q '\[ok\]   deployed config' <<<"$out" \
  || { printf '%s\n' "$out" >&2; fail "the manifest and the config were not validated without jq"; }
# the word only: a random temporary name (…cKjq6N) once failed this
grep -qw 'jq' <<<"$out" && { printf '%s\n' "$out" >&2; fail "the preflight still speaks of jq"; }
ok "--check validates the JSON itself and plans no jq"

echo "== an inherited build of another release is only asked its version"
use_fixture
OTHER="$ROOT/abox-binary.other"
mkdir -p "$OTHER"
printf '#!/bin/sh\necho "$*" >> "%s/other.log"\necho "abox 0.0.1"\n' "$ROOT" > "$OTHER/abox"
chmod +x "$OTHER/abox"
if ! out=$(ABOX_BINARY_BUILT="$OTHER/abox" bash "$REPO/install.sh" --admin-user tester --check 2>&1); then
  printf '%s\n' "$out" >&2
  fail "--check failed with another release's build in ABOX_BINARY_BUILT"
fi
grep -q '\[ok\]   privileges' <<<"$out" || { printf '%s\n' "$out" >&2; fail "the checks were not printed"; }
[[ "$(sort -u "$ROOT/other.log")" == version ]] || fail "the other release's build ran more than its version: $(cat "$ROOT/other.log")"
ok "another release's build is asked its version and never run; the tree's own binary checks"

echo "== an inherited build of this release is used, and left to the parent that made it"
use_fixture
KEEP="$ROOT/abox-binary.parent"
mkdir -p "$KEEP"
real_bin=$(REPO=$REPO bash -c 'source "$REPO/tests/paths.sh" >/dev/null; printf %s "$ABOX_TEST_BIN"')
printf '#!/bin/sh\necho "$*" >> "%s/keep.log"\nexec "%s" "$@"\n' "$ROOT" "$real_bin" > "$KEEP/abox"
chmod +x "$KEEP/abox"
for run in --check --credential; do
  args=(--admin-user tester --check)
  [[ "$run" == --check ]] || args=(--admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env"))
  if ! ABOX_BINARY_BUILT="$KEEP/abox" ABOX_BINARY_BUILT_PID=1 bash "$REPO/install.sh" "${args[@]}" > "$ROOT/keep-run.log" 2>&1; then
    tail -20 "$ROOT/keep-run.log" >&2
    fail "the installer ($run) with an inherited build failed"
  fi
  [[ -f "$KEEP/abox" ]] || fail "the installer ($run) removed its parent's build"
done
[[ "$(grep -c '^install ' "$ROOT/keep.log")" == 2 ]] || fail "the inherited build was not the installer both times: $(cat "$ROOT/keep.log")"
ok "an inherited build of this release is the installer of both runs and stays its parent's"

echo "== only recorded apt drop-ins are removable"
use_fixture
inst="$ROOT/etc/abox/instance.json"
good="$ROOT/etc/apt/sources.list.d/abox-test.list"
evil="$ROOT/home/tester/not-an-apt-source.list"
mkdir -p "$(dirname "$good")"
printf 'deb https://example.invalid stable main\n' > "$good"
: > "$evil"
tmp_inst="$ROOT/instance.tmp"
jq --arg g "$good" --arg e "$evil" \
  '.apt_sources += [{path:$g, provenance:"created"}, {path:$e, provenance:"created"}]' \
  "$inst" > "$tmp_inst" && mv "$tmp_inst" "$inst"
# --purge-packages refuses an apt source outside the apt drop-in directories even if the manifest records it
out=$(bash "$REPO/uninstall.sh" --yes --purge-packages 2>&1) || { echo "$out" | tail -20 >&2; fail "the uninstall failed"; }
grep -q "the apt source $evil is not removed, because abox did not record it" <<<"$out" || fail "the outside apt source was not refused"
missing "$good"
exists "$evil"
ok "apt sources are removed only inside the recorded drop-in directories"

echo "phase-1 account/uninstall edge tests passed"
