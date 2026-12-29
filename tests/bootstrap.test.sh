#!/usr/bin/env bash
# lib/bootstrap.sh, the POSIX finder of install.sh (run under sh, dash on Debian): which binary it picks or why it
# refuses. No root, no network: uname, go and the binaries are stubs.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
WORK=$(mktemp -d /tmp/abox-bootstrap-test.XXXXXX)
trap 'rm -rf "$WORK"' EXIT
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

STUBS="$WORK/stubs"
mkdir -p "$STUBS"
cat > "$STUBS/uname" <<'S'
#!/bin/sh
case "$1" in -s) echo "${STUB_SYSTEM:-Linux}" ;; -m) echo "${STUB_MACHINE:-x86_64}" ;; *) echo Linux ;; esac
S
cat > "$STUBS/go" <<'S'
#!/bin/sh
echo "$1 GOWORK=${GOWORK:-unset}" >> "$STUB_LOG.env"
if [ "$1" = env ]; then echo "go${STUB_GO_VERSION:-1.27.3}"; exit 0; fi
out="" ver=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) shift; out=$1 ;;
    -ldflags) shift; ver=$(printf '%s' "$1" | sed -n 's/.*buildinfo\.Version=\([^ ]*\).*/\1/p') ;;
  esac
  shift
done
[ -n "${STUB_GO_FAIL:-}" ] && exit 1
if [ -n "${STUB_GO_NOEXEC:-}" ]; then printf 'not a program\n' > "$out"; echo "$out" >> "$STUB_LOG"; exit 0; fi
printf '#!/bin/sh\necho "abox %s"\n' "$ver" > "$out"
chmod +x "$out"
echo "$out" >> "$STUB_LOG"
S
chmod +x "$STUBS/uname" "$STUBS/go"
export PATH="$STUBS:$PATH" STUB_LOG="$WORK/go.log" TMPDIR="$WORK/tmp"
mkdir -p "$TMPDIR"

binary() { # FILE VERSION: a binary that says abox VERSION
  mkdir -p "$(dirname "$1")"
  printf '#!/bin/sh\necho "abox %s"\n' "$2" > "$1"
  chmod +x "$1"
}

tree() { # a tree of an invented release with dist/ (amd64): the release build and the test build
  rm -rf "$WORK/t"
  mkdir -p "$WORK/t/lib" "$WORK/t/cli"
  cp "$REPO/lib/bootstrap.sh" "$WORK/t/lib/"
  printf '0.9.0\n' > "$WORK/t/VERSION"
  printf 'module x\n\ngo 1.24.0\n' > "$WORK/t/cli/go.mod"
  touch -d '2 hours ago' "$WORK/t/cli/go.mod"
  binary "$WORK/t/dist/abox_0.9.0_linux_amd64" 0.9.0
  binary "$WORK/t/dist/abox-testhooks_0.9.0_linux_amd64" 0.9.0
}

find_() {
  env "$@" sh -c '. "$1/lib/bootstrap.sh"; abox_bootstrap_find "$1" || exit 1; echo "bin=$ABOX_BOOTSTRAP_BIN built=${ABOX_BINARY_BUILT:-}"
    [ -z "${ABOX_BINARY_BUILT_PID:-}" ] || [ "$ABOX_BINARY_BUILT_PID" = "$$" ] || echo "pid=$ABOX_BINARY_BUILT_PID, not $$"' sh "$WORK/t"
}

