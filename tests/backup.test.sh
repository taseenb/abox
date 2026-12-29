#!/usr/bin/env bash
# abox backup, restore, ext backup and ext restore on a fake root, with a TypeScript fixture extension's data hooks.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
ROOT=$(mktemp -d /tmp/abox-backup-test.XXXXXX)
trap 'rm -rf "$ROOT"' EXIT
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# the test build: a release reads no test switch (tests/hooks.sh)
# shellcheck source=hooks.sh
. "$REPO/tests/hooks.sh"
abox_test_hooks "$REPO" || fail "no test build of this tree"
dist=$ABOX_TEST_HOOKS
export ABOX_ROOT=$ROOT ABOX_TEST=1 ABOX_ADMIN_USER=tester PATH="$REPO/tests/stubs:$PATH"
abox() { "$dist" "$@"; }
node=$(command -v node)
sql() { "$node" --disable-warning=ExperimentalWarning -e "const {DatabaseSync}=require('node:sqlite'); const d=new DatabaseSync(process.argv[1]); $2" "$1"; }

put() { mkdir -p "$(dirname "$ROOT/$1")"; printf '%s\n' "$2" > "$ROOT/$1"; }
put etc/passwd "tester:x:1000:1000::$ROOT/home/tester:/bin/bash
abox:x:1001:1001::$ROOT/home/abox:/bin/sh
abox-agent:x:1002:1002::$ROOT/home/abox-agent:/bin/sh"
put etc/abox/instance.json '{"schema":"abox/instance@1","schema_version":1,"install_id":"id-1","admin":{"name":"tester"},
"secrets":{"key":"host","items":[{"name":"github_token"},{"name":"opencode_server_password"}]},
"extensions":{"fixture":{"version":"1.0.0","status":"installed","v":3,"origin":"abox"}}}'
put etc/credstore.encrypted/abox-github-token.cred sealed
put etc/credstore.encrypted/abox-opencode-server-password.cred sealed
put home/tester/.abox/config.json '{"schema_version":4}'
put home/tester/.abox/prompts/run.md prompt
put home/abox/.local/state/abox/state.json '{"cursor":1}'
put home/abox/.local/state/abox/trails/run-1.json '{}'
put var/lib/abox/extensions/outside/source.json '{}'
put var/lib/abox/extensions/.staged/abc/waiting x
put var/lib/fixture/data.txt rows
mkdir -p "$ROOT/opt/abox/node/current/bin" "$ROOT/home/abox-agent/.local/share/abox/opencode"
ln -s "$node" "$ROOT/opt/abox/node/current/bin/node"
db=$ROOT/home/abox-agent/.local/share/abox/opencode/opencode.db
sql "$db" "d.exec(\"PRAGMA journal_mode=WAL; CREATE TABLE session(id TEXT); INSERT INTO session VALUES ('s-1')\")"

put opt/abox/extensions/fixture/extension.json '{"id":"fixture","version":"1.0.0","name":"Fixture","description":"A test.",
"icon":"icon.png","data":{"dirs":["/var/lib/fixture"],"backup":"hooks/backup.ts","restore":"hooks/restore.ts"}}'
# every manifest names its icon: without one the fixture does not load and its data is not backed up
cp "$REPO/examples/hello-world/icon.png" "$ROOT/opt/abox/extensions/fixture/icon.png"
put opt/abox/extensions/fixture/hooks/backup.ts 'import { copyFileSync, existsSync } from "node:fs";
const data = `${process.env.ABOX_ROOT}/var/lib/fixture/data.txt`;
if (existsSync(data)) copyFileSync(data, `${process.argv[2]}/data.txt`); // none: nothing to back up'
put opt/abox/extensions/fixture/hooks/restore.ts 'import { copyFileSync } from "node:fs";
copyFileSync(`${process.argv[2]}/data.txt`, `${process.env.ABOX_ROOT}/var/lib/fixture/data.txt`);'

# the release's harness manifest: its generated server password is the box's own, never backed up
mkdir -p "$ROOT/opt/abox/extensions/opencode"
cp -R "$REPO/extensions/opencode/." "$ROOT/opt/abox/extensions/opencode/"

