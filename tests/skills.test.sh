#!/usr/bin/env bash
# The skills store: `abox skills add` from a folder and from a file:// git URL with #SUBDIR, `list` with the
# source's commit (its first 12 digits; --json the whole), `remove`; the store's modes (0755/0644, nothing the agents
# could write); `abox skills sync` both ways, a conflict refused without --prefer, settled by --prefer local with the
# box's copy backed up.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-skills-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
HOME="$ROOT/home/tester"
export HOME
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/test-secrets.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# shellcheck disable=SC2046 # credential-args.sh: one word per line, split on purpose
bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") >/dev/null 2>&1 \
  || fail "install failed"
CLI="$ROOT/opt/abox/bin/abox"
# the store: root's, outside the agents' home; their units see it read-only at MOUNT
STORE="$ROOT/var/lib/abox/skills/store"
MOUNT="$ROOT/home/abox-agent/.agents/skills"
MANIFEST="$ROOT/var/lib/abox/skills/manifest.json"
mkdir -p "$ROOT/home/abox-agent"

skill() { # DIR NAME [BODY]
  mkdir -p "$1/$2"
  printf -- '---\nname: %s\ndescription: Use %s when asked.\n---\n\n%s\n' "$2" "$2" "${3:-# $2}" > "$1/$2/SKILL.md"
}

echo "== abox ships no skill and the managed config lists the store"
missing "$ROOT/etc/abox/opencode/skills" "$REPO/config/skills"
grep -q "\"$MOUNT\"" "$ROOT/etc/abox/opencode/opencode.jsonc" || fail "opencode.jsonc does not list $MOUNT"
ok "no shipped skill; opencode.jsonc's skills is the store"

echo "== add a local folder of skills"
skill "$ROOT/mine" review
mkdir -p "$ROOT/mine/review/refs"
printf 'notes\n' > "$ROOT/mine/review/refs/notes.md"
chmod 0777 "$ROOT/mine/review/refs/notes.md"
skill "$ROOT/mine" plan
"$CLI" skills add "$ROOT/mine" >"$ROOT/add.out" 2>&1 || { cat "$ROOT/add.out" >&2; fail "skills add of a folder failed"; }
exists "$STORE/review/SKILL.md" "$STORE/review/refs/notes.md" "$STORE/plan/SKILL.md"
bad=$(find "$STORE" \( -type d ! -perm 0755 \) -o \( -type f ! -perm 0644 \) -o -type l)
[[ -z "$bad" ]] || fail "the store holds what the agents could write: $bad"
jq -e '.skills.review.owner == "admin" and (.skills.review.source | endswith("/mine"))' "$MANIFEST" >/dev/null \
  || fail "the manifest does not record review: $(cat "$MANIFEST")"
ok "two skills added, every folder 0755 and file 0644, the manifest records owner and source"

echo "== a refused skill changes nothing"
skill "$ROOT/bad" wrong
sed -i 's/^name: wrong/name: other/' "$ROOT/bad/wrong/SKILL.md"
if "$CLI" skills add "$ROOT/bad/wrong" >"$ROOT/bad.out" 2>&1; then fail "a name mismatch was added"; fi
grep -q "name" "$ROOT/bad.out" || fail "the refusal does not name the problem: $(cat "$ROOT/bad.out")"
missing "$STORE/wrong" "$STORE/other"
ok "a SKILL.md naming another skill is refused"

echo "== add from a file:// git URL with #SUBDIR; list shows the source's commit"
git init -q "$ROOT/gitsrc"
skill "$ROOT/gitsrc/pack" lint
git -C "$ROOT/gitsrc" add -A
GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t git -C "$ROOT/gitsrc" commit -q -m skills
commit=$(git -C "$ROOT/gitsrc" rev-parse HEAD)
"$CLI" skills add "file://$ROOT/gitsrc#pack" >"$ROOT/git.out" 2>&1 || { cat "$ROOT/git.out" >&2; fail "skills add of a git URL failed"; }
exists "$STORE/lint/SKILL.md"
"$CLI" skills list >"$ROOT/list.out" 2>&1 || { cat "$ROOT/list.out" >&2; fail "skills list failed"; }
grep -q "lint .*file://$ROOT/gitsrc#pack@${commit:0:12}" "$ROOT/list.out" || fail "list does not show lint's source @commit: $(cat "$ROOT/list.out")"
"$CLI" skills list --json | jq -e --arg s "file://$ROOT/gitsrc#pack@$commit" '.skills[] | select(.name == "lint") | .source == $s' >/dev/null \
  || fail "list --json does not hold lint's whole source: $("$CLI" skills list --json)"
