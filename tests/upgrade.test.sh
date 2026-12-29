#!/usr/bin/env bash
# Upgrade: the dry run, preflight refusals, a rollback, the forward-only schemas, the hand-over to the target's own
# upgrader, the web UI's choice kept, a box below the update floor refused, a box of the previous release upgraded.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-upgrade-test.XXXXXX)
export ABOX_ROOT="$ROOT"
export ABOX_TEST=1
export ABOX_TEST_PATH="$STUBS"
export TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH"
trap 'rm -rf "$ROOT"' EXIT

# each release copy builds its own binary, and HOME moves below: Go's caches are pinned first
if command -v go >/dev/null 2>&1; then
  export GOCACHE="${GOCACHE:-$(go env GOCACHE)}" GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
fi

ADMIN=tester
ADMIN_HOME="$ROOT/home/$ADMIN"
export HOME="$ADMIN_HOME"
export ABOX_ADMIN_USER="$ADMIN"
ABOX_TREE="$ROOT/opt/abox"
ABOX_ETC="$ROOT/etc/abox"
ADMIN_CONFIG="$ADMIN_HOME/.abox/config.json"
U="$ROOT/etc/systemd/system"
CRED="$ROOT/etc/credstore.encrypted/abox-opencode-server-password.cred"
mkdir -p "$ADMIN_HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\n%s:x:1000:1000::%s:/bin/bash\n' "$ADMIN" "$ADMIN_HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\n%s:x:1000:\n' "$ADMIN" > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/test-secrets.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
version_of() { cat "$1/VERSION"; }
# has LABEL TEXT +FIXED|-FIXED...: TEXT holds each + and none of the -
has() {
  local label=$1 text=$2 p; shift 2
  for p; do
    case $p in
      +*) grep -qF -- "${p:1}" <<<"$text" ;;
      -*) ! grep -qF -- "${p:1}" <<<"$text" ;;
    esac || { printf '%s\n' "$text" | tail -40; fail "$label: $p"; }
  done
}
jqs() { local f=$1 q; shift; for q; do jq -e "$q" "$f" >/dev/null || fail "$f: $q"; done; }
upgrade() { "$ABOX_TREE/bin/abox" upgrade --source "$@"; }
with_binary() {
  bash "$REPO/scripts/build.sh" --testhooks --out "$1/dist" --version "$(tr -d '[:space:]' < "$1/VERSION")" >/dev/null 2>&1 \
    || fail "could not build the abox binary of $1"
}
copy() { cp -a "$1" "$2"; printf '%s\n' "$3" > "$2/VERSION"; with_binary "$2"; } # FROM DIR VERSION
gh_login() { mkdir -p "$1/.config/gh"; printf 'github.com:\n    user: tester\n    oauth_token: fake-oauth-token-must-not-leak\n' > "$1/.config/gh/hosts.yml"; }
no_web_ui() {
  rm -f "$U/abox-web.service"
  rm -rf "$ABOX_TREE/web" "$ABOX_TREE/web.prev" "$ABOX_ETC/web"
  jq 'del(.web) | .units -= ["abox-web.service"]' "$ABOX_ETC/instance.json" > "$ROOT/instance.new"
  mv -f "$ROOT/instance.new" "$ABOX_ETC/instance.json"
}

echo "== baseline install"
if ! bash "$REPO/install.sh" --admin-user "$ADMIN" $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install.log" 2>&1; then
  tail -40 "$ROOT/install.log" >&2
  fail "baseline install failed"
fi
[[ "$(version_of "$ABOX_TREE")" == "$(cat "$REPO/VERSION")" ]] || fail "unexpected baseline version"
exists "$U/abox-opencode.service" "$U/abox-agentd.service" "$CRED"

RELEASE="$ROOT/release-1"
mkdir -p "$RELEASE"
rsync -a --exclude .git --exclude node_modules --exclude /dist --exclude /tmp --exclude .DS_Store "$REPO/" "$RELEASE/"
ln -s "$REPO/runner/node_modules" "$RELEASE/runner/node_modules"
printf '0.44.91-test\n' > "$RELEASE/VERSION"
with_binary "$RELEASE"
RELEASE2="$ROOT/release-2"
copy "$RELEASE" "$RELEASE2" 0.44.92-test

