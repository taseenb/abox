# shellcheck shell=sh
# lib/bootstrap.sh (POSIX sh, sourced by install.sh and lib/install.sh): abox_bootstrap_find TREE finds the abox binary
# of a tree, never the installed one (a checkout of the installed VERSION must build), and sets ABOX_BOOTSTRAP_BIN, or
# says why not on stderr and fails.
#
# The order: a parent's build (ABOX_BINARY_BUILT); TREE/dist/abox_VERSION_linux_ARCH when it says "abox VERSION" (under
# ABOX_TEST=1 the test build, dist/abox-testhooks_VERSION_linux_ARCH of scripts/build.sh --testhooks, not older than the
# Go sources: a release ignores the test switches, and a release tree has no test build); a build with the local Go in a private abox-binary.* directory, exported
# as ABOX_BINARY_BUILT with ABOX_BINARY_BUILT_PID: only the shell with that pid removes it once the binary is installed,
# and a failed or unrunnable build is removed at once. Mirrors BinaryPlan in cli/internal/life/preflight.go.
# GOWORK=off: a go.work above the tree (in a world-writable /tmp) must not replace a module.

_abox_refuse() {
  echo "abox: $*. Nothing was changed" >&2
}

_abox_bootstrap_says() {
  "$1" version 2>/dev/null | head -n 1
}

# dotted versions compared as sort -V does (a prefix comes first: 1.24 before 1.24.0)
_abox_version_ge() {
  awk -v h="$1" -v n="$2" 'BEGIN {
    nh = split(h, a, "."); nn = split(n, b, ".")
    for (i = 1; i <= nh && i <= nn; i++) { if (a[i] + 0 > b[i] + 0) exit 0; if (a[i] + 0 < b[i] + 0) exit 1 }
    exit (nh >= nn) ? 0 : 1
  }'
}