manifest() { tar -xOzf "$1" manifest.json; }
backups=$ROOT/var/backups/abox

echo "== abox backup"
out=$(abox backup 2>&1) || fail "backup: $out"
archive=$(find "$backups" -maxdepth 1 -name 'abox-*.tar.gz')
[[ -n "$archive" && "$out" == *"Archive: $archive ("* ]] || fail "no archive: $out"
(cd "$backups" && sha256sum -c --quiet "${archive##*/}.sha256") || fail "the checksum does not match"
[[ "$(manifest "$archive" | jq -r '[.parts[].name] | join(" ")')" == \
  "abox/admin abox/instance.json abox/catalog abox/agentd credentials ext/fixture" ]] \
  || fail "parts: $(manifest "$archive" | jq -c .parts)"
[[ "$(manifest "$archive" | jq -c '.credentials')" == '[{"name":"github_token"}]' ]] \
  || fail "credentials: $(manifest "$archive" | jq -c .credentials)"
names=$(tar -tzf "$archive")
for f in abox/admin/prompts/run.md abox/agentd/trails/run-1.json abox/catalog/outside/source.json ext/fixture/data.txt; do
  grep -qx "$f" <<<"$names" || fail "$f is not in the archive"
done
! grep -q '\.staged' <<<"$names" || fail "the staged trees are in the archive"
# OpenCode's database is the opencode extension's data (its hooks): no part of abox's own
! grep -q '^abox/opencode' <<<"$names" || fail "the core backed up OpenCode's database"
[[ -z "$(find "$backups" -name '.staging-*')" ]] || fail "a staging folder stayed"
ok "one archive: abox's parts, the fixture's data, the sealed credentials but the local one; no OpenCode database"

echo "== the default folder keeps one archive; --out keeps all"
abox backup >/dev/null 2>&1 || fail "second backup"
[[ "$(find "$backups" -maxdepth 1 -name 'abox-*.tar.gz' | wc -l)" -eq 1 ]] || fail "the older archive stayed"
for _ in 1 2; do abox backup --out "$ROOT/out" >/dev/null 2>&1 || fail "--out"; done
[[ "$(find "$ROOT/out" -name 'abox-*.tar.gz' | wc -l)" -eq 2 ]] || fail "--out deleted an archive"
ok "one in /var/backups/abox, two in --out"

echo "== --skip, --scheduled, nothing to back up"
left() { manifest "$(find "$1" -maxdepth 1 -name 'abox-*.tar.gz' | sort | tail -n 1)" | jq -c '.left_out'; }
abox backup --skip fixture >/dev/null 2>&1 || fail "--skip"
[[ "$(left "$backups")" == '[{"ext":"fixture","why":"--skip"}]' ]] || fail "--skip: $(left "$backups")"
abox backup --scheduled >/dev/null 2>&1 || fail "--scheduled"
[[ "$(left "$backups")" == '[{"ext":"fixture","why":"not in the nightly backup"}]' ]] || fail "--scheduled: $(left "$backups")"
rm "$ROOT/var/lib/fixture/data.txt"
abox backup >/dev/null 2>&1 || fail "an empty hook"
[[ "$(left "$backups")" == '[{"ext":"fixture","why":"nothing to back up"}]' ]] || fail "empty: $(left "$backups")"
if out=$(abox backup --skip nope 2>&1); then fail "--skip of an unknown extension"; fi
[[ "$out" == *"--skip nope: not an installed extension with a data.backup hook"* ]] || fail "--skip nope: $out"
ok "each one left out, and why"

echo "== abox ext backup"
out=$(abox ext backup fixture 2>&1) || fail "ext backup (empty): $out"
[[ "$out" == *"fixture had nothing to back up"* ]] || fail "empty: $out"
put var/lib/fixture/data.txt rows
out=$(abox ext backup fixture 2>&1) || fail "ext backup: $out"
one=$(find "$backups/fixture" -name 'fixture-*.tar.gz')
[[ -n "$one" && "$(tar -xOzf "$one" ext/fixture/data.txt)" == rows ]] || fail "ext backup: $out"
[[ "$(manifest "$one" | jq -r .kind)" == extension ]] || fail "not an extension's archive"
ok "a one-part archive in /var/backups/abox/fixture"