echo "== a dry run changes nothing, and the admin's own gh login does not stop it"
gh_login "$ADMIN_HOME"
before=$(jq -S 'del(.updated_at)' "$ABOX_ETC/instance.json")
out=$(upgrade "$RELEASE" --dry-run 2>&1) || { echo "$out"; fail "the dry run failed (the admin's own gh login?)"; }
has "the dry run" "$out" +'upgrade plan' +0.44.91-test -fake-oauth-token-must-not-leak -'contains an OAuth token'
[[ "$(version_of "$ABOX_TREE")" == "$(cat "$REPO/VERSION")" ]] || fail "the dry run changed the tree"
[[ "$before" == "$(jq -S 'del(.updated_at)' "$ABOX_ETC/instance.json")" ]] || fail "the dry run changed the instance manifest"
missing "$ROOT/var/lib/abox/upgrades"
rm -rf "$ADMIN_HOME/.config"
ok "the plan, and nothing mutated"

echo "== a target-release policy failure stops before the snapshot"
ABOX_HOME="$ROOT/home/abox"
gh_login "$ABOX_HOME"
if out=$(upgrade "$RELEASE" 2>&1); then fail "upgrade accepted a target release whose preflight fails"; fi
has "the target preflight" "$out" +'code-host login' +'preflight failed. Nothing was changed' -fake-oauth-token-must-not-leak
[[ "$(version_of "$ABOX_TREE")" == "$(cat "$REPO/VERSION")" ]] || fail "the target preflight failure changed the tree"
missing "$ROOT/var/lib/abox/upgrades"
[[ -z "$(find "$ROOT/var/log/abox" -maxdepth 1 -name 'upgrade-*.log' 2>/dev/null)" ]] || fail "the target preflight failure wrote an upgrade log"
rm -rf "$ABOX_HOME/.config"
ok "no snapshot, log or change"

echo "== an upgrade: the server password made"
rm -f "$U/abox-opencode.service" "$CRED"
no_web_ui
model=$(jq -r '.extensions.opencode.models.default' "$ADMIN_CONFIG")
mode_before=$(stat -c '%U %a' "$ADMIN_CONFIG")
out=$(upgrade "$RELEASE" 2>&1) || { echo "$out" | tail -60; fail "upgrade failed"; }
has "the upgrade" "$out" +'The snapshot is kept for a rollback.' +'Next: sudo abox doctor' -'== '
for f in "$ADMIN_CONFIG" "$ABOX_ETC/config.json"; do jqs "$f" ".extensions.opencode.models.default == \"$model\""; done
[[ "$(stat -c '%U %a' "$ADMIN_CONFIG")" == "$mode_before" ]] || fail "the admin config lost its owner or mode"
[[ "$(version_of "$ABOX_TREE")" == "0.44.91-test" ]] || fail "the tree was not replaced"
exists "$ABOX_TREE/bin/abox" "$ABOX_ETC/instance.json" "$ADMIN_CONFIG" "$U/abox-opencode.service" "$U/abox-agentd.service" "$CRED"
jqs "$ABOX_ETC/instance.json" '.secrets.items[] | select(.name == "opencode_server_password")' \
  '.upgrades[-1].status == "ok" and .upgrades[-1].to == "0.44.91-test"' \
  '.schema_version == 1'
server_start=$(grep -nE 'systemctl.*(restart|start).*abox-opencode.service' "$TEST_LOG" | tail -n 1 | cut -d: -f1)
daemon_start=$(grep -nE 'systemctl.*(restart|start).*abox-agentd.service' "$TEST_LOG" | tail -n 1 | cut -d: -f1)
[[ -n "$server_start" && -n "$daemon_start" && "$server_start" -lt "$daemon_start" ]] \
  || { grep -nE 'systemctl.*abox-(opencode|agentd)' "$TEST_LOG" | tail -8; fail "the upgrade did not start the server before the daemon"; }
snapshot=$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 -type d | head -n 1)
[[ -n "$snapshot" ]] || fail "no upgrade snapshot was written"
exists "$snapshot/etc/instance.json" "$snapshot/tree/bin/abox" "$snapshot/snapshot.json"
jqs "$snapshot/snapshot.json" '.units_backup' '.status == "ok"'
ok "tree replaced, the upgrade recorded, the snapshot kept"

