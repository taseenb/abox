#!/bin/sh
# abox uninstaller entry point.
#
#   sudo ./uninstall.sh [options]               abox uninstall [options]
#   sudo ./uninstall.sh --purge-retained [...]  abox purge-retained [...]
#
# This bootstrap runs the abox binary of its own tree, else the installed one when it is this release's. After a default
# uninstall the installed one is gone, so purge-retained runs from a release tree or a built checkout.
set -eu

here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
version=$(tr -d ' \t\r\n' < "$here/VERSION" 2>/dev/null || true)
if [ -z "$version" ]; then
  echo "abox: no VERSION in $here. Run the uninstaller from an abox release tree or checkout" >&2
  exit 1
fi
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "abox: this machine is $(uname -m); the abox binary exists for x86_64 and aarch64" >&2; exit 1 ;;
esac

# the suites' world (ABOX_TEST=1) runs the test build: a release reads no test switch
name="abox_${version}_linux_${arch}"
[ "${ABOX_TEST:-}" != 1 ] || name="abox-testhooks_${version}_linux_${arch}"
bin=""
if [ -f "$here/dist/$name" ] && [ -x "$here/dist/$name" ]; then
  bin="$here/dist/$name"
else
  installed="${ABOX_BIN:-${ABOX_TREE:-${ABOX_ROOT:-}/opt/abox}/bin}/abox"
  if [ -f "$installed" ] && [ -x "$installed" ] && [ "$("$installed" version 2>/dev/null || true)" = "abox $version" ]; then
    bin=$installed
  fi
fi
if [ -z "$bin" ]; then
  echo "abox: no abox binary of abox $version for linux/$arch at $here/dist/$name, and the installed binary is from another release. Run this from the release tree, or build the binary with scripts/build.sh --host" >&2
  exit 1
fi

case "${1:-}" in
  --purge-retained)
    shift
    exec "$bin" purge-retained "$@"
    ;;
  *)
    exec "$bin" uninstall "$@"
    ;;
esac
