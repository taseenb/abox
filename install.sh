#!/bin/sh
# abox installer entry point.
#
#   sudo ./install.sh [--check] [--admin-user USER] [...]
#
# A POSIX bootstrap: it finds this release's abox binary (dist/, or a build with the local Go; lib/bootstrap.sh) and
# hands it the install (`abox install --source <this tree>`); `./install.sh --help` lists the options.
set -eu

SELF=$(readlink -f -- "$0" 2>/dev/null || printf '%s' "$0")
HERE=$(cd "$(dirname "$SELF")" && pwd)
. "$HERE/lib/bootstrap.sh"
abox_bootstrap_find "$HERE" || exit 1
# this tree is the one installed, whatever ABOX_SRC the environment has
ABOX_SRC=$HERE
ABOX_INSTALL_BOX=1
export ABOX_SRC ABOX_INSTALL_BOX
exec "$ABOX_BOOTSTRAP_BIN" install --source "$HERE" "$@"