echo "== abox restore"
abox backup >/dev/null 2>&1 || fail "the backup to restore"
archive=$(find "$backups" -maxdepth 1 -name 'abox-*.tar.gz')
out=$(abox restore --dry-run 2>&1) || fail "dry run: $out"
[[ "$out" == *"dry run: nothing was changed"* && ! -e "$ROOT/etc/abox/STANDBY" ]] || fail "dry run: $out"
put home/tester/.abox/config.json '{"schema_version":5}'
put var/lib/fixture/data.txt changed
sql "$db" "d.exec(\"INSERT INTO session VALUES ('s-2')\")"
rm -r "$ROOT/var/lib/abox/extensions/outside" "$ROOT/etc/credstore.encrypted/abox-github-token.cred"
# the fake root is no installed box: its config sync fails, and the other parts come back
if out=$(abox restore "$archive" 2>&1); then fail "config sync passed on a fake root: $out"; fi
[[ "$out" == *"the restore did not finish: config sync (then \`sudo abox config sync\`)"* && "$out" == *"✗ config sync"* ]] \
  || fail "restore: $out"
sessions() { sql "$1" 'console.log(d.prepare("SELECT group_concat(id) AS s FROM session").get().s)'; }
[[ "$(cat "$ROOT/home/tester/.abox/config.json")" == '{"schema_version":4}' ]] || fail "the admin's configuration"
grep -qx '{"schema_version":5}' "$ROOT"/home/tester/.abox/backups/config.json.* || fail "the replaced configuration was not kept"
[[ "$(cat "$ROOT/var/lib/fixture/data.txt")" == rows ]] || fail "the fixture's data"
[[ "$(sessions "$db")" == s-1,s-2 && ! -e "$db.before-restore" ]] || fail "the core touched OpenCode's database"
[[ -f "$ROOT/var/lib/abox/extensions/outside/source.json" ]] || fail "the outside catalog"
[[ -s "$ROOT/etc/credstore.encrypted/abox-github-token.cred" ]] || fail "the credential missing here"
[[ -f "$ROOT/home/abox/.local/state/abox/restore/state.json" ]] || fail "agentd's state is not staged"
[[ -e "$ROOT/etc/abox/STANDBY" && -z "$(find "$backups" -name '.staging-*')" ]] || fail "not paused, or a staging stayed"
ok "each part back; the replaced ones kept; paused"

echo "== abox ext restore"
mkdir -p "$ROOT/dump" && printf 'by hand\n' > "$ROOT/dump/data.txt"
out=$(abox ext restore fixture "$ROOT/dump" 2>&1) || fail "ext restore of a folder: $out"
[[ "$(cat "$ROOT/var/lib/fixture/data.txt")" == "by hand" ]] || fail "the folder was not restored"
before=$(sed -n 's/^To undo: sudo abox ext restore fixture //p' <<< "$out")
[[ "$before" == "$backups"/fixture/before-restore-*.tar.gz && -f "$before.sha256" ]] || fail "no archive of the data from before: $out"
out=$(abox ext restore fixture 2>&1) || fail "ext restore of the newest: $out"
[[ "$(cat "$ROOT/var/lib/fixture/data.txt")" == rows && "$out" == *"from $archive"* ]] || fail "the newest: $out"
printf 'since\n' > "$ROOT/var/lib/fixture/data.txt"
out=$(abox ext restore --no-backup fixture "$ROOT/dump" 2>&1) || fail "--no-backup: $out"
[[ "$out" != *"To undo"* ]] || fail "--no-backup made one: $out"
out=$(abox ext restore fixture "$before" 2>&1) || fail "the undo: $out"
[[ "$(cat "$ROOT/var/lib/fixture/data.txt")" == rows ]] || fail "not undone: $out"
ok "from a folder, the newest archive, and the one of the data from before"

echo "backup tests passed"
