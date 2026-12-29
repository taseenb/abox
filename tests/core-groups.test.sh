#!/usr/bin/env bash
# The agents' account is in no provider's group: the providers' sockets are readable by a group per contract
# (abox-NAME), and GitHub's reach what holds its credentials. Fails if a systemd/ template running as the agents'
# account (User=__ABOX_AGENT_USER__) gives it a supplementary group.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# check DIR: each template of DIR run by the agents' account, with each supplementary group it gives
check() {
  local f groups g
  for f in "$1"/*.service "$1"/*.socket; do
    [[ -f "$f" ]] || continue
    grep -q '^User=__ABOX_AGENT_USER__$' "$f" || continue
    groups=$(sed -n 's/^SupplementaryGroups=//p' "$f")
    for g in $groups; do
      printf '%s: %s\n' "$f" "$g"
    done
  done
  return 0
}

echo "== the agents' account is in no provider's group"
hits=$(check systemd)
[[ -z "$hits" ]] || { printf '%s\n' "$hits" >&2; fail "a template gives the agents' account a supplementary group"; }
# the OpenCode server is the opencode extension's service, as the agents
jq -e '.services.opencode.as == "agents"' extensions/opencode/extension.json >/dev/null \
  || fail "the opencode extension's service does not run as the agents' account"
ok "the agents' units name no supplementary group"

echo "== the check can fail"
TMP=$(mktemp -d /tmp/abox-core-groups-test.XXXXXX)
trap 'rm -rf "$TMP"' EXIT
printf 'User=__ABOX_AGENT_USER__\nSupplementaryGroups=abox-repo-host-1\n' > "$TMP/a.service"
printf 'User=__ABOX_USER__\nSupplementaryGroups=abox-trigger-1 abox-repo-host-1\n' > "$TMP/b.service"
printf 'User=__ABOX_AGENT_USER__\n' > "$TMP/c.service"
out=$(check "$TMP")
grep -q 'a.service: abox-repo-host-1' <<<"$out" || fail "a GitHub group on the agents' unit was not reported"
grep -q 'b.service' <<<"$out" && fail "the service account's groups must not be reported"
grep -q 'c.service' <<<"$out" && fail "an agents' unit with no group must not be reported"
ok "a group on an agents' unit is reported; the service account's are not"

echo "core-groups guard passed"
