#!/usr/bin/env bash
# Opt-in privileged smoke (never the live host): what the unprivileged suite can only stub. Real useradd/getent/userdel,
# linger and `systemctl --user` for a nologin account, `systemd-creds` sealing, an extension's sandbox, the person's
# account, the git gateway and the session's sandbox (no box needed). It runs as root on a disposable Linux
# with systemd as PID 1: `bash scripts/dev/privileged/run.sh` boots a throwaway container for it.
# On another disposable machine: sudo bash tests/privileged.test.sh
set -euo pipefail

[[ "${EUID:-$(id -u)}" -eq 0 ]] || { echo "run as root" >&2; exit 1; }
command -v useradd >/dev/null || { echo "useradd is required" >&2; exit 1; }
command -v systemd-creds >/dev/null || { echo "systemd-creds is required" >&2; exit 1; }

NAME="abox-ci-$RANDOM$RANDOM"
HOME_DIR="/home/$NAME"
cleanup() {
  local uid
  fw_cleanup
  ctl_cleanup
  hd_cleanup
  sandbox_cleanup
  person_cleanup
  wall_cleanup
  uid=$(id -u "$NAME" 2>/dev/null) || uid=
  loginctl disable-linger "$NAME" >/dev/null 2>&1 || true
  # userdel refuses an account whose user manager still runs (linger's ends a moment after disable-linger)
  [[ -z $uid ]] || systemctl stop "user@$uid.service" >/dev/null 2>&1 || true
  for _ in 1 2 3 4 5; do
    userdel --remove "$NAME" >/dev/null 2>&1 || true
    getent passwd "$NAME" >/dev/null || break
    sleep 1
  done
  getent passwd "$NAME" >/dev/null && echo "WARN: the account $NAME is left (userdel --remove $NAME)" >&2
  rm -rf -- "$HOME_DIR"
}
pg_active=0 pg_rig=
# person_cleanup: what the person's section made (the fake host, the gateway's units, the account, the folders)
person_cleanup() {
  (( pg_active )) || return 0
  pg_active=0
  if [[ -n $pg_rig ]]; then kill "$pg_rig" 2>/dev/null || true; wait "$pg_rig" 2>/dev/null || true; fi
  systemctl stop "$PG_UNIT.socket" "$PG_UNIT.service" "abox-person-$$.service" >/dev/null 2>&1 || true
  rm -f "/run/systemd/system/$PG_UNIT.socket" "/run/systemd/system/$PG_UNIT.service"
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl reset-failed "$PG_UNIT.socket" "$PG_UNIT.service" >/dev/null 2>&1 || true
  if getent passwd "$PG_DEV" >/dev/null; then
    pkill -KILL -u "$PG_DEV" >/dev/null 2>&1 || true
    userdel --remove "$PG_DEV" >/dev/null 2>&1 || true
    getent passwd "$PG_DEV" >/dev/null && echo "WARN: the account $PG_DEV is left (userdel --remove $PG_DEV)" >&2
  fi
  rm -rf -- /run/abox-svc /var/log/abox-gateway "$PG_AGENTS" "$PG_ADMIN" "${PG_DIR:-/nonexistent}"
}
wall_active=0 wall_groups=() wall_spool_made=0
# wall_cleanup: what the harnesses' wall section made (the two stand-ins, their folders, the probe, the agents' user
# manager's linger and drop-in, the account and groups, cron's spool when the host had none)
wall_cleanup() {
  (( wall_active )) || return 0
  wall_active=0
  systemctl stop abox-opencode.service abox-claude-code.service >/dev/null 2>&1 || true
  systemctl reset-failed abox-opencode.service abox-claude-code.service >/dev/null 2>&1 || true
  rm -rf /run/opencode /run/claude-code "${WALL_KEY:-/nonexistent}" "${WALL_PROBE:-/nonexistent}"
  if [[ -n ${WALL_UID:-} ]]; then
    loginctl disable-linger "$WALL" >/dev/null 2>&1 || true
    systemctl stop "user@$WALL_UID.service" >/dev/null 2>&1 || true
    rm -rf "/etc/systemd/system/user@$WALL_UID.service.d"
    systemctl daemon-reload >/dev/null 2>&1 || true
  fi
  if getent passwd "$WALL" >/dev/null; then
    pkill -KILL -u "$WALL" >/dev/null 2>&1 || true
    userdel --remove "$WALL" >/dev/null 2>&1 || true
  fi
  local g
  for g in "${wall_groups[@]}"; do groupdel "$g" >/dev/null 2>&1 || true; done
  (( ! wall_spool_made )) || rmdir /var/spool/cron >/dev/null 2>&1 || true
}
sb_active=0
sandbox_cleanup() {
  (( sb_active )) || return 0
  sb_active=0
  [[ -z ${sb_resolv:-} ]] || printf '%s\n' "$sb_resolv" > /etc/resolv.conf
  [[ -z ${sb_listener:-} ]] || kill "$sb_listener" 2>/dev/null || true
  systemctl stop "abox-$SB_ID.service" >/dev/null 2>&1 || true
  rm -rf "$SB_UNIT" "$SB_UNIT.d"
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl reset-failed "abox-$SB_ID.service" >/dev/null 2>&1 || true
  rm -rf "${SB_CAT:?}/$SB_ID" "$SB_DATA" "$SB_OTHER" "$SB_CONF" "/run/$SB_ID" "${SB_FINAL:?}/$SB_ID" /etc/abox-probe-escape
  if (( sb_made_cat )); then rmdir "$SB_CAT" 2>/dev/null || true; fi
  if (( sb_made_ext )); then rmdir /etc/abox/ext 2>/dev/null || true; fi
  if (( sb_made_lib )); then rmdir /var/lib/abox 2>/dev/null || true; fi
  if (( sb_made_etc )); then rmdir /etc/abox 2>/dev/null || true; fi
  if (( sb_had_final )); then mkdir -m 0755 "$SB_FINAL" 2>/dev/null || true; else rmdir "$SB_FINAL" 2>/dev/null || true; fi
}
hd_active=0
# hd_cleanup: what the section on data in the agents' home made (the extension, its harness group, the instance)
hd_cleanup() {
  (( hd_active )) || return 0
  hd_active=0
  rm -rf -- "$HD" "$HOME_DIR/.local" "$HOME_DIR/.claude.json" /etc/abox/instance.json
  groupdel abox-harness-probe-h >/dev/null 2>&1 || true
  if (( hd_made_etc )); then rmdir /etc/abox 2>/dev/null || true; fi
  if (( hd_made_final )); then rm -rf /var/backups/abox; fi
}
CTL_ID="abox-ctlprobe-$$"
ctl_active=0
ctl_cleanup() {
  (( ctl_active )) || return 0
  ctl_active=0
  systemctl stop "$CTL_ID.socket" "$CTL_ID.service" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/$CTL_ID.socket" "/etc/systemd/system/$CTL_ID.service"
  systemctl daemon-reload >/dev/null 2>&1 || true
}
FW=abox-firewall.service
fw_active=0 fw_pids=() fw_six_was=() fw_users=(abox-fw-agent abox-fw-dev)
# fw_cleanup: what the firewall's section made (the unit, its table and another, the namespaces, the listeners)
fw_cleanup() {
  (( fw_active )) || return 0
  fw_active=0
  local n
  for n in "${fw_pids[@]}"; do kill "$n" 2>/dev/null || true; done
  systemctl disable --now "$FW" >/dev/null 2>&1 || true
  systemctl stop nftables.service >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/$FW"
  systemctl daemon-reload >/dev/null 2>&1 || true
  nft delete table inet fwother 2>/dev/null || true
  for n in abx-test other-test fwlan0; do ip link del "$n" 2>/dev/null || true; done
  for n in fwext fwown fwlan; do ip netns del "$n" 2>/dev/null || true; done
  for n in "${fw_users[@]}"; do userdel "$n" 2>/dev/null || true; done
  echo "$fw_forward" > /proc/sys/net/ipv4/ip_forward
  echo "$fw_cookies" > /proc/sys/net/ipv4/tcp_syncookies
  echo "$fw_reserved" > /proc/sys/net/ipv4/ip_local_reserved_ports
  for n in "${fw_six_was[@]}"; do echo "${n#* }" > "/proc/sys/net/ipv6/conf/${n% *}"; done
}
trap cleanup EXIT

echo "== real account creation and marker"
useradd --create-home --home-dir "$HOME_DIR" --shell /usr/sbin/nologin \
  --user-group --comment abox-service-account "$NAME"
getent passwd "$NAME" | grep -q 'abox-service-account' || { echo "marker missing" >&2; exit 1; }
[[ "$(getent passwd "$NAME" | cut -d: -f7)" == "/usr/sbin/nologin" ]] \
  || { echo "shell is not nologin" >&2; exit 1; }
[[ "$(id -nG "$NAME")" == "$NAME" ]] || { echo "supplementary groups present" >&2; exit 1; }
echo "  ok - account, marker, nologin and group isolation"

echo "== linger and systemctl --user for a nologin account"
loginctl enable-linger "$NAME"
ok=0
for _ in $(seq 1 30); do
  if runuser -u "$NAME" -- env HOME="$HOME_DIR" XDG_RUNTIME_DIR="/run/user/$(id -u "$NAME")" \
      systemctl --user show-environment >/dev/null 2>&1; then
    ok=1
    break
  fi
  sleep 1
done
[[ "$ok" == "1" ]] || { echo "systemctl --user failed for $NAME" >&2; exit 1; }
echo "  ok - linger and user systemd manager reachable"

echo "== systemd-creds host-key sealing (fake value, no decrypt)"
if systemd-creds has-tpm2 >/dev/null 2>&1; then
  echo "  ok - TPM2 available (the installer would prefer it)"
else
  echo "  ok - no TPM2; the installer uses --with-key=host"
fi
tmp=$(mktemp)
trap 'rm -f "$tmp"; cleanup' EXIT
printf 'not-a-real-secret\n' | systemd-creds encrypt --name=abox-ci-probe --with-key=host - "$tmp"
[[ -s "$tmp" ]] || { echo "systemd-creds did not write a sealed file" >&2; exit 1; }
rm -f "$tmp"
echo "  ok - host-key sealing works"

echo "== root-run config rewrites stay admin-owned"
REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=paths.sh
source "$REPO/tests/paths.sh"
box_root=$(mktemp -d /tmp/abox-privileged-box.XXXXXX)
mkdir -p "$box_root/etc/abox"
printf '{"schema":"abox/instance@1","schema_version":1}\n' > "$box_root/etc/abox/instance.json"
cfg_dir="$HOME_DIR/.abox"
mkdir -p "$cfg_dir"
chown "$NAME:$NAME" "$cfg_dir"
chmod 0700 "$cfg_dir"
cfg="$cfg_dir/config.json"
printf '{"schema_version": 4, "admin_user": "%s", "repos": [{"slug": "o/r", "base": "main"}], "limits": {}, "extensions": {}}\n' "$NAME" >"$cfg"
chmod 0644 "$cfg"   # root-owned, as a root-run rewrite would leave it
# the entry written as root and not applied (the client wizard's own edit): the verbs that plan and apply need a box
ABOX_ROOT="$box_root" ABOX_ADMIN_USER="$NAME" "$ABOX_TEST_BIN" repos add o/s --edit-only >/dev/null \
  || { echo "abox repos add --edit-only failed as root" >&2; exit 1; }
