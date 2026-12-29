#!/usr/bin/env bash
# End-to-end sandbox: install, reinstall, status/doctor, uninstall, uninstall again, on a temporary root with stubbed
# useradd/userdel/getent/systemctl/loginctl.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-install-test.XXXXXX)
export ABOX_ROOT="$ROOT"
export ABOX_TEST=1
export ABOX_TEST_PATH="$STUBS"
export TEST_LOG="$ROOT/test.log"
export DPKG_STATE="$ROOT/dpkg-state" # what apt installed stays installed (an extension's packages: a second install converges nothing)
export PATH="$STUBS:$PATH"
trap 'rm -rf "$ROOT"' EXIT

ADMIN=tester
ADMIN_HOME="$ROOT/home/$ADMIN"
HOME="$ADMIN_HOME"          # the CLI resolves the invoking admin from here
ABOX_HOME="$ROOT/home/abox"
ABOX_TREE="$ROOT/opt/abox"
ABOX_ETC="$ROOT/etc/abox"
ABOX_LOG="$ROOT/var/log/abox"
ABOX_STATE="$ROOT/var/lib/abox"
ADMIN_CONFIG="$ADMIN_HOME/.abox/config.json"
mkdir -p "$ADMIN_HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\n%s:x:1000:1000::%s:/bin/bash\n' "$ADMIN" "$ADMIN_HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\n%s:x:1000:\n' "$ADMIN" > "$ROOT/etc/group"

export HOME ABOX_ADMIN_USER="$ADMIN"

SECRET_FILE="$ROOT/test-secrets.env"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$SECRET_FILE"
export SECRET_FILE

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

admin_home_snapshot() {
  ( cd "$ADMIN_HOME" && find . -mindepth 1 -maxdepth 3 ! -path './.abox*' -printf '%P|%y\n' | sort )
}

echo "== --check changes nothing"
admin_before=$(admin_home_snapshot)
out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" --check)
grep -q '\[plan\]' <<<"$out" || fail "--check printed no plan items"
grep -q '0 failure(s)' <<<"$out" || fail "--check reported a failure"
missing "$ABOX_LOG"
missing "$ABOX_ETC"
missing "$ABOX_TREE"
missing "$ADMIN_CONFIG"
if getent passwd abox >/dev/null 2>&1; then fail "--check created the service account"; fi
[[ "$admin_before" == "$(admin_home_snapshot)" ]] || fail "--check wrote into the admin home"
ok "--check is side-effect free and reports the plan"



echo "== the admin's own gh login does not block the install"
# abox never reads the admin's gh store: a login there must not stop an install or an upgrade.
mkdir -p "$ADMIN_HOME/.config/gh"
cat > "$ADMIN_HOME/.config/gh/hosts.yml" <<'EOF'
github.com:
    user: tester
    oauth_token: fake-oauth-token-must-not-leak
EOF
out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" --check 2>&1) \
  || { echo "$out"; fail "--check refused an admin whose own gh is logged in"; }
if grep -q 'contains an OAuth token' <<<"$out"; then fail "preflight judged the admin's own gh login"; fi
if grep -q 'fake-oauth-token-must-not-leak' <<<"$out"; then
  fail "preflight printed the stored OAuth token"
fi
rm -rf "$ADMIN_HOME/.config"
ok "the admin's own gh login is not judged"

echo "== a gh login in the service account's home fails preflight before any mutation"
# `gh` is one of the agents' tools: a login in the service account's home would hand them a code-host credential.
mkdir -p "$ABOX_HOME/.config/gh"
cat > "$ABOX_HOME/.config/gh/hosts.yml" <<'EOF'
github.com:
    user: tester
    oauth_token: fake-oauth-token-must-not-leak
EOF
if out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" --check 2>&1); then
  fail "--check accepted a gh hosts.yml with an OAuth token in the service home"
fi
grep -q 'code-host login' <<<"$out" || { echo "$out"; fail "preflight did not name the code-host login"; }
grep -q 'gh auth logout --hostname github.com' <<<"$out" \
  || fail "preflight did not say how to remove the token"
