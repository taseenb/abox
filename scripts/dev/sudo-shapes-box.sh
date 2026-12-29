#!/bin/sh
# sudo-shapes-box.sh: run by scripts/dev/sudo-shapes.sh inside a throwaway container, as root: real sudo, a test user u
# (password pw), one sudoers drop-in per shape, the client's scripts in /s.
set -u
[ -f /.dockerenv ] && [ -d /s ] || { echo "this changes sudo's rules and accounts: only sudo-shapes.sh runs it, in a container" >&2; exit 2; }
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq >/dev/null 2>&1 && apt-get install -y -qq sudo >/dev/null 2>&1 || { echo "apt failed"; exit 1; }
. /etc/os-release; echo "== $PRETTY_NAME, $(sudo --version | head -1)"
useradd -m -s /bin/bash u; echo 'u:pw' | chpasswd
printf '#!/bin/sh\nprintf "ran[%%s] stdin[%%s]" "$*" "$(cat | tr "\\n" "|")"\n' > /usr/local/bin/abox
cp /usr/local/bin/abox /tmp/inst.sh; chmod 755 /usr/local/bin/abox /tmp/inst.sh
as_u() { script=$1; shift; runuser -u u -- sh -c "$(cat "/s/$script")" sh "$@"; }
flow() { # kind words...
  kind=$1; shift
  sfx=; [ "$kind" = prog ] && sfx=-prog
  rm -rf /run/sudo/ts/* /var/run/sudo/ts/* 2>/dev/null
  as_u "probe$sfx" "$@" </dev/null >/tmp/listing 2>/dev/null; code=$?
  how=sudo
  if [ "$code" = 98 ]; then
    how=listing
    if ABOX_SUDO_LISTING=/tmp/listing /s/decide.test -test.run '^TestSudoListDecide$' >/dev/null 2>&1; then code=99; else code=97; fi
  fi
  case $code in
    0) asked=no; out=$(printf 'DATA' | as_u "root$sfx" "$@" 2>&1) ;;
    99) asked=no; out=$(printf 'DATA' | as_u "run$sfx" "$@" 2>&1) ;;
    97) asked=yes
        printf 'pw\n' | as_u verify >/dev/null 2>&1 || out="(verify rejected)"
        out=$(printf 'pw\nDATA' | as_u "withpw$sfx" "$@" 2>&1) ;;
    *) asked="probe exit $code"; out= ;;
  esac
  case $out in *pw\|*|*"[pw"*) out="LEAK: $out" ;; esac
  printf '%-48s | %-32s | asks: %-3s (%-7s) | %s\n' "$shape" "$*" "$asked" "$how" "$(printf '%s' "$out" | tr '\n' ' ')"
}
set_shape() { shape=$1; shift; printf '%s\n' "$@" > /etc/sudoers.d/t; chmod 440 /etc/sudoers.d/t; visudo -cq >/dev/null 2>&1 || echo "BAD SUDOERS: $shape"; }
EX='/usr/local/bin/abox auth set tok --secret-file -'
set_shape "NOPASSWD ALL" 'u ALL=(ALL) NOPASSWD: ALL'
flow abox status; flow prog /tmp/inst.sh x
set_shape "ALL with a password" 'u ALL=(ALL) ALL'
flow abox status; flow prog /tmp/inst.sh x
set_shape "ALL + NOPASSWD abox ext op *" 'u ALL=(ALL) ALL' 'u ALL=(root) NOPASSWD: /usr/local/bin/abox ext op *'
flow abox ext op x; flow abox status; flow prog /tmp/inst.sh x
set_shape "NOPASSWD abox ext op * first, then ALL" 'u ALL=(root) NOPASSWD: /usr/local/bin/abox ext op *' 'u ALL=(ALL) ALL'
flow abox ext op x
set_shape "only NOPASSWD abox ext op *" 'u ALL=(root) NOPASSWD: /usr/local/bin/abox ext op *'
flow abox ext op x; flow abox status
set_shape "ALL + NOPASSWD exact arguments" 'u ALL=(ALL) ALL' "u ALL=(root) NOPASSWD: $EX"
flow abox auth set tok --secret-file -; flow abox auth set tok --secret-file - x; flow abox status
set_shape "only NOPASSWD exact arguments" "u ALL=(root) NOPASSWD: $EX"
flow abox auth set tok --secret-file -; flow abox status
set_shape "ALL + NOPASSWD the program" 'u ALL=(ALL) ALL' 'u ALL=(root) NOPASSWD: /tmp/inst.sh *'
flow prog /tmp/inst.sh x; flow abox status
set_shape "ALL + NOPASSWD a Cmnd_Alias" 'Cmnd_Alias OPS = /usr/local/bin/abox ext op *' 'u ALL=(ALL) ALL' 'u ALL=(root) NOPASSWD: OPS'
flow abox ext op x
set_shape "ALL + NOPASSWD a glob in the middle" 'u ALL=(ALL) ALL' 'u ALL=(root) NOPASSWD: /usr/local/bin/abox * x'
flow abox ext op x
set_shape "timestamp_timeout=0, ALL with a password" 'Defaults timestamp_timeout=0' 'u ALL=(ALL) ALL'
flow abox status
set_shape "timestamp_timeout=0, ALL + NOPASSWD ext op *" 'Defaults timestamp_timeout=0' 'u ALL=(ALL) ALL' 'u ALL=(root) NOPASSWD: /usr/local/bin/abox ext op *'
flow abox ext op x
set_shape "Defaults!abox !authenticate, ALL" 'Defaults!/usr/local/bin/abox !authenticate' 'u ALL=(ALL) ALL'
flow abox status