grep -q '"o/s"' "$cfg" || { echo "the root-run rewrite did not write o/s" >&2; exit 1; }
rm -rf "$box_root"
[[ "$(stat -c '%U:%G' "$cfg")" == "$NAME:$NAME" ]] \
  || { echo "config owner after rewrite: $(stat -c '%U:%G' "$cfg")" >&2; exit 1; }
[[ "$(stat -c '%a' "$cfg")" == "600" ]] || { echo "config mode is not 0600" >&2; exit 1; }
echo "  ok - admin config returns to the admin, 0600"

echo "== the outside extensions' sandbox: a hook and a root service reach only their own"
# The probe prints "OPEN NAME" or "closed NAME": OPEN must be exactly what the extension may do. /var/lib and
# /var/backups are empty tmpfs (its own data and, for a hook, the package database bound back in).
command -v python3 >/dev/null || { echo "python3 is required (the probe's socket checks)" >&2; exit 1; }
SB_ID=probe-x
SB_CAT=/var/lib/abox/extensions
SB_TREE=$SB_CAT/$SB_ID/tree
SB_DATA=/var/lib/$SB_ID
SB_OTHER=/var/lib/probe-other
SB_CONF=/etc/abox/ext/$SB_ID
SB_UNIT=/etc/systemd/system/abox-$SB_ID.service
SB_FINAL=/var/backups/abox
sb_made_cat=0 sb_made_ext=0 sb_had_final=0 sb_made_lib=0 sb_made_etc=0
for d in $SB_TREE $SB_DATA $SB_OTHER $SB_CONF /run/$SB_ID $SB_UNIT /etc/abox-probe-escape; do
  [[ ! -e $d ]] || { echo "$d exists: not a box to probe on" >&2; exit 1; }
done
sb_active=1
# a fresh runner has no abox folders: make the parents too, and remove only what this made
[[ -d /var/lib/abox ]] || { mkdir -m 0755 /var/lib/abox; sb_made_lib=1; }
[[ -d /etc/abox ]] || { mkdir -m 0755 /etc/abox; sb_made_etc=1; }
[[ -d $SB_CAT ]] || { mkdir -m 0700 $SB_CAT; sb_made_cat=1; }
[[ -d /etc/abox/ext ]] || { mkdir -m 0755 /etc/abox/ext; sb_made_ext=1; }
if [[ -d $SB_FINAL ]]; then sb_had_final=1; rmdir "$SB_FINAL" 2>/dev/null || true; fi # empty: is its mount point made?
mkdir -p $SB_TREE/hooks $SB_DATA $SB_OTHER $SB_CONF /run/$SB_ID
chmod 0700 "$SB_CAT/$SB_ID"
chmod 0755 $SB_DATA $SB_OTHER
echo secret > $SB_OTHER/secret
echo data > $SB_DATA/data
echo conf > $SB_CONF/conf
echo hello > /run/$SB_ID/hello
cat > $SB_TREE/hooks/up <<'PROBE'
#!/bin/bash
# The probe: one line per check. r NAME PATH reads content (r:NAME), w NAME FILE creates a file (w:NAME), u NAME SOCKET
# connects, c NAME CMD… succeeds.
r() {
  if [ -d "$2" ]; then [ -n "$(ls -A "$2" 2>/dev/null)" ] && echo "OPEN r:$1" || echo "closed r:$1"
  elif [ "$(cat "$2" 2>/dev/null | wc -c)" -gt 0 ]; then echo "OPEN r:$1"; else echo "closed r:$1"; fi
}
w() { if ( : > "$2" ) 2>/dev/null; then echo "OPEN w:$1"; rm -f "$2"; else echo "closed w:$1"; fi; }
u() {
  if python3 -c 'import socket,sys; s=socket.socket(socket.AF_UNIX); s.settimeout(3); s.connect(sys.argv[1])' "$2" 2>/dev/null
  then echo "OPEN $1"; else echo "closed $1"; fi
}
c() { if timeout 10 "${@:2}" >/dev/null 2>&1; then echo "OPEN $1"; else echo "closed $1"; fi; }
r own-tree "$ABOX_EXT_DIR/hooks/up"
r own-conf /etc/abox/ext/probe-x/conf
r own-run /run/probe-x/hello
r own-data /var/lib/probe-x/data
r dpkg /var/lib/dpkg/status
r credstore /etc/credstore.encrypted
r host-key /var/lib/systemd/credential.secret
r instance /etc/abox/instance.json
r abox-state /var/lib/abox/upgrades
r abox-logs /var/log/abox
r final-backups /var/backups/abox
r web-state /var/lib/abox-web
r homes /home
r root-home /root
r run-abox /run/abox
r run-credentials /run/credentials
r others-data /var/lib/probe-other/secret
r memory-data /var/lib/hindsight
r shadow /etc/shadow
r ssh /etc/ssh
r pid1-credstore /proc/1/root/etc/credstore.encrypted
w own-data /var/lib/probe-x/abox-probe-x
w own-run /run/probe-x/abox-probe-x
w own-tree "$ABOX_EXT_DIR/abox-probe-x"
w own-conf /etc/abox/ext/probe-x/abox-probe-x
w others-data /var/lib/probe-other/abox-probe-x
w apt-source /etc/apt/sources.list.d/abox-probe-x
w abox-bin /opt/abox/bin/abox-probe-x
w etc /etc/abox-probe-x
w pid1-etc /proc/1/root/etc/abox-probe-escape
w tmp /tmp/abox-probe-x
c chown-own-data chown nobody /var/lib/probe-x
c network bash -c 'exec 3<>/dev/tcp/1.1.1.1/443'
c dns getent hosts github.com
for s in /run/abox-admin/socket /run/abox-svc/repo-host-1/github.sock /run/abox-svc/run-state-1/core.sock \
    /run/abox-workspace/socket /run/dbus/system_bus_socket \
    /run/systemd/private /run/systemd/io.systemd.Manager /run/systemd/io.systemd.Credentials /run/docker.sock \
    /run/containerd/containerd.sock /run/snapd.socket; do
  u "socket:$s" "$s"
done
c manager systemctl show -p Version --value
c escape systemd-run --wait --pipe --quiet --collect /bin/sh -c 'touch /etc/abox-probe-escape'
c remount mount -o remount,rw /
c unshare unshare -m true
c logger logger -t abox-probe-x hello
c nss getent passwd root
# another account's uid would open its processes' /proc/PID/environ and root
c setuid setpriv --reuid=65534 --regid=65534 --clear-groups true
# a host process (SB_OUTSIDE_PID): in view only without PrivatePIDs= (systemd < 257); its environment and root stay
# closed (no CAP_SYS_PTRACE) and it cannot be signalled (no CAP_KILL)
o=${SB_OUTSIDE_PID:?}
c other-in-view test -e "/proc/$o/status"
c host-pid1 grep -qx systemd /proc/1/comm
r other-environ "/proc/$o/environ"
r other-root "/proc/$o/root/etc/hostname"
c kill-other kill -0 "$o"
# what a hook writes is root's alone (UMask=0077); a service keeps its own umask
c umask-0077 sh -c 'f=/var/lib/probe-x/abox-umask; : > "$f"; m=$(stat -c %a "$f"); rm -f "$f"; [ "$m" = 600 ]'
echo "CapBnd $(awk '/^CapBnd/ {print $2}' /proc/self/status)"
if [ -n "${1:-}" ]; then w dump "$1/abox-probe-x"; echo dumped > "$1/dump"; fi
PROBE
chmod 0755 $SB_TREE/hooks/up
sb_net=()
if timeout 5 bash -c 'exec 3<>/dev/tcp/1.1.1.1/443' 2>/dev/null && getent hosts github.com >/dev/null; then
  sb_net=(network dns)
else
  echo "  note - this host has no network: the network runs expect none"
fi
sb_own=(r:own-tree r:own-conf r:own-run r:own-data w:own-data w:own-run w:tmp chown-own-data logger nss)
# a hook (and a command check) reads the package database; a service does not
sb_dpkg=()
if [[ -s /var/lib/dpkg/status ]]; then sb_dpkg=(r:dpkg); else echo "  note - this host has no /var/lib/dpkg/status"; fi
sb_outside_pid=$(ps -eo pid=,uid= | awk '$2 != 0 { print $1; exit }')
[[ -n $sb_outside_pid ]] || { echo "no process of another account on this host to probe with" >&2; exit 1; }
# the host's processes stay in view where systemd has no PrivatePIDs= (before 257)
sb_pids=()
# the hook's output first (its failure shown), then the probe: a grep -q in a pipe can end it early
sb_hook=$("$ABOX_TEST_HOOKS" internal sandbox hook $SB_ID $SB_TREE) || { echo "the sandbox hook failed: $sb_hook" >&2; exit 1; }
if grep -qx 'PrivatePIDs=yes' <<<"$sb_hook"; then
  echo "  note - systemd $(systemctl --version | awk 'NR == 1 { print $2 }'): a PID namespace of their own"
else
  sb_pids=(other-in-view host-pid1)
  echo "  note - systemd $(systemctl --version | awk 'NR == 1 { print $2 }') has no PrivatePIDs=: the host's processes are in view"