if grep -q 'fake-oauth-token-must-not-leak' <<<"$out"; then
  fail "preflight printed the stored OAuth token"
fi
if out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" \
      $(bash "$REPO/tests/lib/credential-args.sh" "$SECRET_FILE") 2>&1); then
  fail "install accepted a gh hosts.yml with an OAuth token in the service home"
fi
grep -q 'preflight failed' <<<"$out" || fail "the install did not attribute the stop to preflight"
missing "$ABOX_LOG"
missing "$ABOX_ETC"
missing "$ABOX_TREE"
missing "$ADMIN_CONFIG"
if getent passwd abox >/dev/null 2>&1; then
  fail "the install created the service account before the policy check"
fi
ok "a service-home gh token is a preflight failure, before logs/tree/account"

echo "== a token-free gh store passes and an unreadable store warns"
cat > "$ABOX_HOME/.config/gh/hosts.yml" <<'EOF'
github.com:
    user: tester
EOF
out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" --check 2>&1) \
  || { echo "$out"; fail "preflight rejected a token-free gh store"; }
grep -q 'has no OAuth token' <<<"$out" || fail "the token-free store was not reported"
if (( EUID != 0 )); then
  chmod 000 "$ABOX_HOME/.config/gh/hosts.yml"
  out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" --check 2>&1) \
    || { echo "$out"; fail "an unreadable gh store was treated as a failure"; }
  grep -q 'is not readable' <<<"$out" || fail "the unreadable store was not reported as a warning"
fi
rm -rf "$ABOX_HOME" "$ADMIN_HOME/.config"
ok "token-free passes and unreadable only warns"

echo "== install"
# -v: the whole log on the output (quiet, the steps and a summary)
out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" -v $(bash "$REPO/tests/lib/credential-args.sh" "$SECRET_FILE") 2>&1) \
  || { echo "$out" | tail -50; fail "the install failed"; }
grep -q 'abox install complete' <<<"$out" || fail "install did not print its completion summary"
grep -q 'preflight:' <<<"$out" || fail "preflight did not run"
grep -q '0 failure(s)' <<<"$out" || { echo "$out" | tail -30; fail "final doctor found failures"; }
grep -q 'no repositories are configured' <<<"$out" \
  || fail "a fresh install with no repositories did not say the daemon stays paused"
exists "$ABOX_TREE/bin/abox"
missing "$ABOX_TREE/lib"
exists "$ABOX_TREE/runner/src/agentd.ts"
exists "$ABOX_TREE/config/prompts/triage.md"
exists "$ABOX_TREE/config/prompts/build.md"
exists "$ABOX_TREE/config/prompts/correct.md"
[[ "$(stat -c %a "$ABOX_TREE/config/prompts/correct.md")" == "644" ]] || fail "correct.md is not 0644 (the config copy: go-w)"
exists "$ABOX_TREE/VERSION"
exists "$ROOT/usr/local/bin/abox"
[[ "$(readlink "$ROOT/usr/local/bin/abox")" == "$ABOX_TREE/bin/abox" ]] || fail "CLI symlink is wrong"
exists "$ABOX_ETC/instance.json"
exists "$ABOX_ETC/config.json"
exists "$ADMIN_CONFIG"
exists "$ABOX_LOG/latest.log"
[[ "$(stat -c %a "$ADMIN_CONFIG")" == "600" ]] || fail "admin config is not 0600"
getent passwd abox >/dev/null || fail "service account was not created"
grep -q 'abox-service-account' "$ROOT/etc/passwd" || fail "service account has no marker"
ok "foundation installed"

echo "== services and credentials"
# the harness is the opencode extension (the installer's default), its unit written from its manifest
exists "$ROOT/etc/systemd/system/abox-opencode.service"
exists "$ROOT/etc/systemd/system/abox-agentd.service"
for unit in abox-agentd.service abox-web.service; do
  grep -qx 'WantedBy=multi-user.target' "$ROOT/etc/systemd/system/$unit" \
    || fail "$unit has no [Install] section, so systemctl enable is a no-op"