abox_bootstrap_find() {
  _abt=$1
  ABOX_BOOTSTRAP_BIN=""
  if [ "$(uname -s)" != Linux ]; then
    _abox_refuse "the abox installer runs on Linux, on Ubuntu or Debian with systemd. This machine runs $(uname -s)"
    return 1
  fi
  _abv=$(tr -d '[:space:]' < "$_abt/VERSION" 2>/dev/null || true)
  if [ -z "$_abv" ]; then
    _abox_refuse "there is no VERSION file in $_abt"
    return 1
  fi
  case "$(uname -m)" in
    x86_64|amd64) _aba=amd64 ;;
    aarch64|arm64) _aba=arm64 ;;
    *) _abox_refuse "this machine is $(uname -m). The abox binary exists only for x86_64 and aarch64"; return 1 ;;
  esac
  if [ -n "${ABOX_BINARY_BUILT:-}" ] && [ -f "$ABOX_BINARY_BUILT" ] && [ -x "$ABOX_BINARY_BUILT" ]; then
    case "$(basename "$(dirname "$ABOX_BINARY_BUILT")")" in
      abox-binary.*)
        if [ "$(_abox_bootstrap_says "$ABOX_BINARY_BUILT")" = "abox $_abv" ]; then
          ABOX_BOOTSTRAP_BIN=$ABOX_BINARY_BUILT
          return 0
        fi ;;
    esac
  fi
  _abf="abox_${_abv}_linux_${_aba}"
  [ "${ABOX_TEST:-}" != 1 ] || _abf="abox-testhooks_${_abv}_linux_${_aba}"
  _abd="$_abt/dist/$_abf"
  if [ -f "$_abd" ]; then
    if [ "${ABOX_TEST:-}" = 1 ] && [ -d "$_abt/cli" ] && [ -n "$(find "$_abt/cli" -name testdata -prune -o -type f -newer "$_abd" -print 2>/dev/null | head -n 1)" ]; then
      _abox_refuse "$_abd is older than the Go sources under $_abt/cli. Rebuild it with scripts/build.sh --testhooks, as tests/run.sh does"
      return 1
    fi
    _abs=$(_abox_bootstrap_says "$_abd")
    if [ "$_abs" = "abox $_abv" ]; then
      ABOX_BOOTSTRAP_BIN=$_abd
      return 0
    fi
    _abox_refuse "$_abd reports \"${_abs:-nothing}\" as its version, not \"abox $_abv\". It is a binary of another release, or for another machine"
    return 1
  fi
  if [ "${ABOX_TEST:-}" != 1 ] && [ -f "$_abt/cli/go.mod" ] && command -v go >/dev/null 2>&1; then
    _abh=$(GOTOOLCHAIN=local GOWORK=off go env GOVERSION 2>/dev/null | sed -n 's/^[^0-9]*go\([0-9][0-9.]*\).*/\1/p' | head -n 1)
    _abn=$(awk '$1 == "go" { print $2; exit }' "$_abt/cli/go.mod" 2>/dev/null)
    if [ -n "$_abh" ] && { [ -z "$_abn" ] || _abox_version_ge "$_abh" "$_abn"; }; then
      _abdir=$(mktemp -d "${TMPDIR:-/tmp}/abox-binary.XXXXXX") || { _abox_refuse "could not create a directory for the abox binary"; return 1; }
      trap 'rm -rf "$_abdir"; exit 130' INT TERM HUP
      echo "   building the abox binary for linux/$_aba with go$_abh" >&2
      if ! (cd "$_abt/cli" && GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=$_aba GOFLAGS=-mod=readonly \
          go build -trimpath -buildvcs=false \
            -ldflags "-s -w -buildid= -X github.com/taseenb/abox/cli/internal/buildinfo.Version=$_abv" \
            -o "$_abdir/abox_${_abv}_linux_${_aba}" ./cmd/abox) >&2; then
        rm -rf "$_abdir"
        trap - INT TERM HUP
        _abox_refuse "could not build the abox binary with go$_abh"
        return 1
      fi
      trap - INT TERM HUP
      # a build that does not run here (TMPDIR mounted noexec) is refused before anything execs it
      _abs=$(_abox_bootstrap_says "$_abdir/abox_${_abv}_linux_${_aba}")
      if [ "$_abs" != "abox $_abv" ]; then
        rm -rf "$_abdir"
        _abox_refuse "the abox binary built in ${TMPDIR:-/tmp} does not run here. Its version command printed \"${_abs:-nothing}\". ${TMPDIR:-/tmp} may be mounted noexec. Set TMPDIR to a directory where root can run programs"
        return 1
      fi
      ABOX_BINARY_BUILT="$_abdir/abox_${_abv}_linux_${_aba}"
      ABOX_BINARY_BUILT_PID=$$
      export ABOX_BINARY_BUILT ABOX_BINARY_BUILT_PID
      # shellcheck disable=SC2034 # read by the script that sourced this file
      ABOX_BOOTSTRAP_BIN=$ABOX_BINARY_BUILT
      return 0
    fi
    if [ -n "$_abh" ]; then
      _abox_refuse "there is no abox binary for linux/$_aba in $_abt/dist (abox_${_abv}_linux_${_aba}). The Go here (go$_abh) cannot build one, because cli/go.mod needs go$_abn or newer. Install from a release tree, build one with scripts/build.sh on a machine with that Go and copy its dist/ here, or install that Go here"
    else
      _abox_refuse "there is no abox binary for linux/$_aba in $_abt/dist (abox_${_abv}_linux_${_aba}). The Go here prints no version for go env GOVERSION, and cli/go.mod needs go${_abn:-?} or newer. Install from a release tree, build one with scripts/build.sh on a machine with that Go and copy its dist/ here, or install that Go here"
    fi
    return 1
  fi
  _abox_refuse "there is no abox binary for linux/$_aba in $_abt/dist ($_abf). Install from a release tree, or build one with scripts/build.sh on a machine with Go and copy its dist/ here"
  return 1
}