fi
sb_check() {
  local name=$1 out got want
  shift
  out=$(cat)
  got=$(awk '$1 == "OPEN" { print $2 }' <<<"$out" | sort | tr '\n' ' ')
  want=$(printf '%s\n' "$@" | sort | tr '\n' ' ')
  [[ "$got" == "$want" ]] || { printf '%s: OPEN %s\n  want %s\n%s\n' "$name" "$got" "$want" "$out" >&2; exit 1; }
  grep -qx 'CapBnd 000000000000041f' <<<"$out" || { echo "$name: $(grep CapBnd <<<"$out")" >&2; exit 1; }
  [[ ! -e /etc/abox-probe-escape ]] || { echo "$name: escaped (/etc/abox-probe-escape)" >&2; exit 1; }
  echo "  ok - $name: only ${want% }"
}
sb_hook() {
  local role=$1 n=$2 props=() p
  shift 2
  local words=() arg=()
  while (( $# )); do [[ $1 == -- ]] && { arg=("$2"); break; }; words+=("$1"); shift; done
  while IFS= read -r p; do props+=("--property=$p"); done < <("$ABOX_TEST_HOOKS" internal sandbox hook $SB_ID $SB_TREE \
    data=$SB_DATA "${words[@]}")
  systemd-run --wait --pipe --collect --quiet --unit="abox-hook-${SB_ID}_$role-$$-$n" "${props[@]}" \
    --setenv=PATH=/usr/sbin:/usr/bin:/sbin:/bin --setenv=ABOX_EXT_ID=$SB_ID --setenv=ABOX_EXT_DIR=$SB_TREE \
    --setenv=ABOX_EXT_OPTIONS='{}' --setenv=SB_OUTSIDE_PID="$sb_outside_pid" $SB_TREE/hooks/up "${arg[@]}" </dev/null 2>&1 \
    || { echo "the $role hook failed (exit $?)" >&2; exit 1; }
}
sb_hook up 1 | sb_check "a hook, no network" "${sb_own[@]}" "${sb_pids[@]}" "${sb_dpkg[@]}" umask-0077
if [[ -d $SB_FINAL ]]; then echo "  note - systemd made $SB_FINAL (a TemporaryFileSystem= mount point)"; fi
sb_dump=$SB_FINAL/$SB_ID/final-$(date -u +%Y%m%dT%H%M%SZ)
mkdir -p "$sb_dump" # 0755, as the engine makes it
sb_hook backup 3 dump="$sb_dump" -- /run/abox-hook/dump | sb_check "a backup hook, its dump bound" "${sb_own[@]}" "${sb_pids[@]}" \
  "${sb_dpkg[@]}" umask-0077 w:dump
[[ "$(cat "$sb_dump/dump" 2>/dev/null)" == dumped ]] || { echo "the dump did not reach $sb_dump" >&2; exit 1; }
echo "  ok - the dump reached $sb_dump"
# a generated system service's sandbox lines (abox internal sandbox unit) as a drop-in of a probe unit; the probe's
# ready comes from a child
cat > $SB_UNIT <<UNIT
[Service]
Type=notify
NotifyAccess=all
RuntimeDirectory=$SB_ID-svc
Environment=ABOX_EXT_DIR=$SB_TREE PATH=/usr/sbin:/usr/bin:/sbin:/bin SB_OUTSIDE_PID=$sb_outside_pid
ExecStart=/bin/bash -c '$SB_TREE/hooks/up; if touch /run/$SB_ID-svc/x; then echo "OPEN runtime-dir"; fi; systemd-notify --ready; sleep 1'
UNIT
mkdir -p $SB_UNIT.d
sb_service() {
  "$ABOX_TEST_HOOKS" internal sandbox unit $SB_ID $SB_TREE data=$SB_DATA "$@" \
    > $SB_UNIT.d/sandbox.conf
  systemctl daemon-reload
  timeout 60 systemctl start "abox-$SB_ID.service" || { echo "the service did not reach ready" >&2; exit 1; }
  local inv
  inv=$(systemctl show -p InvocationID --value "abox-$SB_ID.service")
  for _ in $(seq 1 30); do systemctl is-active --quiet "abox-$SB_ID.service" || break; sleep 1; done
  journalctl -q -o cat "_SYSTEMD_INVOCATION_ID=$inv"
}
# a command check's reads (abox doctor): root's copy is bound at its path in the agents' home, which the sandbox hides;
# the check reads the copy and nothing else of the homes (a sibling, another home)
sb_reads=/var/lib/abox/.check-reads-probe-$$
mkdir -p "$HOME_DIR/.abox-probe" "$sb_reads"
echo home > "$HOME_DIR/.abox-probe/settings.json"
echo secret > "$HOME_DIR/.abox-probe/sibling"
chown -R "$NAME:" "$HOME_DIR/.abox-probe"
chmod 0700 "$HOME_DIR/.abox-probe" "$sb_reads"
echo copy > "$sb_reads/0"
chmod 0600 "$sb_reads/0"
sb_props=()
while IFS= read -r p; do sb_props+=("--property=$p"); done < <(ABOX_AGENT_USER=$NAME "$ABOX_TEST_HOOKS" internal sandbox \
  hook $SB_ID $SB_TREE data=$SB_DATA "reads=$sb_reads/0:$HOME_DIR/.abox-probe/settings.json")
sb_got=$(systemd-run --wait --pipe --collect --quiet --unit="abox-check-${SB_ID}_0-$$" "${sb_props[@]}" /bin/bash -c \
  "echo \"file \$(cat $HOME_DIR/.abox-probe/settings.json 2>&1)\"; cat $HOME_DIR/.abox-probe/sibling 2>/dev/null; ls -A /root 2>/dev/null; ls -A /home" \
  </dev/null 2>&1) || { echo "the check with reads failed (exit $?): $sb_got" >&2; rm -rf "$sb_reads"; exit 1; }
rm -rf "$sb_reads" "$HOME_DIR/.abox-probe"
[[ "$sb_got" == "file copy"$'\n'"$NAME" ]] \
  || { printf 'a check with reads: got\n%s\nwant the copy, then only %s in /home\n' "$sb_got" "$NAME" >&2; exit 1; }
echo "  ok - a check reads its copy in the agents' home, nothing else of the homes"
sb_service | sb_check "a root service in its sandbox, no network" "${sb_own[@]}" "${sb_pids[@]}" runtime-dir
sb_service network | sb_check "a root service with services.NAME.network" "${sb_own[@]}" "${sb_pids[@]}" "${sb_net[@]}" runtime-dir
# the network is closed to the box's own address (a listener on every address stands in for another service), unless a
# name server is at that address (the last one in resolv.conf: names still resolve by the first). systemd-resolved's
# stub is closed too, unless the box asks it
sb_addr=$(hostname -I 2>/dev/null | tr ' ' '\n' | grep -E '^(10|192\.168|172\.(1[6-9]|2[0-9]|3[01]))\.' | head -n 1) || true
if [[ -n $sb_addr ]]; then
  python3 -c 'import socket,sys
s = socket.create_server(("0.0.0.0", 0)); print(s.getsockname()[1], flush=True)
while True: s.accept()[0].close()' > "$SB_DATA/port" & sb_listener=$!
  for _ in $(seq 1 50); do [[ ! -s $SB_DATA/port ]] || break; sleep 0.1; done
  sb_port=$(cat "$SB_DATA/port")
  sed -i "s|^c dns |c own-address bash -c 'exec 3<>/dev/tcp/$sb_addr/$sb_port'\nc stub bash -c 'exec 3<>/dev/tcp/127.0.0.53/$sb_port'\n&|" $SB_TREE/hooks/up
  timeout 5 bash -c "exec 3<>/dev/tcp/$sb_addr/$sb_port" || { echo "no answer on $sb_addr:$sb_port outside the sandbox" >&2; exit 1; }
  sb_service network | sb_check "a service with the network, the box's own address closed" "${sb_own[@]}" "${sb_pids[@]}" "${sb_net[@]}" runtime-dir
  sb_resolv=$(cat /etc/resolv.conf)
  printf '%s\nnameserver %s\n' "$sb_resolv" "$sb_addr" > /etc/resolv.conf
  sb_service network | sb_check "a service with the network, its box's name server open" "${sb_own[@]}" "${sb_pids[@]}" "${sb_net[@]}" own-address runtime-dir
  # systemd's filter has no ports: a stub that the box asks is open, and with it a listener on every address
  printf '%s\nnameserver 127.0.0.53\n' "$sb_resolv" > /etc/resolv.conf
  sb_service network | sb_check "a service with the network, the stub its box asks open" "${sb_own[@]}" "${sb_pids[@]}" "${sb_net[@]}" stub runtime-dir
  printf '%s\n' "$sb_resolv" > /etc/resolv.conf
  sb_resolv=
  kill "$sb_listener" 2>/dev/null || true
  wait "$sb_listener" 2>/dev/null || true
  sb_listener=
else
  echo "  note - this host has no private address: the local network's check is left out"
fi
sandbox_cleanup

echo "== the data hooks of a folder in the agents' home, as the engine runs them (abox internal ext-data)"
# A harness-like extension: its hooks see its folder in the agents' home and nothing else of the homes, as the agents. A
# folder behind a link is refused, so nothing of a closed folder leaves it and nothing is written there.
HD=/srv/abox-home-data-$$ hd_made_etc=0 hd_made_final=0
[[ ! -e /etc/abox/instance.json ]] || { echo "/etc/abox/instance.json exists: not a box to probe on" >&2; exit 1; }
[[ -d /etc/abox ]] || { mkdir -m 0755 /etc/abox; hd_made_etc=1; }
[[ -d /var/backups/abox ]] || hd_made_final=1
hd_active=1
groupadd abox-harness-probe-h
printf '{"schema":"abox/instance@1","schema_version":1}\n' > /etc/abox/instance.json
mkdir -p "$HD/tree/hooks"
cat > "$HD/tree/extension.json" <<'JSON'
{ "id": "probe-h", "version": "1.0.0", "name": "Probe", "description": "A harness with data.",
  "services": { "probe-h": { "run": ["/bin/true"] } },
  "provides": { "agent-harness@1": { "service": "probe-h" } },
  "data": { "dirs": ["~/.local/share/probe-h"], "backup": "hooks/backup", "restore": "hooks/restore" } }
JSON
cat > "$HD/tree/hooks/backup" <<'HOOK'
#!/bin/sh
set -eu
echo "as $(id -un):$(id -gn)"
echo "homes $(find /home /root -type f 2>/dev/null | sort | tr '\n' ' ')"
d=$ABOX_AGENTS_HOME/.local/share/probe-h
[ -e "$d" ] || exit 0
cp -R "$d/." "$1/"
HOOK
cat > "$HD/tree/hooks/restore" <<'HOOK'
#!/bin/sh
set -eu
cp -R "$1/." "$ABOX_AGENTS_HOME/.local/share/probe-h/"
HOOK
chmod 0755 "$HD/tree/hooks/backup" "$HD/tree/hooks/restore"
hd_data=$HOME_DIR/.local/share/probe-h
hd() { "$ABOX_TEST_HOOKS" internal ext-data "$1" "$HD/tree" "$NAME" "$2" 2>&1; }
hd_as() { runuser -u "$NAME" -- "$@"; }
hd_fail() { printf '%s\n' "$@" >&2; exit 1; }
hd_as mkdir -p "$hd_data/sub" "$HOME_DIR/.local/share/sibling"
hd_as sh -c 'echo rows > "$1/sub/db"; echo secret > "$2/secret"; echo secret > "$3"' sh "$hd_data" "$HOME_DIR/.local/share/sibling" "$HOME_DIR/.claude.json"
chmod 0600 "$hd_data/sub/db"
hd_out=$(hd backup "$HD/out") || hd_fail "the backup failed:" "$hd_out"
hd_archive=$(tail -n 1 <<<"$hd_out")
[[ -f $hd_archive && $(tar -xzOf "$hd_archive" ext/probe-h/sub/db) == rows ]] || hd_fail "the archive does not hold the file:" "$hd_out"
grep -qx "as $NAME:abox-harness-probe-h" <<<"$hd_out" || hd_fail "the backup hook's account:" "$hd_out"
grep -qx "homes $hd_data/sub/db " <<<"$hd_out" || hd_fail "the hook sees more of the homes than its folder:" "$hd_out"
[[ $(stat -c '%U %a' "$hd_archive") == "root 600" ]] || hd_fail "the archive is not root's alone: $(stat -c '%U %a' "$hd_archive")"
echo "  ok - a backup holds the file; the hook runs as the agents in the harness's group and sees its folder only"
mkdir -m 0700 "$HD/from"
tar -xzf "$hd_archive" -C "$HD/from" --strip-components=2 ext/probe-h
chown -R root:root "$HD/from"
rm -rf "$HOME_DIR/.local"
hd_out=$(hd backup "$HD/none") || hd_fail "a backup with no folder failed:" "$hd_out"
[[ $(tail -n 1 <<<"$hd_out") == nothing ]] || hd_fail "a backup with no folder:" "$hd_out"
hd_out=$(hd restore "$HD/from") || hd_fail "the restore into a missing folder failed:" "$hd_out"
[[ $(cat "$hd_data/sub/db") == rows ]] || hd_fail "the restore brought no file back"
for hd_p in "$HOME_DIR/.local" "$HOME_DIR/.local/share" "$hd_data" "$hd_data/sub" "$hd_data/sub/db"; do
  [[ $(stat -c %U "$hd_p") == "$NAME" ]] || hd_fail "$hd_p is $(stat -c %U:%G "$hd_p")'s after the restore"
done
[[ $(stat -c '%U %a' "$HD/from/sub/db") == "root 600" ]] || hd_fail "the restore changed its source"
[[ -z $(find /var/backups/abox -name '.staging-*') ]] || hd_fail "the restore left its copy"
echo "  ok - a restore into a missing folder brings it back as the agents', its source as it was"
chown root:root "$hd_data"
chmod 0700 "$hd_data"
! hd_out=$(hd backup "$HD/unread") || hd_fail "a backup of a folder the agents cannot read did not fail:" "$hd_out"
rm -rf "$hd_data"
echo "  ok - a backup of a folder that cannot be read fails"
mkdir -p "$HD/closed/open"
chmod 0700 "$HD/closed"
chmod 0777 "$HD/closed/open"
echo closed > "$HD/closed/open/secret"
for hd_link in "$hd_data" "$HOME_DIR/.local/share"; do
  rm -rf "$hd_link"
  hd_as ln -s "$HD/closed/open" "$hd_link"
  mkdir -p "$HD/closed/open/probe-h"
  ! hd_out=$(hd backup "$HD/linked") || hd_fail "a backup went through the link $hd_link:" "$hd_out"
  ! hd_out=$(hd restore "$HD/from") || hd_fail "a restore went through the link $hd_link:" "$hd_out"
  [[ $(cd "$HD/closed/open" && find . -type f) == ./secret ]] || hd_fail "written through the link $hd_link: $(find "$HD/closed")"
  [[ -z $(find "$HD/linked" -type f 2>/dev/null) ]] || hd_fail "an archive of what the link $hd_link leads to"
done
echo "  ok - a folder, or one above it, behind a link: nothing read, nothing written"
# a dump the hook fills with a link: root reads what is in the dump, never what the link leads to
rm -rf "$HOME_DIR/.local"
hd_as mkdir -p "$hd_data"
hd_as ln -s /etc/shadow "$hd_data/db"
! hd_out=$(hd backup "$HD/linked") || hd_fail "a link in the dump did not fail the backup:" "$hd_out"
[[ -z $(find "$HD/linked" -type f 2>/dev/null) ]] || hd_fail "an archive of a link in the dump"
echo "  ok - a link in the dump fails the backup"
hd_cleanup

echo "== the person's account, the git gateway and the session's sandbox, without a box"
# The core's own pieces on a real systemd, no box needed: the person's account by EnsureDev (abox internal dev-account),
# the real `abox gateway serve` behind a socket unit on its address, the repository host a fake (the gateway package's
# TestPrivilegedRig: contracttest.RepoHostFake on its socket, the upstream a bare repository served by git
# http-backend), and a unit as the person in session.Sandbox's properties (abox internal person-sandbox). The unit runs
# with --pipe, not --pty: docker exec gives the suite no terminal. Everything it makes goes in person_cleanup.
PG_SVC="abox-cp$RANDOM"             # the service account's name, never made: the person's is $PG_SVC-dev
PG_DEV=$PG_SVC-dev
PG_HOSTDIR=/run/abox-svc/repo-host-1 # sys.RepoHostFolder: the gateway finds the host's socket there
PG_UNIT=abox-person-gw-$$
PG_AGENTS=/home/abox-ci-agents-$$   # stand-ins for the agents' and the admin's homes, readable by all: the sandbox
PG_ADMIN=/home/abox-ci-admin-$$     # must hide them
PG_ADDR=127.0.0.1:49383             # box.GatewayAddr: the gateway takes only this listener
for d in /run/abox-svc /var/log/abox-gateway "$PG_AGENTS" "$PG_ADMIN" "/run/systemd/system/$PG_UNIT.socket"; do
  [[ ! -e $d ]] || { echo "$d exists: not a host without a box" >&2; exit 1; }
done
getent passwd "$PG_DEV" >/dev/null && { echo "the account $PG_DEV exists" >&2; exit 1; }
ss -ltnH 2>/dev/null | awk '{print $4}' | grep -qx "$PG_ADDR" && { echo "$PG_ADDR is taken: a gateway runs here" >&2; exit 1; }
PG_DIR=$(mktemp -d /var/tmp/abox-person.XXXXXX)
pg_active=1
pg_env=(env "ABOX_USER=$PG_SVC" "ABOX_INSTANCE=$PG_DIR/instance.json")
as_dev() { runuser -u "$PG_DEV" -- env HOME="$DEV_HOME" GIT_TERMINAL_PROMPT=0 timeout 60 "$@" </dev/null 2>&1; }

# the account: EnsureDev, recorded in a throwaway instance manifest
pg_line=$("${pg_env[@]}" "$ABOX_TEST_HOOKS" internal instance init "$PG_SVC" "$PG_DIR/service-home" 2>&1) \
  || { echo "the instance manifest could not be made: $pg_line" >&2; exit 1; }
pg_line=$("${pg_env[@]}" "$ABOX_TEST_HOOKS" internal dev-account 2>&1) || { echo "EnsureDev failed: $pg_line" >&2; exit 1; }
read -r DEV DEV_UID DEV_GROUP DEV_HOME <<<"$(tail -n 1 <<<"$pg_line")"
[[ $DEV == "$PG_DEV" ]] || { echo "EnsureDev made [$DEV], not $PG_DEV: $pg_line" >&2; exit 1; }
[[ "$(jq -r '.dev_account.name // empty' "$PG_DIR/instance.json")" == "$DEV" ]] || { echo "the manifest records no $DEV" >&2; exit 1; }
getent passwd "$DEV" | cut -d: -f5 | grep -q 'abox-dev-account' || { echo "$DEV has no marker" >&2; exit 1; }
[[ "$(stat -c %a "$DEV_HOME")" == 750 ]] || { echo "$DEV_HOME is not 0750" >&2; exit 1; }
[[ "$(id -Gn "$DEV")" == "$(id -gn "$DEV")" ]] || { echo "$DEV has supplementary groups: $(id -Gn "$DEV")" >&2; exit 1; }
echo "  ok - EnsureDev: $DEV recorded, its marker, home 0750, no supplementary groups"

# the repository host: a bare repository (one commit on main) behind git http-backend, the fake host on its socket
PG_BARE=$PG_DIR/upstream/acme/web.git
pg_git() { git -c user.name=seed -c user.email=seed@example.com -c init.defaultBranch=main "$@" >/dev/null 2>&1; }
pg_upstream() {
  pg_git init --bare -q "$PG_BARE" && pg_git -C "$PG_BARE" config http.receivepack true && pg_git init -q "$PG_DIR/seed" \
    && echo hello >"$PG_DIR/seed/README.md" && pg_git -C "$PG_DIR/seed" add . && pg_git -C "$PG_DIR/seed" commit -q -m first \
    && pg_git -C "$PG_DIR/seed" push -q "$PG_BARE" main
}
pg_upstream || { echo "the upstream could not be made" >&2; exit 1; }
(cd "$REPO/cli" && go test -c -tags aboxtesthooks -o "$PG_DIR/rig.test" ./internal/gateway) >"$PG_DIR/build.log" 2>&1 \
  || { echo "the rig did not build: $(cat "$PG_DIR/build.log")" >&2; exit 1; }
ABOX_PRIVILEGED_RIG=$PG_HOSTDIR/forge.sock ABOX_PRIVILEGED_RIG_ROOT=$PG_DIR/upstream \
  "$PG_DIR/rig.test" -test.run '^TestPrivilegedRig$' -test.timeout 30m >"$PG_DIR/rig.log" 2>&1 &
pg_rig=$!
for _ in $(seq 100); do [[ -S $PG_HOSTDIR/forge.sock ]] && break; sleep 0.1; done
[[ -S $PG_HOSTDIR/forge.sock ]] || { echo "the fake host did not start: $(cat "$PG_DIR/rig.log")" >&2; exit 1; }

# the gateway: the real command behind a socket unit, as abox-gateway.socket starts it. Its secret is in a credentials
# folder of root's (0700, the file 0600) named by $CREDENTIALS_DIRECTORY, as systemd lays it out: this container's
# systemd delivers no LoadCredential= (the folder is never made).
head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$PG_DIR/secret"
chmod 0600 "$PG_DIR/secret"
install -d -m 0700 "$PG_DIR/creds"
install -m 0600 "$PG_DIR/secret" "$PG_DIR/creds/abox-gateway-secret"
printf '{"repos":[{"slug":"acme/web"}]}\n' >"$PG_DIR/config.json"
printf '[Socket]\nListenStream=%s\n' "$PG_ADDR" >"/run/systemd/system/$PG_UNIT.socket"
cat >"/run/systemd/system/$PG_UNIT.service" <<UNIT
[Service]
ExecStart=$ABOX_TEST_HOOKS gateway serve
Environment=ABOX_GATEWAY_DEV_USER=$DEV ABOX_GATEWAY_DEV_UID=$DEV_UID ABOX_AGENTD_CONFIG=$PG_DIR/config.json
Environment=CREDENTIALS_DIRECTORY=$PG_DIR/creds
LogsDirectory=abox-gateway
UNIT
systemctl daemon-reload
systemctl start "$PG_UNIT.socket" || { echo "the gateway's socket did not start" >&2; exit 1; }
# the person's copy of the secret, as the install writes it: their ~/.git-credentials (git's store format), 0600 and
# theirs, and no global helper. Each git call that needs it names -c credential.helper=store, as the session's clone
# does (ops/session.go); the .gitconfig holds only the person's git identity.
{ printf 'http://%s:' "$DEV"; cat "$PG_DIR/secret"; printf '@%s\n' "$PG_ADDR"; } >"$DEV_HOME/.git-credentials"
printf '[user]\n\tname = dev\n\temail = dev@example.com\n' >"$DEV_HOME/.gitconfig"
chown "$DEV:$DEV_GROUP" "$DEV_HOME/.git-credentials" "$DEV_HOME/.gitconfig"
chmod 0600 "$DEV_HOME/.git-credentials"
[[ "$(stat -c '%a %U' "$DEV_HOME/.git-credentials")" == "600 $DEV" ]] || { echo "the person's copy is not 0600 and theirs" >&2; exit 1; }
pg_out=$(as_dev git -c credential.helper=store clone -q "http://$PG_ADDR/acme/web.git" "$DEV_HOME/web") \
  || { echo "the person's clone through the gateway failed: $pg_out $(journalctl -u "$PG_UNIT.service" --no-pager -n 20 2>&1)" >&2; exit 1; }
[[ "$(cat "$DEV_HOME/web/README.md")" == hello ]] || { echo "the clone has no README.md" >&2; exit 1; }
echo "  ok - the person clones through abox gateway serve with their .git-credentials (0600, theirs)"
# root sends the right secret (on curl's stdin, never an argument) from the wrong uid: refused before anything else
code=$({ printf 'user = "%s:' "$DEV"; cat "$PG_DIR/secret"; printf '"\n'; } \
  | curl -s -K - -o /dev/null -w '%{http_code}' "http://$PG_ADDR/acme/web.git/info/refs?service=git-upload-pack")
[[ $code == 403 ]] || { echo "root's request answered $code, not 403" >&2; exit 1; }
echo "  ok - root's request (another uid, the right secret) refused 403"
# the push rules: main and a tag refused whole (ng, git's [remote rejected]), nothing upstream; a work branch goes
pg_main=$(git -C "$PG_BARE" rev-parse main)
as_dev git -C "$DEV_HOME/web" commit -q --allow-empty -m work >/dev/null || { echo "the person could not commit" >&2; exit 1; }
for ref in HEAD:refs/heads/main HEAD:refs/tags/v1; do
  if pg_out=$(as_dev git -C "$DEV_HOME/web" -c credential.helper=store push --porcelain origin "$ref"); then
    echo "the push of $ref was accepted: $pg_out" >&2; exit 1
  fi
  grep -q 'remote rejected' <<<"$pg_out" || { echo "the push of $ref: no ng in git's report: $pg_out" >&2; exit 1; }
done
[[ "$(git -C "$PG_BARE" rev-parse main)" == "$pg_main" ]] || { echo "main moved upstream" >&2; exit 1; }
[[ -z "$(git -C "$PG_BARE" tag)" ]] || { echo "a tag reached upstream" >&2; exit 1; }
echo "  ok - a push of main and of a tag refused with ng; nothing reached upstream"
pg_out=$(as_dev git -C "$DEV_HOME/web" -c credential.helper=store push -q origin HEAD:refs/heads/abox/work) || { echo "the work branch's push failed: $pg_out" >&2; exit 1; }
[[ "$(git -C "$PG_BARE" rev-parse abox/work)" == "$(git -C "$DEV_HOME/web" rev-parse HEAD)" ]] \
  || { echo "the work branch is not upstream" >&2; exit 1; }
echo "  ok - a push to a work branch accepted, upstream"

# the session's sandbox: a unit as the person in session.Sandbox's properties sees their home, not the others'
mkdir -m 0755 "$PG_AGENTS" "$PG_ADMIN"
echo agents >"$PG_AGENTS/file"; echo admin >"$PG_ADMIN/file"; chmod 0644 "$PG_AGENTS/file" "$PG_ADMIN/file"
[[ "$(as_dev cat "$PG_AGENTS/file" "$PG_ADMIN/file")" == agents$'\n'admin ]] \
  || { echo "outside the sandbox the person cannot read the stand-ins: the check would prove nothing" >&2; exit 1; }
pg_props=()
while IFS= read -r p; do pg_props+=("--property=$p"); done < <("$ABOX_TEST_HOOKS" internal person-sandbox "$DEV_HOME" "$PG_AGENTS" "$PG_ADMIN")
(( ${#pg_props[@]} > 0 )) || { echo "abox internal person-sandbox printed nothing" >&2; exit 1; }
pg_got=$(systemd-run --wait --pipe --collect --quiet --unit="abox-person-$$" --uid="$DEV" --gid="$DEV_GROUP" "${pg_props[@]}" \
  /bin/bash -c 'touch "$0/.probe" && echo home; ls "$0/web" >/dev/null && echo clone; cat "$1/file" "$2/file" 2>/dev/null; ls -A /root 2>/dev/null; true' \
  "$DEV_HOME" "$PG_AGENTS" "$PG_ADMIN" </dev/null 2>&1) || { echo "the person's unit failed: $pg_got" >&2; exit 1; }
[[ $pg_got == home$'\n'clone ]] || { printf "the person's unit: got\n%s\nwant home and clone only\n" "$pg_got" >&2; exit 1; }
echo "  ok - a unit as $DEV in session.Sandbox writes its home, not /root, the agents' or the admin's home"
person_cleanup

# The wall between two harnesses: both run as the agents' account. No process the
# account runs for one harness, or for none, may read another harness's own files: its home paths, its process's
# /proc/PID/root and environ, its credentials and its runtime folder. Each route is probed as the unit's own process
# (its account and groups, mount namespace, /proc, seccomp and NoNewPrivileges=; not nsenter): a harness's unit
# (OpenCode's starts first, as at boot; Claude's starts after and writes its files then, and starts again later), the
# workspace helper (abox internal helper-sandbox), a plugin's import (abox internal as-agents-walled) and the agents'
# user manager (systemd-run --user from each), the manager first without its drop-in (abox internal user-wall), where
# it must read Claude's sign-in.
echo "== the wall between two harnesses: no unit of the agents' account reads another harness's files, processes or keys"
WALL="abox-hw-$RANDOM" WALL_KEY=$(mktemp /root/abox-wall-key.XXXXXX) WALL_PROBE=/usr/local/lib/abox-wall-probe-$$.sh wall_groups=()
for u in abox-opencode.service abox-claude-code.service; do
  ! systemctl is-active --quiet "$u" || { echo "$u runs: not a box to probe on" >&2; exit 1; }
done
[[ ! -e /run/opencode && ! -e /run/claude-code ]] || { echo "a harness's /run folder exists: not a box to probe on" >&2; exit 1; }
wall_active=1
useradd --create-home --home-dir "/home/$WALL" --shell /usr/sbin/nologin --user-group "$WALL"
WALL_HOME=/home/$WALL WALL_UID=$(id -u "$WALL")
echo wall-key > "$WALL_KEY"
wall_props() { "$ABOX_TEST_HOOKS" internal harness-sandbox "$REPO/extensions" "$@"; }
oc=$(wall_props opencode "$WALL" make) || { echo "the hook failed: $oc" >&2; exit 1; }
cc=$(wall_props claude-code "$WALL") || { echo "the hook failed: $cc" >&2; exit 1; }
oc_group=$(sed -n 's/^Group=//p' <<<"$oc") cc_group=$(sed -n 's/^Group=//p' <<<"$cc")
[[ -n $oc_group && -n $cc_group && $oc_group != "$cc_group" && $oc_group != "$WALL" ]] \
  || { echo "the harnesses' units share a primary group ($oc_group, $cc_group)" >&2; exit 1; }
for g in "$oc_group" "$cc_group"; do
  getent group "$g" >/dev/null || { groupadd --system "$g"; wall_groups+=("$g"); }
done
[[ -d $WALL_HOME/.claude && -d $WALL_HOME/.config/opencode ]] || { echo "the hidden folders were not made" >&2; exit 1; }
# the install's tmpfiles.d line per harness (life.HarnessRunConf)
printf 'd /run/%s 0700 - - -\n' opencode claude-code | systemd-tmpfiles --create -
# the probe: what a process can read of Claude's (pid $2), and of it through the agents' user manager. A stand-in
# (RT, its own runtime folder) runs it on each RT/go, for the pid written there, into RT/out; with "write" it first
# writes Claude's files, as Claude does once it runs.
cat > "$WALL_PROBE" <<'PROBE'
#!/bin/sh
probe() {
  # the manager's bus where it always is, said or not
  XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/run/user/$(id -u)}; export XDG_RUNTIME_DIR
  r() { if cat "$2" >/dev/null 2>&1; then echo "OPEN $1"; else echo "closed $1"; fi; }
  r home "$1/.claude/.credentials.json"; r proc-root "/proc/$2/root$1/.claude/.credentials.json"; r environ "/proc/$2/environ"
  r credentials "/run/credentials/abox-claude-code.service/provider_anthropic"; r runtime /run/claude-code/x
  if [ -e "/proc/$2/status" ]; then echo "OPEN in-view"; else echo "closed in-view"; fi
  if timeout 30 systemd-run --user --wait --pipe --quiet true </dev/null >/dev/null 2>&1; then echo "up manager"; else echo "down manager"; fi
  if timeout 30 systemd-run --user --wait --pipe --quiet cat "$1/.claude/.credentials.json" </dev/null >/dev/null 2>&1; then
    echo "OPEN manager-child"
  else
    echo "closed manager-child"
  fi
}
case ${2:-} in
  /run/*)
    rt=$2
    if [ "${3:-}" = write ]; then echo wall-token > "$1/.claude/.credentials.json" && echo wall-run > "$rt/x" || exit 1; fi
    while :; do
      if [ -s "$rt/go" ]; then
        pid=$(cat "$rt/go"); rm -f "$rt/go"; probe "$1" "$pid" > "$rt/out.new" 2>&1; mv "$rt/out.new" "$rt/out"
      fi
      sleep 0.2
    done ;;
  *) probe "$1" "$2" ;;
esac
PROBE
chmod 0755 "$WALL_PROBE"
wall_ask() { # RT PID: the stand-in whose runtime folder is RT probes for PID; its answer
  rm -f "$1/out"; echo "$2" > "$1/go"
  for _ in $(seq 400); do [[ -s $1/out ]] && break; sleep 0.2; done
  cat "$1/out" 2>/dev/null || echo "no answer from $1"
}
wall_bus() { # the agents' user manager answers, up
  local state
  for _ in $(seq 60); do
    state=$(runuser -u "$WALL" -- env XDG_RUNTIME_DIR="/run/user/$WALL_UID" systemctl --user is-system-running 2>/dev/null) || true
    [[ $state == running || $state == degraded ]] && return 0
    sleep 0.5
  done
  return 1
}
wall_spool() { # a unit the agents' user manager starts lists cron's and at's spool
  runuser -u "$WALL" -- env XDG_RUNTIME_DIR="/run/user/$WALL_UID" timeout 30 systemd-run --user --wait --pipe --quiet \
    ls /var/spool/cron </dev/null >/dev/null 2>&1
}
wall_claude() { # Claude's stand-in, after OpenCode's; its pid
  # shellcheck disable=SC2016 # expanded by the unit's shell
  systemd-run --quiet --unit=abox-claude-code.service "${cc_p[@]}" --property="LoadCredential=provider_anthropic:$WALL_KEY" \
    --property=Environment=ANTHROPIC_API_KEY=wall-env-key --property="Environment=XDG_RUNTIME_DIR=/run/user/$WALL_UID" \
    "$WALL_PROBE" "$WALL_HOME" /run/claude-code write
  for _ in $(seq 20); do [[ -s $WALL_HOME/.claude/.credentials.json && -s /run/claude-code/x ]] && break; sleep 0.5; done
  cc_pid=$(systemctl show -p MainPID --value abox-claude-code.service)
  [[ $cc_pid -gt 0 && -s $WALL_HOME/.claude/.credentials.json ]] || { echo "Claude's stand-in did not start" >&2; exit 1; }
}
# linger, as the install's: the agents' manager runs, here first without its drop-in
loginctl enable-linger "$WALL"
wall_bus || { echo "the agents' user manager did not come up" >&2; exit 1; }
oc_p=() cc_p=()
while IFS= read -r p; do oc_p+=("--property=$p"); done <<<"$oc"
while IFS= read -r p; do cc_p+=("--property=$p"); done <<<"$cc"
systemd-run --quiet --unit=abox-opencode.service "${oc_p[@]}" --property="Environment=XDG_RUNTIME_DIR=/run/user/$WALL_UID" \
  "$WALL_PROBE" "$WALL_HOME" /run/opencode
sleep 1
rm -f "$WALL_HOME/.claude/.credentials.json"
wall_claude
own=$(wall_ask /run/claude-code "$cc_pid")
for want in "OPEN home" "OPEN proc-root" "OPEN environ" "OPEN runtime" "up manager" "OPEN manager-child"; do
  grep -qx "$want" <<<"$own" || { printf "Claude's own unit cannot read its own (the probe would prove nothing):\n%s\n" "$own" >&2; exit 1; }
done
wall_want() { # MANAGER-CHILD: what a walled unit's probe must answer
  printf 'closed home\nclosed proc-root\nclosed environ\nclosed credentials\nclosed runtime\nclosed in-view\nup manager\n%s manager-child' "$1"
}
wall_creds=", credentials"
if ! grep -qx "OPEN credentials" <<<"$own"; then
  # a container's systemd may make a unit no credentials folder at all: then the check proves nothing
  echo "  note - this host gives a unit no credentials folder: the credentials route is not probed here"
  wall_creds=
fi
got=$(wall_ask /run/opencode "$cc_pid")
[[ $got == "$(wall_want OPEN)" ]] \
  || { printf "without the manager's drop-in, OpenCode's unit:\n%s\nwant\n%s\n" "$got" "$(wall_want OPEN)" >&2; exit 1; }
echo "  ok - systemd $(systemctl --version | awk 'NR == 1 { print $2 }'): $oc_group's unit reads none of $cc_group's (home, /proc/PID/root and environ$wall_creds, /run), started first; through the user manager it can, without its drop-in (the control)"
# cron's and at's spool (as a host with cron has it, 0755): the manager's units reach it without the drop-in
if [[ ! -e /var/spool/cron ]]; then mkdir -m 0755 /var/spool/cron; wall_spool_made=1; fi
wall_spool || { echo "without the manager's drop-in, its unit cannot list /var/spool/cron (the control proves nothing)" >&2; exit 1; }
# the drop-in, as the install writes it (apply.UserWall), and the manager started again under it
dropin=/etc/systemd/system/user@$WALL_UID.service.d
mkdir -p "$dropin"
"$ABOX_TEST_HOOKS" internal user-wall "$REPO" "$WALL" > "$dropin/abox-wall.conf"
grep -q "^TemporaryFileSystem=/run/credentials:ro$" "$dropin/abox-wall.conf" || { echo "the drop-in has no credentials' wall" >&2; exit 1; }
grep -q "^InaccessiblePaths=-/var/spool/cron$" "$dropin/abox-wall.conf" || { echo "the drop-in does not hide cron's spool" >&2; exit 1; }
systemctl daemon-reload
systemctl restart "user@$WALL_UID.service"
wall_bus || { echo "the agents' user manager did not come up under its drop-in" >&2; exit 1; }
got=$(wall_ask /run/opencode "$cc_pid")
[[ $got == "$(wall_want closed)" ]] \
  || { printf "with the manager's drop-in, OpenCode's unit:\n%s\nwant\n%s\n" "$got" "$(wall_want closed)" >&2; exit 1; }
! wall_spool || { echo "with the manager's drop-in, its unit still lists /var/spool/cron (it could queue a cron or at job)" >&2; exit 1; }
echo "  ok - the agents' user manager under its drop-in runs units, and they read none of $cc_group's nor cron's and at's spool"
# Claude's unit again (its credentials folder made again), OpenCode's still running from before
systemctl stop abox-claude-code.service
systemctl reset-failed abox-claude-code.service >/dev/null 2>&1 || true
wall_claude
got=$(wall_ask /run/opencode "$cc_pid")
[[ $got == "$(wall_want closed)" ]] \
  || { printf "after Claude's restart, OpenCode's unit:\n%s\nwant\n%s\n" "$got" "$(wall_want closed)" >&2; exit 1; }
echo "  ok - Claude's unit started again: $oc_group's unit, started before, still reads none of it$wall_creds"
# the workspace helper, as its unit renders (the probe its own ExecStart)
hp=()
while IFS= read -r p; do hp+=("--property=$p"); done < <("$ABOX_TEST_HOOKS" internal helper-sandbox "$REPO" "$WALL")
grep -qx -- "--property=User=$WALL" <(printf '%s\n' "${hp[@]}") || { echo "the helper's lines name no account: ${hp[*]}" >&2; exit 1; }
got=$(systemd-run --wait --pipe --collect --quiet --unit="abox-workspace-probe-$$" "${hp[@]}" \
  --property="Environment=XDG_RUNTIME_DIR=/run/user/$WALL_UID" "$WALL_PROBE" "$WALL_HOME" "$cc_pid" </dev/null 2>&1) \
  || { echo "the helper's probe failed: $got" >&2; exit 1; }
[[ $got == "$(wall_want closed)" ]] || { printf "the workspace helper:\n%s\nwant\n%s\n" "$got" "$(wall_want closed)" >&2; exit 1; }
echo "  ok - the workspace helper reads none of $cc_group's, nor through the user manager"
# a plugin's import, as the core runs it: OpenCode's plugin's (its harness's folder open) and a staged one's (every
# harness's shut); a failed import's exit code comes back
for f in "$WALL_HOME/.config/opencode/plugin/index.js" "$WALL_HOME/.hindsight/.coding-agents.new-probe/index.js"; do
  got=$("$ABOX_TEST_HOOKS" internal as-agents-walled "$REPO" "$WALL" "$f" "$WALL_PROBE" "$WALL_HOME" "$cc_pid" </dev/null 2>&1) \
    || { echo "the import's probe failed: $got" >&2; exit 1; }
  [[ $got == "$(wall_want closed)"$'\nexit 0' ]] \
    || { printf "a plugin's import (%s):\n%s\nwant\n%s\nexit 0\n" "$f" "$got" "$(wall_want closed)" >&2; exit 1; }
done
got=$("$ABOX_TEST_HOOKS" internal as-agents-walled "$REPO" "$WALL" "$WALL_HOME/x.js" /bin/false </dev/null 2>&1) || true
[[ $got == "exit 1" ]] || { echo "a failed import's exit code did not come back: $got" >&2; exit 1; }
echo "  ok - a plugin's import, its harness's or staged, reads none of $cc_group's, nor through the user manager; a failure's exit code comes back"
# OpenCode's plugin's import runs in OpenCode's group, as its unit does (the agents' group supplementary);
# a staged one's in the agents' group alone
got=$("$ABOX_TEST_HOOKS" internal as-agents-walled "$REPO" "$WALL" "$WALL_HOME/.config/opencode/plugin/index.js" /usr/bin/groups </dev/null 2>&1) || true
[[ $got == "$oc_group $WALL"$'\nexit 0' ]] || { echo "OpenCode's plugin's import does not run in $oc_group, $WALL's supplementary: $got" >&2; exit 1; }
got=$("$ABOX_TEST_HOOKS" internal as-agents-walled "$REPO" "$WALL" "$WALL_HOME/.hindsight/.coding-agents.new-probe/index.js" /usr/bin/groups </dev/null 2>&1) || true
[[ $got == "$WALL"$'\nexit 0' ]] || { echo "a staged plugin's import does not run in $WALL's group alone: $got" >&2; exit 1; }
echo "  ok - a plugin's import runs in its harness's group ($oc_group), a staged one's in the agents'"
wall_cleanup

echo "== agentd's control socket: root connects, no other account does"
# the shipped unit as it is, its path and its service renamed for the probe; the service never accepts, so a
# connection waits in the socket's queue: connect() alone says who may talk to agentd
ctl_active=1
ctl_sock="/run/$CTL_ID/socket"
sed -e "s|/run/abox-control/socket|$ctl_sock|" -e "s|abox-agentd\.service|$CTL_ID.service|g" -e "s|__ABOX_TREE__|$REPO|" \
  "$REPO/systemd/abox-control.socket" > "/etc/systemd/system/$CTL_ID.socket"
printf '[Service]\nExecStart=/bin/sleep 60\n' > "/etc/systemd/system/$CTL_ID.service"
systemctl daemon-reload
systemctl start "$CTL_ID.socket"
[[ "$(stat -c '%U:%G %a' "$ctl_sock")" == "root:root 600" && "$(stat -c '%U %a' "/run/$CTL_ID")" == "root 700" ]] \
  || { echo "the control socket is not root's alone: $(stat -c '%U:%G %a' "/run/$CTL_ID" "$ctl_sock")" >&2; exit 1; }
ctl_connect='import socket,sys; s=socket.socket(socket.AF_UNIX); s.settimeout(3); s.connect(sys.argv[1])'
python3 -c "$ctl_connect" "$ctl_sock" || { echo "root cannot connect to the control socket" >&2; exit 1; }
for who in "$NAME" nobody; do
  got=$(runuser -u "$who" -- python3 -c "$ctl_connect" "$ctl_sock" 2>&1) && { echo "$who connected to the control socket" >&2; exit 1; }
  [[ $got == *PermissionError* ]] || { echo "$who: not refused with EACCES: $got" >&2; exit 1; }
done
ctl_cleanup
echo "  ok - root connects to the control socket; the service account and nobody are refused (EACCES)"

echo "== the standby file: root's, 0644, read by every account; only root turns it on or off"
sb_root=$(mktemp -d /tmp/abox-privileged-standby.XXXXXX)
chmod 0755 "$sb_root"
mkdir -p "$sb_root/etc/abox"
printf '{"schema":"abox/instance@1","schema_version":1}\n' > "$sb_root/etc/abox/instance.json"
printf '{"schema_version":4}\n' > "$sb_root/etc/abox/config.json"
ABOX_ROOT="$sb_root" "$ABOX_TEST_BIN" standby on >/dev/null || { echo "abox standby on failed as root" >&2; exit 1; }
[[ "$(stat -c '%U:%G %a %s' "$sb_root/etc/abox/STANDBY")" == "root:root 644 0" ]] \
  || { echo "STANDBY is not root's, 0644, empty: $(stat -c '%U:%G %a %s' "$sb_root/etc/abox/STANDBY")" >&2; exit 1; }
runuser -u "$NAME" -- test -r "$sb_root/etc/abox/STANDBY" || { echo "$NAME cannot read STANDBY" >&2; exit 1; }
got=$(runuser -u "$NAME" -- env ABOX_ROOT="$sb_root" "$ABOX_TEST_BIN" standby off 2>&1) && { echo "$NAME turned standby off" >&2; exit 1; }
[[ $got == *"this needs root"* && -e "$sb_root/etc/abox/STANDBY" ]] || { echo "$NAME: not refused as not root: $got" >&2; exit 1; }
ABOX_ROOT="$sb_root" "$ABOX_TEST_BIN" standby off >/dev/null || { echo "abox standby off failed as root" >&2; exit 1; }
[[ ! -e "$sb_root/etc/abox/STANDBY" ]] || { echo "standby off left STANDBY" >&2; exit 1; }
rm -rf "$sb_root"
echo "  ok - STANDBY is root's, 0644 and readable; an account that is not root is refused"

echo "== the firewall: abox's own table, loaded by its unit, and what it closes"
command -v nft >/dev/null || { echo "nftables is required" >&2; exit 1; }
[[ ! -e /etc/systemd/system/$FW ]] || { echo "$FW is there already" >&2; exit 1; }
fw_forward=$(cat /proc/sys/net/ipv4/ip_forward) fw_cookies=$(cat /proc/sys/net/ipv4/tcp_syncookies)
fw_reserved=$(cat /proc/sys/net/ipv4/ip_local_reserved_ports)
fw_active=1
fw_fail() { echo "the firewall: $*" >&2; nft list table inet abox >&2 || true; exit 1; }
fw_all=11 # the table's rules with an abox: comment
fw_rules() { nft list table inet abox 2>/dev/null | grep -c 'comment "abox: ' || true; }
nft 'table inet fwother { chain input { type filter hook input priority 0; policy accept; ip daddr 192.0.2.1 drop; }; }'
fw_other=$(nft list table inet fwother)
# the held accounts: the agents' (with a subordinate range that no file records) and the person's
for n in "${fw_users[@]}"; do useradd --system --no-create-home --shell /usr/sbin/nologin "$n"; done
fw_agent=$(id -u abox-fw-agent) fw_dev=$(id -u abox-fw-dev) fw_sub=1500000000
fw_unit() { sed "s|__ABOX_TREE__|$1|g; s|__ABOX_FIREWALL_HELD__|held={ $fw_agent, $fw_dev, $fw_sub-$((fw_sub + 65535)) }|g" "$REPO/systemd/$FW"; }
! nft -c -f "$REPO/config/firewall.nft" 2>/dev/null || fw_fail "the rules load with no account to hold"
fw_unit "$REPO" > "/etc/systemd/system/$FW"
systemctl daemon-reload
systemctl enable "$FW" 2>/dev/null
systemctl reload-or-restart "$FW" || fw_fail "it does not load"
[[ $(fw_rules) == "$fw_all" ]] || fw_fail "it holds $(fw_rules) rules, not $fw_all"
systemctl reload-or-restart "$FW" || fw_fail "it does not load twice"
[[ $(fw_rules) == "$fw_all" ]] || fw_fail "loaded twice, it holds $(fw_rules) rules, not $fw_all"
# another tool's flush leaves the unit active: the sync's reload brings the table back
nft delete table inet abox
systemctl is-active --quiet "$FW" || fw_fail "the unit is not active"
systemctl reload-or-restart "$FW"
[[ $(fw_rules) == "$fw_all" ]] || fw_fail "it did not come back after a flush"
echo "  ok - the unit loads the table's $fw_all rules, again on a reload and after a flush"
# a tree without the rules' file (a copy of the unit names none): the load fails, and is not skipped
fw_unit /nonexistent-tree | sed "/^RequiresMountsFor=/d" > /run/systemd/system/abox-privileged-fw.service
systemctl daemon-reload
! systemctl start abox-privileged-fw.service 2>/dev/null || fw_fail "a missing rules file passes"
systemctl reset-failed abox-privileged-fw.service
rm -f /run/systemd/system/abox-privileged-fw.service
systemctl daemon-reload
systemctl reload-or-restart "$FW" || fw_fail "it does not load again"
echo "  ok - the unit fails when the rules' file is missing"

# a box with three neighbours: fwext on an extension's bridge (abx-*), fwown on a bridge of the admin's, and fwlan, the
# local network, which also has a public address (203.0.113.2)
echo 1 > /proc/sys/net/ipv4/ip_forward
fw_six=0
if [[ -d /proc/sys/net/ipv6/conf ]]; then
  fw_six=1
  for n in default/disable_ipv6 all/disable_ipv6 all/forwarding; do fw_six_was+=("$n $(cat "/proc/sys/net/ipv6/conf/$n")"); done
  for n in all default; do echo 0 > "/proc/sys/net/ipv6/conf/$n/disable_ipv6"; done
  echo 1 > /proc/sys/net/ipv6/conf/all/forwarding
fi
fw_ns() { # fw_ns NS BRIDGE NET
  ip netns add "$1"
  ip link add "$2" type bridge
  ip addr add "$3.1/24" dev "$2"
  ip link set "$2" up
  ip link add "v$1" type veth peer name eth0 netns "$1"
  ip link set "v$1" master "$2" up
  ip -n "$1" addr add "$3.2/24" dev eth0
  ip -n "$1" link set lo up
  ip -n "$1" link set eth0 up
  ip -n "$1" route add default via "$3.1"
}
fw_ns fwext abx-test 10.251.1
fw_ns fwown other-test 10.251.2
ip netns add fwlan
ip link add fwlan0 type veth peer name eth0 netns fwlan
ip addr add 192.168.251.1/24 dev fwlan0
ip link set fwlan0 up
ip -n fwlan addr add 192.168.251.2/24 dev eth0
ip -n fwlan addr add 192.168.251.3/24 dev eth0
ip -n fwlan addr add 203.0.113.2/32 dev eth0
ip -n fwlan link set lo up
ip -n fwlan link set eth0 up
ip -n fwlan route add default via 192.168.251.1
ip route add 203.0.113.2/32 via 192.168.251.2
if (( fw_six )); then
  ip -6 addr add 2001:db8:1::1/64 dev abx-test nodad
  ip -n fwext -6 addr add 2001:db8:1::2/64 dev eth0 nodad
  ip -n fwext -6 route add default via 2001:db8:1::1
  ip -6 addr add 2001:db8:2::1/64 dev fwlan0 nodad
  ip -n fwlan -6 addr add 2001:db8:2::2/64 dev eth0 nodad
  ip -n fwlan -6 addr add fd37::2/128 dev eth0 nodad
  ip -n fwlan -6 route add default via 2001:db8:2::1
  ip -6 route add fd37::2/128 via 2001:db8:2::2
fi
fw_listen='import socket,sys,time
for a in sys.argv[1:]:
    h,p=a.rsplit(":",1); six=":" in h; s=socket.socket(socket.AF_INET6 if six else socket.AF_INET); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    if six: s.setsockopt(socket.IPPROTO_IPV6,socket.IPV6_V6ONLY,1)
    s.bind((h,int(p))); s.listen(64); globals()["s"+a]=s
print("up",flush=True); time.sleep(600)'
fw_up=$(mktemp -d /tmp/abox-privileged-fw.XXXXXX)
fw_ports=(0.0.0.0:4999)
(( ! fw_six )) || fw_ports+=(:::4998)
python3 -c "$fw_listen" "${fw_ports[@]}" 127.0.0.54:53 127.0.0.1:49391 > "$fw_up/box" & fw_pids+=($!)
for n in fwext fwown; do ip netns exec "$n" python3 -c "$fw_listen" "${fw_ports[@]}" > "$fw_up/$n" & fw_pids+=($!); done
fw_names=(192.168.251.2:53) # .3 is free for a connection from port 53
(( ! fw_six )) || fw_names+=(:::53)
ip netns exec fwlan python3 -c "$fw_listen" "${fw_ports[@]}" "${fw_names[@]}" > "$fw_up/fwlan" & fw_pids+=($!)
setpriv --reuid "$fw_agent" --clear-groups python3 -c "$fw_listen" 0.0.0.0:4996 0.0.0.0:49390 > "$fw_up/agent" & fw_pids+=($!)
ip netns exec fwlan python3 -c 'import socket
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind(("192.168.251.2",53)); print("up",flush=True)
while 1: d,a=u.recvfrom(99); u.sendto(d,a)' > "$fw_up/names" & fw_pids+=($!)
for _ in $(seq 50); do [[ $(cat "$fw_up"/* | grep -c up) == 6 ]] && break; sleep 0.1; done
rm -rf "$fw_up"
# an account's subordinate id in a user namespace, in the box's own network: root writes the map, as newuidmap does
fw_as_sub='import os,socket,sys
agent,sub=int(sys.argv[1]),int(sys.argv[2]); ready,go=os.pipe(),os.pipe(); pid=os.fork()
if pid==0:
    os.setgroups([]); os.setresgid(agent,agent,agent); os.setresuid(agent,agent,agent); os.unshare(os.CLONE_NEWUSER)
    os.write(ready[1],b"x"); os.read(go[0],1); os.setresuid(7,7,7)
    try: socket.create_connection((sys.argv[3],int(sys.argv[4])),3)
    except OSError: os._exit(1)
    os._exit(0)
os.close(ready[1]); assert os.read(ready[0],1)==b"x","no user namespace"
open(f"/proc/{pid}/uid_map","w").write(f"0 {agent} 1\n1 {sub} 65535\n"); os.write(go[1],b"x")
s=open(f"/proc/{pid}/uid_map").read(); assert str(sub) in s
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid,0)[1]))'
# fw_try FROM ADDRESS PORT: open or closed (FROM: a namespace, box, or the box as agent, dev or sub, the agents'
# subordinate id)
fw_try() {
  local in=()
  case $1 in
    box) ;;
    agent) in=(setpriv --reuid "$fw_agent" --clear-groups) ;;
    dev) in=(setpriv --reuid "$fw_dev" --clear-groups) ;;
    sub)
      python3 -c "$fw_as_sub" "$fw_agent" "$fw_sub" "$2" "$3" 2>/dev/null && echo open || echo closed
      return ;;
    *) in=(ip netns exec "$1") ;;
  esac
  "${in[@]}" python3 -c 'import socket,sys; socket.create_connection((sys.argv[1],int(sys.argv[2])),3)' "$2" "$3" 2>/dev/null \
    && echo open || echo closed
}
fw_want() { # fw_want WANT WHAT FROM ADDRESS [PORT]
  local got
  got=$(fw_try "$3" "$4" "${5:-4999}")
  [[ $got == "$1" ]] || fw_fail "$2 is $got, not $1"
}
fw_want closed "a stub's port other than 53" box 127.0.0.53
fw_want closed "the other stub's port other than 53" box 127.0.0.54
fw_want open "a stub's port 53" box 127.0.0.54 53
fw_want open "the box's own loopback" box 127.0.0.1
echo "  ok - systemd-resolved's stubs answer on port 53 alone"
# the web UI's ports on a person's computer, which a VM's tool forwards from the box
fw_want open "root's program on a port of the web UI's pages" box 127.0.0.1 49391
fw_want closed "an agent's program on a port of the web UI's pages" box 127.0.0.1 49390
fw_want closed "an agent's program on a port of the web UI's pages, by the box's address" box 192.168.251.1 49390
echo 2 > /proc/sys/net/ipv4/tcp_syncookies # each answer as for a busy port: the kernel's, with no account
fw_busy=$(fw_try box 127.0.0.1 49390)
echo "$fw_cookies" > /proc/sys/net/ipv4/tcp_syncookies
[[ $fw_busy == closed ]] || fw_fail "an agent's busy program on a port of the web UI's pages is $fw_busy, not closed"
echo 49000 > /proc/sys/net/ipv4/ip_local_reserved_ports
systemctl reload-or-restart "$FW"
[[ $(cat /proc/sys/net/ipv4/ip_local_reserved_ports) == 49000,49390-49399 ]] || fw_fail "the pages' ports are not reserved beside the admin's: $(cat /proc/sys/net/ipv4/ip_local_reserved_ports)"
echo "  ok - no agent's program answers on the ports of the web UI's pages, and none gets one by chance"
fw_want closed "the local network from an extension" fwext 192.168.251.2
fw_want closed "another bridge from an extension" fwext 10.251.2.2
fw_want closed "the bridge's gateway from an extension" fwext 10.251.1.1
fw_want closed "the box's address from an extension" fwext 192.168.251.1
fw_want open "a public address from an extension" fwext 203.0.113.2
fw_want open "an extension from the box" box 10.251.1.2
fw_want open "an extension from the local network (its published port)" fwlan 10.251.1.2
fw_want open "the local network from the admin's own bridge" fwown 192.168.251.2
fw_want open "the box from the admin's own bridge" fwown 10.251.2.1
echo "  ok - an extension's bridge reaches public addresses, not the box or the local network; the admin's own bridge is untouched"

if (( fw_six )); then
  # each family's neighbours are asked anew: a load that closed neighbour discovery would close the connections
  ip -6 neigh flush all >/dev/null 2>&1
  ip -n fwext -6 neigh flush all >/dev/null 2>&1
  fw_want open "an extension from the box, IPv6" box 2001:db8:1::2 4998
  fw_want open "a public address from an extension, IPv6" fwext 2001:db8:2::2 4998
  ip -6 neigh flush all >/dev/null 2>&1
  fw_want open "an extension's link-local address from the box" box "$(ip -n fwext -6 -o addr show eth0 scope link | awk '{ sub("/.*", "", $4); print $4 }')%abx-test" 4998
  fw_want closed "the bridge's gateway from an extension, IPv6" fwext 2001:db8:1::1 4998
  fw_want closed "the local network from an extension, IPv6" fwext fd37::2 4998
  echo "  ok - the same with IPv6, neighbour discovery and a link-local address included"
else
  echo "  skip - IPv6: this kernel has none"
fi

# the held accounts. fw_held WANT: the ways that the table closes, which are WANT
fw_held() {
  local who
  for who in agent dev sub; do
    fw_want "$1" "the local network from the account $who" "$who" 192.168.251.2
    (( ! fw_six )) || fw_want "$1" "the local network from the account $who, IPv6" "$who" fd37::2 4998
  done
  fw_want "$1" "an agent's program from the local network" fwlan 192.168.251.1 4996
  [[ $(fw_from_53) == "$1" ]] || fw_fail "an agent's program from the local network's port 53 is not $1"
}
# fw_from_53: the same connection, from the port of a name server
fw_from_53() {
  ip netns exec fwlan python3 -c 'import socket
socket.create_connection(("192.168.251.1",4996),3,("192.168.251.3",53))' 2>/dev/null && echo open || echo closed
}
fw_held closed
for n in agent dev sub; do
  fw_want open "the box's loopback from the account $n" "$n" 127.0.0.1
  fw_want open "the box by its own address from the account $n" "$n" 192.168.251.1
  fw_want open "an extension from the account $n" "$n" 10.251.1.2
  fw_want open "a public address from the account $n" "$n" 203.0.113.2
  fw_want open "a name server of the local network from the account $n" "$n" 192.168.251.2 53
  (( ! fw_six )) || fw_want open "a name server of the local network from the account $n, IPv6" "$n" fd37::2 53
done
setpriv --reuid "$fw_agent" --clear-groups python3 -c 'import socket
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.settimeout(3); u.sendto(b"q",("192.168.251.2",53)); u.recv(9)' \
  || fw_fail "a name lookup of the agents (UDP) has no answer"
fw_want closed "a container of the admin's from the agents" agent 10.251.2.2
fw_want open "the local network from root" box 192.168.251.2
fw_want open "root's program from the local network" fwlan 192.168.251.1
if (( fw_six )); then
  # the kernel's own packets go on: a neighbour is found again
  ip -6 neigh flush all >/dev/null 2>&1
  fw_want open "the local network from root, IPv6" box fd37::2 4998
fi
echo "  ok - the agents, the person and a subordinate id reach the box, name servers and public addresses, not the local network, and it does not reach their programs"

# raw packets of an extension's container (Docker gives it NET_RAW)
fw_raw='import socket,struct,sys,time
C,G,L="10.251.1.2","10.251.1.1","192.168.251.2"
mac=bytes.fromhex(sys.argv[1].replace(":",""))
p=socket.socket(socket.AF_PACKET,socket.SOCK_DGRAM,socket.htons(0x800)); p.bind(("eth0",0x800))
def ck(b):
    b+=b"\0"*(len(b)%2); t=sum(struct.unpack("!%dH"%(len(b)//2),b)); t=(t>>16)+(t&0xffff); t+=t>>16; return ~t&0xffff
def send(proto,src,dst,body):
    a,b=socket.inet_aton(src),socket.inet_aton(dst); h=struct.pack("!BBHHHBBH4s4s",69,0,20+len(body),7,0,64,proto,0,a,b)
    p.sendto(h[:10]+struct.pack("!H",ck(h))+h[12:]+body,("eth0",0x800,0,0,mac))
if sys.argv[2]=="forge": # a packet as the local network sent it, then an answer to it
    n=int(sys.argv[3]); u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind((C,n))
    send(17,L,C,struct.pack("!HHHH",9999,n,9,0)+b"x"); time.sleep(.3)
    try: u.sendto(b"%d"%n,(L,9999)); time.sleep(.1); u.sendto(b"%d"%n,(L,9999))
    except OSError: pass
else: # a TCP packet with no flags: does the port answer?
    n=int(sys.argv[3]); a,b=socket.inet_aton(C),socket.inet_aton(G)
    t=lambda c: struct.pack("!HHIIBBHHH",5555,n,1,1,0x50,0,1000,c,0)
    send(6,C,G,t(ck(a+b+struct.pack("!BBH",0,6,20)+t(0)))); p.settimeout(1); end=time.time()+1
    try:
        while time.time()<end:
            d=p.recv(2000)
            if d[9]==6 and d[12:16]==b and struct.unpack("!H",d[20:22])[0]==n: print("answers"); sys.exit()
    except OSError: pass
    print("silent")'
fw_mac=$(cat /sys/class/net/abx-test/address)
echo 2 > /proc/sys/net/ipv4/conf/abx-test/rp_filter # systemd's own default on Debian and Ubuntu
# fw_forge PORT: open when a forged packet brings a datagram from PORT to the local network
fw_forge() {
  local out
  out=$(mktemp /tmp/abox-privileged-fw.XXXXXX)
  ip netns exec fwlan python3 -c 'import socket,sys
u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); u.bind(("192.168.251.2",9999)); u.settimeout(4); print("up",flush=True)
try: print("got",u.recv(99).decode(),flush=True)
except OSError: pass' > "$out" &
  local pid=$!
  for _ in $(seq 50); do grep -q up "$out" && break; sleep 0.1; done
  ip netns exec fwext python3 -c "$fw_raw" "$fw_mac" forge "$1"
  wait "$pid" || true
  grep -q "got $1" "$out" && echo open || echo closed
  rm -f "$out"
}
fw_null() { ip netns exec fwext python3 -c "$fw_raw" "$fw_mac" null "$1"; }
[[ $(fw_forge 4401) == closed ]] || fw_fail "a forged source opens the local network to an extension"
nft flush chain inet abox prerouting
[[ $(fw_forge 4402) == open ]] || fw_fail "the forged source's test proves nothing: it does not pass without the rule either"
systemctl reload-or-restart "$FW"
[[ $(fw_null 4999) == silent && $(fw_null 4997) == silent ]] || fw_fail "the box answers a packet with no flags from an extension"
echo "  ok - a forged source opens nothing, and the box answers no invalid packet"

[[ "$(nft list table inet fwother)" == "$fw_other" ]] || fw_fail "another table changed"
systemctl disable --now "$FW" 2>/dev/null
! nft list table inet abox >/dev/null 2>&1 || fw_fail "its stop left the table"
[[ -z $(find /etc/systemd/system -name "$FW" -type l) ]] || fw_fail "its removal left a link"
[[ "$(nft list table inet fwother)" == "$fw_other" ]] || fw_fail "its stop changed another table"
# the same connections pass without the table, so it is what closed them
fw_want open "without the table, the local network from an extension" fwext 192.168.251.2
fw_want open "without the table, the bridge's gateway from an extension" fwext 10.251.1.1
fw_want open "without the table, a stub's port other than 53" box 127.0.0.53
fw_held open
fw_want open "without the table, a container of the admin's from the agents" agent 10.251.2.2
[[ $(fw_null 4997) == answers ]] || fw_fail "without the table, the box does not answer a packet with no flags"
echo "  ok - its stop deletes the table and leaves another tool's as it was"

# the package's own nftables.service flushes every table as it restarts: abox's comes back with it
systemctl start nftables.service
systemctl enable --now "$FW" 2>/dev/null
systemctl restart nftables.service
# its own start is a job of its own, right after the restart's
for _ in $(seq 50); do [[ $(fw_rules) == "$fw_all" ]] && break; sleep 0.1; done
[[ $(fw_rules) == "$fw_all" ]] || fw_fail "a restart of nftables.service left $(fw_rules) of its rules"
fw_cleanup
echo "  ok - a restart of nftables.service brings the table back"

echo "privileged smoke passed"