echo "== a failed upgrade restores the tree, config, units and state.json; a web UI the box never had goes again"
no_web_ui
STATE_DIR="$ROOT/home/abox/.local/state/abox"
mkdir -p "$STATE_DIR"
printf '{"schema_version":1,"marker":"before-upgrade"}\n' > "$STATE_DIR/state.json"
before_tree=$("$ABOX_TREE/bin/abox" version)
before_config=$(sha256sum "$ADMIN_CONFIG")
if out=$(ABOX_TEST_UPGRADE_FAIL=1 upgrade "$RELEASE2" 2>&1); then echo "$out" | tail -40; fail "the forced failure was reported as success"; fi
has "the rollback" "$out" +'Rolled back to abox' +'is back as it was'
[[ "$("$ABOX_TREE/bin/abox" version)" == "$before_tree" ]] || fail "the old tree was not restored"
[[ "$before_config" == "$(sha256sum "$ADMIN_CONFIG")" ]] || fail "the admin config was not restored"
exists "$ABOX_ETC/instance.json" "$U/abox-opencode.service" "$U/abox-agentd.service" "$CRED" \
  "$ROOT/var/lib/abox-test-systemd/disabled/abox-web.service"
missing "$U/abox-web.service" "$ABOX_TREE/web" "$ABOX_ETC/web"
for l in 'restart abox-web.service' 'stop abox-web.service' 'disable --now abox-web.service'; do
  grep -q "systemctl $l" "$TEST_LOG" || fail "no systemctl $l in the test log"
done
jqs "$ABOX_ETC/instance.json" '.units | index("abox-web.service") | not'
snap=$(grep -o 'Snapshot · .*' <<<"$out" | head -n 1 | sed 's/^Snapshot · //')
jqs "$snap/snapshot.json" '.status == "failed"' '.rollback == "ok"' \
  '.state_backup | endswith("/state.json")'
cmp -s "$STATE_DIR/state.json" "$snap/state.json" || fail "state.json is not in the snapshot ($snap)"
jqs "$STATE_DIR/state.json" '.marker == "before-upgrade"'
[[ -z "$(find "$ROOT/opt" -maxdepth 1 \( -name 'abox.restore.*' -o -name 'abox.rollback.*' \) -print -quit)" ]] \
  || fail "the rollback left a staging directory behind"
rm -rf "$STATE_DIR"
ok "all restored and the snapshot kept; no web unit, enablement, UI or grants left"

echo "== a newer instance or config schema is refused, and so is a config of an older schema"
for f in instance:3 config:5; do
  file="$ABOX_ETC/${f%:*}.json"
  cp "$file" "$ROOT/keep"
  jq ".schema_version = ${f#*:}" "$ROOT/keep" > "$file"
  if out=$(upgrade "$RELEASE" --dry-run 2>&1); then fail "upgrade accepted a newer ${f%:*} schema"; fi
  has "a newer ${f%:*} schema" "$out" +"schema ${f#*:} is newer than this release supports"
  cp "$ROOT/keep" "$file"
done
jq '.schema_version = 2' "$ROOT/keep" > "$ABOX_ETC/config.json"
snapshots=$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 | wc -l)
if out=$(upgrade "$RELEASE" 2>&1); then fail "upgrade accepted a schema 2 config"; fi
has "a schema 2 config" "$out" +'schema_version: must be 4'
[[ "$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 | wc -l)" == "$snapshots" ]] || fail "a schema 2 config got a snapshot"
cp "$ROOT/keep" "$ABOX_ETC/config.json"
ok "instance and config apart: another schema refused, no snapshot"

# the installed upgrader hands over to the target's own; a wrapper logs whose binary ran each upgrade
wrap_binary() { # TREE
  local tree=$1 version bin
  version=$(tr -d '[:space:]' < "$tree/VERSION")
  bin=$(find "$tree/dist" -maxdepth 1 -name "abox-testhooks_${version}_linux_*" -type f | head -n 1)
  [[ -n "$bin" ]] || fail "no binary to wrap in $tree"
  mv "$bin" "$bin.real"
  printf '#!/bin/sh\ncase " $* " in *" upgrade "*) printf "target-binary %%s %%s\\n" %s "$*" >> "${TEST_LOG:-/dev/null}";; esac\nexec "%s" "$@"\n' \
    "$version" "$bin.real" > "$bin"
  chmod 0755 "$bin"
}
ran_upgrade() { grep -cE "^target-binary $1 (-[^ ]+ )*upgrade" "$TEST_LOG" || true; }