echo "== dist/ when it says this release; the test build under ABOX_TEST=1"
tree
out=$(find_ ABOX_TEST=0) || fail "$out"
[[ "$out" == "bin=$WORK/t/dist/abox_0.9.0_linux_amd64 built=" ]] || fail "$out"
out=$(find_ ABOX_TEST=1) || fail "$out"
[[ "$out" == "bin=$WORK/t/dist/abox-testhooks_0.9.0_linux_amd64 built=" ]] || fail "$out"
binary "$WORK/t/dist/abox_0.9.0_linux_amd64" 0.8.0
if out=$(find_ ABOX_TEST=0 2>&1); then fail "another release's dist binary was taken: $out"; fi
grep -qF 'reports "abox 0.8.0" as its version, not "abox 0.9.0"' <<<"$out" || fail "$out"
binary "$WORK/t/dist/abox-testhooks_0.9.0_linux_amd64" 0.8.0
if out=$(find_ ABOX_TEST=1 2>&1); then fail "another release's test build was taken: $out"; fi
grep -qF 'abox-testhooks_0.9.0_linux_amd64 reports "abox 0.8.0" as its version, not "abox 0.9.0"' <<<"$out" || fail "$out"
rm "$WORK/t/dist/abox-testhooks_0.9.0_linux_amd64"
binary "$WORK/t/dist/abox_0.9.0_linux_amd64" 0.9.0
if out=$(find_ ABOX_TEST=1 2>&1); then fail "a test ran the release build: $out"; fi
grep -qF "no abox binary for linux/amd64 in $WORK/t/dist (abox-testhooks_0.9.0_linux_amd64)" <<<"$out" || fail "$out"
ok "dist/ is taken only when it says abox VERSION; a test takes the test build or nothing"

echo "== a stale dist/ is refused in a test"
tree
mkdir -p "$WORK/t/cli/testdata"
touch "$WORK/t/cli/testdata/golden.txt"
out=$(find_ ABOX_TEST=1 2>&1) || fail "test data newer than the binary made it stale: $out"
touch "$WORK/t/cli/newer.go"
if out=$(find_ ABOX_TEST=1 2>&1); then fail "a stale dist binary was taken: $out"; fi
grep -qF "abox-testhooks_0.9.0_linux_amd64 is older than the Go sources under $WORK/t/cli. Rebuild it with scripts/build.sh --testhooks" <<<"$out" || fail "$out"
out=$(find_ ABOX_TEST=0) || fail "outside a test the age is not checked: $out"
ok "older than the Go sources: refused under ABOX_TEST=1 only"

echo "== a parent's build is reused only when it is this release's abox-binary.* build"
tree
binary "$WORK/tmp/abox-binary.parent/abox_0.9.0_linux_amd64" 0.9.0
out=$(find_ ABOX_TEST=0 ABOX_BINARY_BUILT="$WORK/tmp/abox-binary.parent/abox_0.9.0_linux_amd64") || fail "$out"
[[ "$out" == "bin=$WORK/tmp/abox-binary.parent/abox_0.9.0_linux_amd64 "* ]] || fail "$out"
binary "$WORK/elsewhere/abox" 0.9.0
out=$(find_ ABOX_TEST=0 ABOX_BINARY_BUILT="$WORK/elsewhere/abox") || fail "$out"
[[ "$out" == "bin=$WORK/t/dist/"* ]] || fail "an ABOX_BINARY_BUILT outside an abox-binary.* directory was taken: $out"
binary "$WORK/tmp/abox-binary.old/abox" 0.8.0
out=$(find_ ABOX_TEST=0 ABOX_BINARY_BUILT="$WORK/tmp/abox-binary.old/abox") || fail "$out"
[[ "$out" == "bin=$WORK/t/dist/"* ]] || fail "another release's build was taken: $out"
ok "a parent's build of this release, and nothing else named so"

