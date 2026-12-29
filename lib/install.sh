#!/bin/sh
# abox installer, as older callers name it (`bash TREE/lib/install.sh --source TREE [options]`): a POSIX bootstrap, as
# install.sh.
set -eu

HERE=$(cd "$(dirname "$0")/.." && pwd)
. "$HERE/lib/bootstrap.sh"
abox_bootstrap_find "$HERE" || exit 1
ABOX_SRC=$HERE
ABOX_INSTALL_BOX=1
export ABOX_SRC ABOX_INSTALL_BOX
exec "$ABOX_BOOTSTRAP_BIN" install --source "$HERE" "$@"