echo "== the installed upgrader hands over to the target's, once (ABOX_UPGRADE_HANDOVER stops it); the web UI comes on"
FUTURE=$RELEASE2
wrap_binary "$FUTURE"
[[ "$(grep -c '^UPGRADE_API=' "$REPO/lib/upgrade.sh")" == "1" ]] || fail "this release declares no UPGRADE_API"
: > "$TEST_LOG"
out=$(upgrade "$FUTURE" --dry-run -v 2>&1) || { echo "$out"; fail "the dry run through the hand-over failed"; }
has "the dry run's hand-over" "$out" +'handing over to the upgrader of the release being installed (0.44.92-test)' +'upgrade plan'
[[ "$(ran_upgrade 0.44.92-test)" == 1 ]] || fail "the target's own binary did not print the plan"
: > "$TEST_LOG"
out=$(ABOX_UPGRADE_HANDOVER=1 upgrade "$FUTURE" --dry-run -v 2>&1) || { echo "$out"; fail "the guarded dry run failed"; }
has "the guard" "$out" -'handing over'
[[ "$(ran_upgrade 0.44.92-test)" == 0 ]] || fail "the guard did not stop the target's upgrader"
: > "$TEST_LOG"
out=$(upgrade "$FUTURE" -v 2>&1) || { echo "$out" | tail -40; fail "the upgrade through the hand-over failed"; }
[[ "$(grep -c 'handing over' <<<"$out")" == "1" ]] || { echo "$out" | tail -40; fail "the hand-over did not happen once"; }
[[ "$(version_of "$ABOX_TREE")" == "0.44.92-test" ]] || fail "the target release was not installed"
[[ "$(ran_upgrade 0.44.92-test)" == 1 ]] || fail "the target's own binary did not run the upgrade (once)"
exists "$U/abox-web.service" "$ABOX_TREE/web/index.html" "$ABOX_ETC/web/grants"
missing "$ROOT/var/lib/abox-test-systemd/disabled/abox-web.service"
jqs "$ABOX_ETC/instance.json" '.web.enabled == true and (.units | index("abox-web.service"))'
ok "the target release's own upgrader ran, once; the web UI installed, enabled and recorded"

echo "== no hand-over to a release without UPGRADE_API; a web UI turned off stays off"
OLDAPI="$ROOT/release-noapi"
copy "$FUTURE" "$OLDAPI" 0.44.93-test
wrap_binary "$OLDAPI"
sed -i '/^UPGRADE_API=/d' "$OLDAPI/lib/upgrade.sh"
"$ABOX_TREE/bin/abox" web disable >/dev/null
jqs "$ABOX_ETC/instance.json" '.web.enabled == false'
: > "$TEST_LOG"
out=$(upgrade "$OLDAPI" -v 2>&1) || { echo "$out" | tail -30; fail "upgrade to a target without UPGRADE_API failed"; }
has "no UPGRADE_API" "$out" -'handing over'
[[ "$(ran_upgrade 0.44.93-test)" == 0 ]] || fail "a target without UPGRADE_API ran the upgrade"
exists "$U/abox-web.service"
jqs "$ABOX_ETC/instance.json" '.web.enabled == false'
! grep -qE 'systemctl (restart|start) abox-web.service' "$TEST_LOG" || fail "the upgrade started a web UI that was turned off"
ok "the installed upgrader ran it; the unit installed, not started, the choice kept"

echo "== a release without a binary changes nothing"
NOBIN="$ROOT/release-nobin"
cp -a "$FUTURE" "$NOBIN"
printf '0.44.94-test\n' > "$NOBIN/VERSION"
rm -rf "$NOBIN/dist"
manifest_before=$(cat "$ABOX_ETC/instance.json")
version_before=$(version_of "$ABOX_TREE")
snapshots_before=$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 | wc -l)
if out=$(upgrade "$NOBIN" 2>&1); then fail "an upgrade to a release without a binary went on"; fi
has "no binary" "$out" +'Nothing was changed'
[[ "$(cat "$ABOX_ETC/instance.json")" == "$manifest_before" ]] || fail "the refused upgrade changed the manifest"
[[ "$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 | wc -l)" == "$snapshots_before" ]] || fail "the refused upgrade took a snapshot"
[[ "$(version_of "$ABOX_TREE")" == "$version_before" ]] || fail "the refused upgrade changed the tree"
ok "refused before the snapshot; the manifest and the tree unchanged"

echo "== a box older than 0.43.1 is refused before the snapshot: it reinstalls"
chmod u+w "$ABOX_TREE/VERSION"
printf '0.43.0\n' > "$ABOX_TREE/VERSION"
manifest_before=$(cat "$ABOX_ETC/instance.json")
snapshots_before=$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 | wc -l)
if out=$(upgrade "$FUTURE" 2>&1); then fail "an upgrade of a 0.43.0 box went on"; fi
has "too old" "$out" +'this box runs abox 0.43.0, and this release upgrades only from 0.43.1. Reinstall: run sudo abox uninstall, then install again'
[[ "$(cat "$ABOX_ETC/instance.json")" == "$manifest_before" ]] || fail "the refused upgrade changed the manifest"
[[ "$(find "$ROOT/var/lib/abox/upgrades" -mindepth 1 -maxdepth 1 | wc -l)" == "$snapshots_before" ]] || fail "the refused upgrade took a snapshot"
ok "refused before the snapshot"