missing "$ROOT/tmp/abox-skills."*
ok "cloned here, lint added, its source URL#pack@$commit"

echo "== remove"
"$CLI" skills remove plan >/dev/null 2>&1 || fail "skills remove plan failed"
missing "$STORE/plan"
if "$CLI" skills remove plan >/dev/null 2>&1; then fail "removing a missing skill succeeded"; fi
jq -e '.skills.plan == null' "$MANIFEST" >/dev/null || fail "the manifest still lists plan"
ok "plan removed, a second remove refused"

echo "== sync: the first sync brings the box's skills here"
"$CLI" skills sync --yes >"$ROOT/sync1.out" 2>&1 || { cat "$ROOT/sync1.out" >&2; fail "the first sync failed"; }
exists "$HOME/.abox/skills/review/refs/notes.md" "$HOME/.abox/skills/lint/SKILL.md" "$HOME/.abox/state/local/skills.json"
"$CLI" skills list | grep -q "review .* in sync" || fail "review is not in sync after a sync: $("$CLI" skills list)"
ok "both skills brought to ~/.abox/skills, the state kept"

echo "== sync: a change on the box only is pulled"
printf 'more notes\n' > "$ROOT/mine/review/refs/notes.md"
"$CLI" skills add "$ROOT/mine/review" >/dev/null 2>&1 || fail "re-adding review failed"
"$CLI" skills list | grep -q "review .* changed on the box" || fail "list does not see the box's change: $("$CLI" skills list)"
if "$CLI" skills sync >"$ROOT/noterm.out" 2>&1; then fail "a sync without a terminal and --yes changed something"; fi
grep -q "Nothing was synced" "$ROOT/noterm.out" || fail "the refusal does not say so: $(cat "$ROOT/noterm.out")"
[[ "$(cat "$HOME/.abox/skills/review/refs/notes.md")" == "notes" ]] || fail "a refused sync changed the local copy"
"$CLI" skills sync --yes >/dev/null 2>&1 || fail "the pull failed"
[[ "$(cat "$HOME/.abox/skills/review/refs/notes.md")" == "more notes" ]] || fail "the box's change was not pulled"
compgen -G "$HOME/.abox/backups/skills-*/review/refs/notes.md" >/dev/null || fail "the local copy was not backed up"
ok "refused without a terminal, pulled with --yes, the local copy backed up"

echo "== sync: a local change is pushed"
printf 'local notes\n' > "$HOME/.abox/skills/lint/extra.md"
"$CLI" skills sync --yes >/dev/null 2>&1 || fail "the push failed"
[[ "$(cat "$STORE/lint/extra.md")" == "local notes" ]] || fail "the local change was not pushed"
[[ "$(stat -c %a "$STORE/lint/extra.md")" == 644 ]] || fail "a pushed file is not 0644"
ok "pushed, 0644"

echo "== sync: changed on both sides"
printf 'box side\n' > "$ROOT/mine/review/refs/notes.md"
"$CLI" skills add "$ROOT/mine/review" >/dev/null 2>&1 || fail "re-adding review failed"
printf 'local side\n' > "$HOME/.abox/skills/review/refs/notes.md"
rm -rf "$ROOT/var/backups/abox/skills-"*
if "$CLI" skills sync --yes >"$ROOT/clash.out" 2>&1; then fail "a conflict without --prefer was synced"; fi
grep -q -- "--prefer local|box" "$ROOT/clash.out" || fail "the refusal does not name --prefer: $(cat "$ROOT/clash.out")"
[[ "$(cat "$STORE/review/refs/notes.md")" == "box side" ]] || fail "a refused conflict changed the box"
"$CLI" skills sync --prefer local --yes >/dev/null 2>&1 || fail "--prefer local failed"
[[ "$(cat "$STORE/review/refs/notes.md")" == "local side" ]] || fail "--prefer local did not win"
[[ "$(cat "$ROOT"/var/backups/abox/skills-*/review/refs/notes.md)" == "box side" ]] || fail "the box's copy is not in /var/backups/abox/skills-*"
"$CLI" skills sync --yes >"$ROOT/after.out" 2>&1 || fail "a sync after the conflict failed"
grep -q "in sync" "$ROOT/after.out" || fail "not in sync after --prefer local: $(cat "$ROOT/after.out")"
ok "refused without --prefer; --prefer local wins, the box's copy backed up"