done
# the harness starts on use: its service has no [Install], its socket is enabled and listens
! grep -q '^\[Install\]' "$ROOT/etc/systemd/system/abox-opencode.service" \
  || fail "abox-opencode.service has an [Install] section: the harness would start at boot, not on use"
grep -qx 'WantedBy=sockets.target' "$ROOT/etc/systemd/system/abox-opencode-agent-harness-1.socket" \
  || fail "the harness's socket has no [Install] section, so nothing starts the harness on use"
grep -qE 'systemctl enable .*abox-opencode-agent-harness-1\.socket' "$TEST_LOG" \
  || fail "the install did not enable the harness's socket"
grep -q '^# Written by abox from extension opencode' "$ROOT/etc/systemd/system/abox-opencode.service" \
  || fail "abox-opencode.service is not the opencode extension's unit"
exists "$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred"
exists "$ABOX_TREE/opencode/bin/opencode"
jq -e '.extensions.opencode.status == "installed"' "$ABOX_ETC/instance.json" >/dev/null \
  || fail "the harness (the opencode extension) is not installed"
jq -e '.units | index("abox-agentd.service") and index("abox-web.service") and index("abox-opencode.service")' \
  "$ABOX_ETC/instance.json" >/dev/null || fail "units $(jq -c .units "$ABOX_ETC/instance.json"): a service unit is not recorded"
exists "$ROOT/etc/systemd/system/abox-web.service"
web_start=$(grep -n 'systemctl.*restart abox-web.service' "$TEST_LOG" | head -n 1 | cut -d: -f1)
[[ -n "$web_start" ]] || fail "the web unit was not started"
server_start=$(grep -n 'systemctl.*start abox-opencode.service' "$TEST_LOG" | head -n 1 | cut -d: -f1)
daemon_start=$(grep -n 'systemctl.*restart abox-agentd.service' "$TEST_LOG" | head -n 1 | cut -d: -f1)
[[ -n "$server_start" && -n "$daemon_start" ]] || fail "the harness or the daemon was not started"
status_out=$("$ABOX_TREE/bin/abox" status -v)
grep -q 'abox-opencode.service' <<<"$status_out" || fail "status does not show the server unit"
grep -q 'abox-agentd.service' <<<"$status_out" || fail "status does not show the daemon unit"
grep -q 'abox-web.service' <<<"$status_out" || fail "status does not show the web unit"
(( daemon_start < web_start )) || fail "the web UI was started before the daemon"
ok "the harness and the daemon are installed and started, the password is sealed"

echo "== admin home only gained ~/.abox"
[[ "$admin_before" == "$(admin_home_snapshot)" ]] \
  || { diff <(echo "$admin_before") <(admin_home_snapshot) || true; fail "install wrote outside ~/.abox"; }
ok "admin home is unchanged except ~/.abox"

echo "== manifest accuracy"
# core.units records what each unit started with: a configuration change (--repos below) changes them
inventory=$(jq -S 'del(.updated_at, .core.units)' "$ABOX_ETC/instance.json")
while IFS= read -r path; do
  [[ -n "$path" ]] || continue
  exists "$path"
done < <(jq -r '.paths[].path' "$ABOX_ETC/instance.json")
while IFS= read -r path; do
  [[ -n "$path" ]] || continue
  exists "$path"
done < <(jq -r '.files[].path' "$ABOX_ETC/instance.json")
jq -e '.schema == "abox/instance@1" and .schema_version == 1' "$ABOX_ETC/instance.json" >/dev/null \
  || fail "instance manifest schema is wrong"
jq -e --arg tree "$ABOX_TREE" '.paths[] | select(.path == $tree)' "$ABOX_ETC/instance.json" >/dev/null \
  || fail "tool tree is not recorded"
jq -e --arg file "$ROOT/usr/local/bin/abox" '.files[] | select(.path == $file)' "$ABOX_ETC/instance.json" >/dev/null \
  || fail "CLI symlink is not recorded"
ok "every recorded object exists and the manifest is valid"