echo "== a checkout builds with the local Go into a private directory; never the installed binary"
tree
rm -rf "$WORK/t/dist"
: > "$STUB_LOG"
out=$(find_ ABOX_TEST=0) || fail "$out"
built=$(cat "$STUB_LOG")
# the build is this shell's (ABOX_BINARY_BUILT_PID is its pid: only the process it names removes the build)
[[ "$built" == "$WORK/tmp/abox-binary."*"/abox_0.9.0_linux_amd64" && "$out" == "bin=$built built=$built" ]] || fail "$out / $built"
out=$(find_ ABOX_TEST=0 ABOX_BINARY_BUILT="$built" ABOX_BINARY_BUILT_PID=1) || fail "$out"
[[ "$out" == "bin=$built built=$built"$'\n'"pid=1, not "* ]] || fail "a reused build was taken as this shell's: $out"
[[ "$("$built" version)" == "abox 0.9.0" ]] || fail "the build does not say its release"
[[ "$(sort -u "$STUB_LOG.env")" == $'build GOWORK=off\nenv GOWORK=off' ]] || fail "go ran without GOWORK=off: $(cat "$STUB_LOG.env")"
if out=$(find_ ABOX_TEST=0 STUB_GO_VERSION=1.23.4 2>&1); then fail "a Go older than go.mod built: $out"; fi
grep -qF "The Go here (go1.23.4) cannot build one, because cli/go.mod needs go1.24.0 or newer" <<<"$out" || fail "$out"
if out=$(find_ ABOX_TEST=0 STUB_GO_VERSION=1.24 2>&1); then fail "go1.24 counted as at least go1.24.0: $out"; fi
n=$(ls -d "$WORK/tmp"/abox-binary.* | wc -l)
if out=$(find_ ABOX_TEST=0 STUB_GO_FAIL=1 2>&1); then fail "a failed build was taken: $out"; fi
grep -qF "could not build the abox binary with go1.27.3" <<<"$out" || fail "$out"
[[ "$(ls -d "$WORK/tmp"/abox-binary.* | wc -l)" == "$n" ]] || fail "a failed build left its directory"
# a build that does not run here (a noexec TMPDIR) is refused and removed, never exec'd
: > "$STUB_LOG"
if out=$(find_ ABOX_TEST=0 STUB_GO_NOEXEC=1 2>&1); then fail "a build that does not run was taken: $out"; fi
grep -qF "the abox binary built in $WORK/tmp does not run here. Its version command printed \"nothing\"" <<<"$out" || fail "$out"
[[ ! -e "$(dirname "$(cat "$STUB_LOG")")" ]] || fail "the build that does not run was left behind"
if out=$(find_ ABOX_TEST=1 2>&1); then fail "a test built: $out"; fi
grep -qF "no abox binary for linux/amd64 in $WORK/t/dist (abox-testhooks_0.9.0_linux_amd64). Install from a release tree" <<<"$out" || fail "$out"
ok "build (never reading a go.work; this shell's own), Go too old, failed build, a build that does not run, no build in a test"

echo "== another machine, another system, no VERSION"
tree
if out=$(find_ STUB_MACHINE=riscv64 2>&1); then fail "$out"; fi
grep -qF "this machine is riscv64. The abox binary exists only for x86_64 and aarch64" <<<"$out" || fail "$out"
out=$(find_ ABOX_TEST=1 STUB_MACHINE=aarch64 2>&1) && fail "an amd64 binary was taken on aarch64: $out"
grep -qF "abox-testhooks_0.9.0_linux_arm64" <<<"$out" || fail "$out"
if out=$(find_ STUB_SYSTEM=Darwin 2>&1); then fail "$out"; fi
grep -qF "runs on Linux" <<<"$out" || fail "$out"
: > "$WORK/t/VERSION"
if out=$(find_ 2>&1); then fail "$out"; fi
grep -qF "no VERSION file in $WORK/t" <<<"$out" || fail "$out"
ok "each refusal says what is missing"

echo "== install.sh hands the binary the install, with its tree"
tree
cat > "$WORK/t/dist/abox_0.9.0_linux_amd64" <<'S'
#!/bin/sh
[ "$1" = version ] && { echo "abox 0.9.0"; exit 0; }
echo "args: $*"
echo "src=$ABOX_SRC box=$ABOX_INSTALL_BOX"
S
cp "$REPO/install.sh" "$WORK/t/install.sh"
cp "$REPO/lib/install.sh" "$WORK/t/lib/install.sh"
out=$(ABOX_TEST=0 ABOX_SRC=/opt/abox sh "$WORK/t/install.sh" --check --admin-user tester) || fail "$out"
[[ "$out" == "args: install --source $WORK/t --check --admin-user tester"$'\n'"src=$WORK/t box=1" ]] || fail "$out"
out=$(ABOX_TEST=0 bash "$WORK/t/lib/install.sh" --source "$WORK/t" --check) || fail "$out"
[[ "$out" == "args: install --source $WORK/t --source $WORK/t --check"$'\n'"src=$WORK/t box=1" ]] || fail "$out"
ok "install.sh and lib/install.sh exec the binary with --source TREE, ABOX_SRC=TREE and ABOX_INSTALL_BOX=1"

echo "bootstrap tests passed"