# an update failed on a box whose tree held the previous release's contracts/, and every case above upgrades
# from this same tree. The previous release: the newest v* tag below HEAD whose VERSION is not this tree's.
prev_release() {
  local head t
  head=$(tr -d '[:space:]' < "$REPO/VERSION")
  for t in $(git -C "$REPO" tag --merged HEAD --sort=-v:refname --list 'v*' 2>/dev/null); do
    [[ "$(git -C "$REPO" show "$t:VERSION" 2>/dev/null | tr -d '[:space:]')" != "$head" ]] && { echo "$t"; return; }
  done
}

echo "== a box installed from the previous release's tree upgrades to this one"
PREV_TAG=$(prev_release)
if [[ -z "$PREV_TAG" ]]; then
  ok "no earlier release tag in this clone (a shallow clone?): the upgrade from the previous release is not checked"
else
  (
    PREV="$ROOT/release-prev"
    TARGET="$ROOT/release-head"
    mkdir -p "$PREV"
    git -C "$REPO" archive "$PREV_TAG" | tar -x -C "$PREV" || fail "could not unpack $PREV_TAG"
    ln -s "$REPO/runner/node_modules" "$PREV/runner/node_modules"
    # `git archive` has no built web UI (scripts/release.sh adds it) and no brand/ to build it from: this tree's stands in
    [[ -f "$PREV/web/dist/index.html" ]] || cp -R "$REPO/web/dist" "$PREV/web/dist"
    bash "$PREV/scripts/build.sh" --testhooks --out "$PREV/dist" --version "$(tr -d '[:space:]' < "$PREV/VERSION")" >/dev/null 2>&1 \
      || fail "could not build the abox binary of $PREV_TAG with its own scripts/build.sh"
    copy "$RELEASE" "$TARGET" "$(tr -d '[:space:]' < "$REPO/VERSION")"
    # a box of its own, beside the one above
    ROOT="$ROOT/box-prev"
    export ABOX_ROOT="$ROOT" TEST_LOG="$ROOT/test.log"
    ADMIN_HOME="$ROOT/home/$ADMIN"
    export HOME="$ADMIN_HOME"
    ABOX_TREE="$ROOT/opt/abox"
    ABOX_ETC="$ROOT/etc/abox"
    U="$ROOT/etc/systemd/system"
    mkdir -p "$ADMIN_HOME" "$ROOT/etc"
    printf 'root:x:0:0:root:/root:/bin/bash\n%s:x:1000:1000::%s:/bin/bash\n' "$ADMIN" "$ADMIN_HOME" > "$ROOT/etc/passwd"
    printf 'root:x:0:\n%s:x:1000:\n' "$ADMIN" > "$ROOT/etc/group"
    printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/test-secrets.env"
    if ! bash "$PREV/install.sh" --admin-user "$ADMIN" $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") > "$ROOT/install.log" 2>&1; then
      tail -40 "$ROOT/install.log" >&2
      fail "the install from $PREV_TAG's tree failed"
    fi
    [[ "$(version_of "$ABOX_TREE")" == "$(version_of "$PREV")" ]] || fail "the box does not run $PREV_TAG's tree"
    head_version=$(version_of "$TARGET")
    out=$(upgrade "$TARGET" 2>&1) || { echo "$out" | tail -60; fail "the upgrade from $PREV_TAG's tree failed"; }
    [[ "$(version_of "$ABOX_TREE")" == "$head_version" ]] || fail "the upgrade from $PREV_TAG did not replace the tree"
    jqs "$ABOX_ETC/instance.json" ".upgrades[-1].status == \"ok\" and .upgrades[-1].to == \"$head_version\""
    exists "$ABOX_TREE/bin/abox" "$U/abox-opencode.service" "$U/abox-agentd.service"
    cmp -s "$TARGET/contracts/agent-harness@1/contract.json" "$ABOX_TREE/contracts/agent-harness@1/contract.json" \
      || fail "the upgraded tree holds another release's contracts/"
    ok "installed from $PREV_TAG's tree, upgraded to $head_version: the tree, its contracts and the record"
  )
fi

echo "upgrade tests passed"