echo "== no library is installed"
missing "$ABOX_TREE/lib"
ok "the tree holds the binary and no library"

echo "== config show/validate"
"$ABOX_TREE/bin/abox" config validate >/dev/null || fail "config validate failed"
"$ABOX_TREE/bin/abox" config show | jq -e '.repos == []' >/dev/null || fail "skeleton repos is not empty"
status_out=$("$ABOX_TREE/bin/abox" status -v)
grep -q 'Account:' <<<"$status_out" || fail "status has no account line"
ok "config skeleton is valid and empty"

echo "== a tree with no binary of its release is refused before any check"
nobin="$ROOT/src-nobin"
rsync -a --exclude node_modules --exclude /dist --exclude .git "$REPO/" "$nobin/"
printf '9.9.9-test\n' > "$nobin/VERSION"
if out=$(bash "$nobin/install.sh" --admin-user "$ADMIN" --check 2>&1); then
  echo "$out"
  fail "a tree with no binary of its release passed --check"
fi
grep -qF "no abox binary for linux/" <<<"$out" && grep -qF "/dist (abox-testhooks_9.9.9-test_linux_" <<<"$out" \
  || { echo "$out"; fail "the bootstrap did not name the missing binary"; }
grep -q 'preflight' <<<"$out" && { echo "$out"; fail "a check ran without the release's binary"; }
rm -rf "$nobin"
ok "the bootstrap names the missing binary and nothing runs"

echo "== --repos validates and stores (agentd clones each repository at its first run)"
out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" $(bash "$REPO/tests/lib/credential-args.sh" "$SECRET_FILE") --repos o/r,o/r2 2>&1) \
  || { echo "$out" | tail -30; fail "install --repos failed"; }
plain=$(sed -e 's/\x1b\[[0-9;]*m//g' <<<"$out")
! grep -q '^== abox binary' <<<"$plain" || fail "the install says an empty abox binary step"
jq -e '.repos | length == 2' "$ADMIN_CONFIG" >/dev/null || fail "--repos was not stored"
jq -e '.repos[0].timeout_min == 60 and .repos[0].enabled == true' "$ADMIN_CONFIG" >/dev/null \
  || fail "repo defaults are missing"
[[ ! -e "$ABOX_HOME/repos/o__r.git" && ! -e "$ABOX_HOME/repos/o__r2.git" ]] \
  || fail "the install cloned a repository (agentd clones it at its first run)"
ok "install --repos validates and stores defaults, and clones nothing"

echo "== a reinstall with --repos keeps existing repo settings"
jq '.repos[0].test = ["test", "-d", ".git"]' "$ADMIN_CONFIG" > "$ADMIN_CONFIG.tmp" \
  && mv "$ADMIN_CONFIG.tmp" "$ADMIN_CONFIG"
bash "$REPO/install.sh" --admin-user "$ADMIN" $(bash "$REPO/tests/lib/credential-args.sh" "$SECRET_FILE") --repos o/r,o/r2 >/dev/null 2>&1 \
  || fail "install --repos failed on a reinstall"
jq -e '.repos[] | select(.slug == "o/r") | .test == ["test", "-d", ".git"]' "$ADMIN_CONFIG" >/dev/null \
  || fail "a reinstall reset the repo's test command"
jq -e '.repos | length == 2' "$ADMIN_CONFIG" >/dev/null || fail "a reinstall duplicated the repos"
ok "a reinstall merges repos instead of resetting them"

echo "== second install adds nothing to the inventory"
before=$(jq -S 'del(.updated_at)' "$ABOX_ETC/instance.json")
out=$(bash "$REPO/install.sh" --admin-user "$ADMIN" -v $(bash "$REPO/tests/lib/credential-args.sh" "$SECRET_FILE") 2>&1) \
  || { echo "$out" | tail -30; fail "second install failed"; }
if grep -q 'no repositories are configured' <<<"$out"; then
  fail "an install that keeps configured repositories said none were configured"
fi
[[ "$inventory" == "$(jq -S 'del(.updated_at, .core.units)' "$ABOX_ETC/instance.json")" ]] \
  || { diff <(echo "$inventory") <(jq -S 'del(.updated_at, .core.units)' "$ABOX_ETC/instance.json") || true
       fail "second install changed the inventory"; }
