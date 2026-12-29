#!/usr/bin/env bash
# sudo-shapes.sh [OUT]: every sudoers shape against the client's sudo scripts, on real sudo, in throwaway containers
# (never on a box): C sudo 1.9.16 (Debian trixie), C sudo 1.9.9 (Ubuntu 22.04), sudo-rs 0.2.13 (Ubuntu 26.04).
#
#   bash scripts/dev/sudo-shapes.sh                # prints the table
#   bash scripts/dev/sudo-shapes.sh tmp/X.out      # and keeps it
#
# Each row (from cli's TestDumpSudoScripts and TestSudoListDecide): the shape, the command, whether the client asks a
# password, and what it printed: its whole stdin must be DATA alone, never the password line.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work="$repo/tmp/sudo-shapes"
rm -rf "$work"
mkdir -p "$work/s"
arch=$(uname -m)
case $arch in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; esac
(
  cd "$repo/cli"
  ABOX_DUMP_SUDO_SCRIPTS="$work/s" go test -tags aboxtesthooks -count=1 -run '^TestDumpSudoScripts$' ./internal/remote/ >/dev/null
  GOOS=linux GOARCH=$arch go test -c -tags aboxtesthooks -o "$work/s/decide.test" ./internal/remote/
) || { echo "the scripts could not be dumped" >&2; exit 1; }
out=${1:-/dev/null}
for img in debian:trixie@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c \
  ubuntu:22.04@sha256:f8094bc50f643efc04935a4bc01e4050c7e117cfaefc6653c8215aa876f7762f \
  ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd; do
  timeout 600 docker run --rm -v "$work/s:/s:ro" -v "$repo/scripts/dev/sudo-shapes-box.sh:/box.sh:ro" "$img" sh /box.sh
done | tee "$out"
