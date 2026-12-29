#!/bin/sh
# Installs the abox client on this machine (macOS or Linux, arm64 or amd64). It needs curl and a SHA-256 tool, no root.
#
#   curl -fsSL https://github.com/taseenb/abox/releases/latest/download/install-client.sh | sh
#   sh install-client.sh [--prefix DIR] [--version X.Y.Z]
#
#   --prefix DIR     install to DIR/bin, the docs site to DIR/share/abox/docs (default ~/.local)
#   --version X.Y.Z  a release to install (default: the newest)
#
# It downloads abox_<version>_<os>_<arch> and SHA256SUMS from the same release, compares the SHA-256, and only then
# installs the binary (an existing one is kept as abox.prev); the same for abox-<version>-docs.tar.gz, the docs site
# `abox docs` serves. The checksum is served beside the file: it shows the
# download is intact, not who published it.
# ABOX_RELEASE_BASE may name a directory served on this machine (http://127.0.0.1:PORT/download) to try a release.
set -eu

die() { echo "install-client: $*" >&2; exit 1; }

main() { # called on the last line: a download that was cut short runs nothing
prefix=$HOME/.local
version=${ABOX_VERSION:-}
while [ $# -gt 0 ]; do
  case $1 in
    --prefix) [ $# -ge 2 ] || die "--prefix needs a directory"; prefix=$2; shift ;;
    --version) [ $# -ge 2 ] && [ -n "$2" ] || die "--version needs a version. To install the newest release, leave out --version"; version=$2; shift ;;
    -h|--help) sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
  shift
done

base=${ABOX_RELEASE_BASE:-https://github.com/taseenb/abox/releases/download}
bad_base() { die "ABOX_RELEASE_BASE may only name a directory served on this machine (http://127.0.0.1:PORT/download)"; }
authority=${base#*://}; authority=${authority%%/*}
case $base in
  https://github.com/taseenb/abox/releases/download) ;;
  http://127.0.0.1:*|http://localhost:*)   # host and a numeric port, nothing else: no user@ that would make the real host another
    case $authority in *[!0-9a-z.:]*) bad_base ;; esac
    case ${authority#*:} in ""|*[!0-9]*) bad_base ;; esac ;;
  *) bad_base ;;
esac
proto='=https' redir='=https'   # curl's --proto spelling: only https, also after a redirect
case $base in http://*) proto='=http' redir='=http' ;; esac

command -v curl >/dev/null 2>&1 || die "curl is not installed"
case $(uname -s) in Darwin) os=darwin ;; Linux) os=linux ;; *) die "there is no release for $(uname -s). Releases exist for macOS and Linux only" ;; esac
case $(uname -m) in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) die "there is no release for $(uname -m). Releases exist for amd64 and arm64 only" ;; esac
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
else die "neither sha256sum nor shasum is installed"; fi

fetch() { curl -fsSL --proto "$proto" --proto-redir "$redir" --max-time 300 --max-filesize 134217728 -o "$2" "$1" || die "cannot download $1"; }

if [ -z "$version" ]; then   # the newest release: where releases/latest redirects to, no API
  final=$(curl -fsSL --proto "$proto" --proto-redir "$redir" --max-time 60 -o /dev/null -w '%{url_effective}' "${base%/download}/latest") || die "cannot find the newest release"
  version=${final##*/tag/v}
fi
version=${version#v}
case $version in
  ""|*[!0-9A-Za-z.-]*|[!0-9]*|*..*) die "not a release version: $version" ;;
esac

name=abox_${version}_${os}_${arch}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/abox-install.XXXXXX") || die "cannot make a temporary directory"
new=$tmp/new
trap 'rm -rf "$tmp" "$new"' EXIT   # a signal must end the script (and so reach this), not run the cleanup and carry on
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
echo "install-client: abox $version for $os/$arch" >&2
fetch "$base/v$version/SHA256SUMS" "$tmp/SHA256SUMS"
fetch "$base/v$version/$name" "$tmp/$name"

listed() { awk -v n="$1" '{ f = $2; sub(/^\*/, "", f) } f == n { print $1; exit }' "$tmp/SHA256SUMS"; }
check() { # <name>: the file in $tmp matches its SHA256SUMS line
  want=$(listed "$1")
  case $want in *[!0-9a-fA-F]*|"") die "the SHA256SUMS of v$version does not list $1" ;; esac
  [ ${#want} -eq 64 ] || die "the SHA256SUMS of v$version does not list $1"
  [ "$(sum "$tmp/$1" | tr 'A-F' 'a-f')" = "$(echo "$want" | tr 'A-F' 'a-f')" ] || die "$1 does not match the SHA256SUMS of v$version, so nothing was installed"
}
check "$name"
chmod 755 "$tmp/$name"
[ "$("$tmp/$name" version 2>/dev/null)" = "abox $version" ] || die "the downloaded binary does not run on this machine, so nothing was installed"
docs=abox-$version-docs.tar.gz
if [ -n "$(listed "$docs")" ]; then
  fetch "$base/v$version/$docs" "$tmp/$docs"
  check "$docs"
  mkdir "$tmp/docs" && tar -xzf "$tmp/$docs" -C "$tmp/docs" && [ -f "$tmp/docs/index.html" ] || die "$docs is not the docs site, so nothing was installed"
else
  docs=""
fi

mkdir -p "$prefix/bin" || die "cannot make $prefix/bin"
place() { # <file> <name>: a whole copy beside its place, renamed over it, so that a failure leaves the abox that was there
  new=$(mktemp "$prefix/bin/.$2.XXXXXX") && cp "$1" "$new" && chmod 755 "$new" && mv -f "$new" "$prefix/bin/$2" || die "cannot install into $prefix/bin"
}
[ ! -e "$prefix/bin/abox" ] || place "$prefix/bin/abox" abox.prev
place "$tmp/$name" abox
echo "install-client: installed $prefix/bin/abox (abox $version)" >&2
if [ -n "$docs" ]; then
  mkdir -p "$prefix/share/abox" || die "cannot make $prefix/share/abox"
  rm -rf "$prefix/share/abox/docs" && mv "$tmp/docs" "$prefix/share/abox/docs" || die "cannot install the docs site into $prefix/share/abox"
  echo "install-client: installed the docs site in $prefix/share/abox/docs (abox docs)" >&2
else
  echo "install-client: release v$version has no docs site, so abox docs has nothing to show" >&2
fi
case :$PATH: in *:"$prefix/bin":*) ;; *) echo "install-client: add it to your PATH:  export PATH=\"$prefix/bin:\$PATH\"" >&2 ;; esac
echo "install-client: the checksum comes from the same release as the file. It shows that the download is intact, not who published it." >&2
echo "install-client: next, run abox add NAME user@host, then abox -b NAME version. See https://abox.my/docs/installation/client/." >&2
}
main "$@"