# the same configuration again: no unit's record changes (nothing restarted for an input that did not change)
[[ "$before" == "$(jq -S 'del(.updated_at)' "$ABOX_ETC/instance.json")" ]] \
  || { diff <(echo "$before") <(jq -S 'del(.updated_at)' "$ABOX_ETC/instance.json") || true
       fail "second install changed the core's unit records"; }
ok "second install is idempotent"

echo "== the uninstall bootstrap runs its tree's binary, else the installed one of its release"
boot=$(mktemp -d /tmp/abox-boot.XXXXXX)
cp "$REPO/uninstall.sh" "$REPO/VERSION" "$boot/"
out=$(sh "$boot/uninstall.sh" --dry-run 2>&1) || { echo "$out" >&2; fail "the bootstrap without dist/ did not run the installed binary"; }
grep -q 'Uninstall plan' <<<"$out" || fail "the bootstrap's dry run printed no plan"
printf '9.9.9-other\n' > "$boot/VERSION"
if out=$(sh "$boot/uninstall.sh" --dry-run 2>&1); then fail "the bootstrap ran a binary of another release"; fi
grep -q 'no abox binary of abox 9.9.9-other' <<<"$out" || fail "the bootstrap's refusal: $out"
rm -rf "$boot"
exists "$ABOX_ETC/instance.json"
ok "the tree's binary, else the installed one of the same release, else a refusal"

echo "== uninstall --dry-run changes nothing"
out=$(bash "$REPO/uninstall.sh" --dry-run -v)
exists "$ABOX_TREE"
exists "$ABOX_ETC/instance.json"
grep -q 'Uninstall plan' <<<"$out" || fail "dry run printed no plan"
grep -q 'would remove' <<<"$out" || fail "dry run -v listed no removal"
grep -q 'would: userdel --remove abox' <<<"$out" || fail "dry run did not plan account removal"
grep -q 'kept logs at' <<<"$out" || fail "dry run did not keep logs"
ok "uninstall dry run changes nothing"

echo "== uninstall"
bash "$REPO/uninstall.sh" --yes >/dev/null
missing "$ABOX_TREE"
missing "$ABOX_ETC"
missing "$ROOT/usr/local/bin/abox"
missing "$ROOT/run/abox"
missing "$ABOX_HOME"
missing "$ROOT/etc/systemd/system/abox-opencode.service"
missing "$ROOT/etc/systemd/system/abox-agentd.service"
missing "$ROOT/etc/systemd/system/abox-web.service"
grep -q 'systemctl disable --now abox-web.service' "$TEST_LOG" || fail "uninstall did not stop the web unit"
if getent passwd abox >/dev/null 2>&1; then fail "service account survived uninstall"; fi
exists "$ADMIN_CONFIG"
exists "$ABOX_LOG/latest.log"
exists "$ABOX_STATE/retained.json"
jq -e --arg p "$ABOX_LOG" '.paths | index($p)' "$ABOX_STATE/retained.json" >/dev/null \
  || fail "logs are not recorded as retained"
# the github extension's token is kept with its data (its journal's purge entries), as ext remove keeps it
exists "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
missing "$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred"
ok "app artifacts removed; logs and admin config retained"

echo "== second uninstall is a no-op"
out=$(bash "$REPO/uninstall.sh")
grep -q 'not installed' <<<"$out" || fail "second uninstall did not report a no-op"
ok "second uninstall exits 0"

echo "== purge-retained"
out=$(bash "$REPO/uninstall.sh" --purge-retained --dry-run)
[[ -n "$out" ]] || fail "the checkout alias did not print the retained plan"
bash "$REPO/uninstall.sh" --purge-retained >/dev/null
missing "$ABOX_LOG"
missing "$ABOX_STATE/retained.json"
missing "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
ok "purge-retained (CLI and checkout alias) removed the retained logs and the kept token"

echo "phase-1 install/uninstall tests passed"
