#!/usr/bin/env bash
# The client's distribution chain against a directory served on this machine: scripts/release.sh builds a release from
# a throwaway git copy, install-client.sh installs it, `abox update` moves to a newer one and --rollback back.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
TMP=$(mktemp -d "${TMPDIR:-/tmp}/abox-client-test.XXXXXX")
SERVER_PID=""
cleanup() {
  [[ -z "$SERVER_PID" ]] || { kill "$SERVER_PID" 2>/dev/null || true; wait "$SERVER_PID" 2>/dev/null || true; }
  rm -rf "$TMP"
}
trap cleanup EXIT

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=tests/lib/host.sh
. "$REPO/tests/lib/host.sh"

for tool in git curl python3 go tar gzip; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is needed by this suite"
done
pin=$(awk '$1 == "go" { print $2; exit }' "$REPO/cli/go.mod")
export GOTOOLCHAIN="go$pin"
host_os=$(cd "$REPO/cli" && go env GOOS)
host_arch=$(cd "$REPO/cli" && go env GOARCH)
host="$host_os/$host_arch"
targets="$host"
for t in linux/amd64 linux/arm64; do [[ "$t" == "$host" ]] || targets="$targets $t"; done
version=$(tr -d '[:space:]' < "$REPO/VERSION")
base=${version%-dev}
patch=${base##*.}
newer="${base%.*}.$(( ${patch%%[a-z]*} + 1 ))"  # a split release (a letter at the end): the next patch number

mkrepo() { # <dir> <version>
  mkdir -p "$1"
  (cd "$REPO" && git ls-files -z --cached --others --exclude-standard) | (cd "$REPO" && tar --null -T - -cf -) | tar -xf - -C "$1"
  printf '%s\n' "$2" > "$1/VERSION"
  git -C "$1" init -q
  git -C "$1" add -A
  GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t git -C "$1" commit -q -m "release $2"
}
mkrepo "$TMP/repo" "$version"
mkrepo "$TMP/repo-newer" "$newer"
# a built docs site stands in for site/dist (building the real one needs npm and the network)
mkdir -p "$TMP/site/guide"
printf '<html>docs</html>\n' > "$TMP/site/index.html"
printf '<html>a page</html>\n' > "$TMP/site/guide/index.html"

echo "== scripts/release.sh builds, checks and uploads nothing"
(cd "$TMP/repo" && bash scripts/release.sh --rehearsal --site "$TMP/site" --out "$TMP/rel" >"$TMP/release.log" 2>&1) || { cat "$TMP/release.log" >&2; fail "release.sh failed"; }
for target in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
  [[ -x "$TMP/rel/abox_${version}_$target" ]] || fail "no binary for $target"
done
for f in "abox-$version-tree.tar.gz" "abox-$version-docs.tar.gz" install-client.sh SHA256SUMS; do [[ -s "$TMP/rel/$f" ]] || fail "no $f"; done
[[ "$(wc -l < "$TMP/rel/SHA256SUMS" | tr -d ' ')" == 7 ]] || fail "SHA256SUMS should list the four binaries, the tree, the docs site and the installer: $(cat "$TMP/rel/SHA256SUMS")"
for name in "abox_${version}_darwin_arm64" "abox-$version-tree.tar.gz" "abox-$version-docs.tar.gz" install-client.sh; do
  grep -qE "^[0-9a-f]{64} [ *]$name\$" "$TMP/rel/SHA256SUMS" || fail "SHA256SUMS does not list $name"
done
cmp -s "$TMP/rel/install-client.sh" "$REPO/install-client.sh" || fail "the release carries a different install-client.sh"
[[ "$(tar -xzOf "$TMP/rel/abox-$version-tree.tar.gz" VERSION)" == "$version" ]] || fail "the tree's VERSION is not $version"
grep -q "nothing was uploaded" "$TMP/release.log" || fail "release.sh does not say that it uploaded nothing"
for arch in amd64 arm64; do
  [[ "$(tar -xzOf "$TMP/rel/abox-$version-tree.tar.gz" "dist/abox_${version}_linux_$arch" | shasum -a 256 | cut -d' ' -f1)" \
      == "$(shasum -a 256 < "$TMP/rel/abox_${version}_linux_$arch" | cut -d' ' -f1)" ]] \
    || fail "the tree does not carry the release's own binary for linux/$arch"
done
[[ "$(tar -tzf "$TMP/rel/abox-$version-docs.tar.gz" | LC_ALL=C sort | tr '\n' ' ')" == "guide/index.html index.html " ]] \
  || fail "the docs archive is not the site's files, flat: $(tar -tzf "$TMP/rel/abox-$version-docs.tar.gz")"
ok "four binaries, a flat tree that carries the two Linux ones, the docs site, the installer and a SHA256SUMS that lists them"

echo "== the same commit gives the same files, made from anywhere"
# from outside the repository, with a relative --out and a CDPATH (which makes cd print where it went): the scripts'
# $(cd DIR && pwd) must not take that in
touch "$TMP/site/index.html"   # a later build of the same site: its time must not reach the archive
(cd "$TMP" && CDPATH=. bash repo/scripts/release.sh --rehearsal --site "$TMP/site" --out rel2 --targets "$targets" >"$TMP/release-rel.log" 2>&1) \
  || { cat "$TMP/release-rel.log" >&2; fail "a release with a relative --out failed"; }
for f in "abox-$version-tree.tar.gz" "abox-$version-docs.tar.gz" "abox_${version}_${host_os}_${host_arch}"; do
  cmp -s "$TMP/rel/$f" "$TMP/rel2/$f" || fail "$f differs between two builds of one commit"
done
ok "the tree and the binary are byte for byte the same, and a relative --out is the working directory's"

echo "== a release is refused when it should not be made"
mkrepo "$TMP/repo-dev" 9.9.9-dev   # its own -dev version: the repository's VERSION may be a release
(cd "$TMP/repo-dev" && bash scripts/release.sh --out "$TMP/nope" >/dev/null 2>&1) && fail "a -dev version was released without --rehearsal"
echo "dirty" > "$TMP/repo/untracked.txt"
(cd "$TMP/repo" && bash scripts/release.sh --rehearsal --out "$TMP/nope" >/dev/null 2>&1) && fail "a dirty tree was released"
rm -f "$TMP/repo/untracked.txt"
(cd "$TMP/repo" && bash scripts/release.sh --bogus >/dev/null 2>&1) && fail "an unknown option was accepted"
(cd "$TMP/repo-newer" && bash scripts/release.sh --out "$TMP/nope" --targets "$host" >"$TMP/release3.log" 2>&1) && fail "a release without the Linux binaries was made"
grep -q 'must include linux/' "$TMP/release3.log" || { cat "$TMP/release3.log" >&2; fail "release.sh did not say why it needs the Linux targets"; }
mkrepo "$TMP/repo-link" "$version"   # a tree that holds a link, which every client refuses
ln -s ../VERSION "$TMP/repo-link/cli/VERSION.link"
git -C "$TMP/repo-link" add -A
GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t git -C "$TMP/repo-link" commit -q -m link
(cd "$TMP/repo-link" && bash scripts/release.sh --rehearsal --out "$TMP/nope" >"$TMP/release4.log" 2>&1) && fail "a tree with a link was released"
grep -q 'cli/VERSION.link' "$TMP/release4.log" || { cat "$TMP/release4.log" >&2; fail "release.sh did not name the link it refused"; }
[[ ! -e "$TMP/nope" ]] || fail "a refused release left files behind"
ok "a -dev version, a dirty tree, an unknown option, a tree without the box's binaries and a tree with a link are refused"

(cd "$TMP/repo-newer" && bash scripts/release.sh --site "$TMP/site" --out "$TMP/rel-newer" --targets "$targets" >"$TMP/release2.log" 2>&1) || { cat "$TMP/release2.log" >&2; fail "release.sh failed for $newer"; }

serve="$TMP/serve"
mkdir -p "$serve/download/v$version" "$serve/download/v$newer"
cp "$TMP/rel/"* "$serve/download/v$version/"
cp "$TMP/rel-newer/"* "$serve/download/v$newer/"
printf '%s\n' "$version" > "$serve/LATEST_VERSION"
cat > "$TMP/server.py" <<'PY'
import http.server, os, sys
root, portfile = sys.argv[1], sys.argv[2]
class Handler(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *a, **k):
        super().__init__(*a, directory=root, **k)
    def do_GET(self):
        if self.path == "/latest":
            latest = open(os.path.join(root, "LATEST_VERSION")).read().strip()
            self.send_response(302)
            self.send_header("Location", "/tag/v" + latest)
            self.end_headers()
        elif self.path.startswith("/tag/"):
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"a release page")
        else:
            super().do_GET()
    def log_message(self, *a):
        pass
srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
open(portfile, "w").write(str(srv.server_port))
srv.serve_forever()
PY
python3 "$TMP/server.py" "$serve" "$TMP/port" &
SERVER_PID=$!
for _ in $(seq 1 50); do [[ -s "$TMP/port" ]] && break; sleep 0.1; done
[[ -s "$TMP/port" ]] || fail "the test server did not start"
BASE="http://127.0.0.1:$(cat "$TMP/port")/download"
export ABOX_RELEASE_BASE="$BASE"

echo "== install-client.sh installs the release, checked, without root"
HOME_OF_TEST="$TMP/home"; mkdir -p "$HOME_OF_TEST"
out=$(HOME="$HOME_OF_TEST" sh "$REPO/install-client.sh" --prefix "$TMP/prefix" --version "$version" 2>&1) || { echo "$out" >&2; fail "install-client.sh failed"; }
[[ "$("$TMP/prefix/bin/abox" version)" == "abox $version" ]] || fail "the installed binary says '$("$TMP/prefix/bin/abox" version)'"
[[ -n "$(find "$TMP/prefix/bin/abox" -maxdepth 0 -perm 755)" ]] || fail "the binary is not 0755"
grep -q "add it to your PATH" <<<"$out" || fail "no PATH hint for a directory that is not on PATH"
grep -q "not who published it" <<<"$out" || fail "the limit of a checksum is not stated"
for leftover in "${TMPDIR:-/tmp}"/abox-install.*; do
  [[ ! -e "$leftover" ]] || fail "the installer left its temporary directory behind: $leftover"
done
cmp -s "$TMP/prefix/share/abox/docs/guide/index.html" "$TMP/site/guide/index.html" || fail "the docs site was not installed in PREFIX/share/abox/docs"
grep -q "installed the docs site" <<<"$out" || fail "the docs site's install is not reported: $out"
ok "installed, 0755, the docs site beside it, with the PATH hint and the honest limit"

echo "== without --version it finds the newest release the way GitHub's redirect says"
out=$(HOME="$HOME_OF_TEST" sh "$REPO/install-client.sh" --prefix "$TMP/prefix2" 2>&1) || { echo "$out" >&2; fail "install-client.sh failed without --version"; }
[[ "$("$TMP/prefix2/bin/abox" version)" == "abox $version" ]] || fail "the newest release is $version"
ok "the newest release was found and installed"

echo "== running it again keeps the previous binary"
cp "$TMP/prefix2/bin/abox" "$TMP/first-binary"
HOME="$HOME_OF_TEST" sh "$REPO/install-client.sh" --prefix "$TMP/prefix2" >/dev/null 2>&1 || fail "the second run failed"
cmp -s "$TMP/prefix2/bin/abox.prev" "$TMP/first-binary" || fail "abox.prev is not the binary that was there"
ok "abox.prev is the one that was replaced"

echo "== a failure on the way leaves the abox that was there, and a cut download runs nothing"
mkdir -p "$TMP/mvbin"
printf '#!/bin/sh\nfor to; do :; done\ncase $to in */bin/abox) echo "mv: no space" >&2; exit 1 ;; esac\nexec /bin/mv "$@"\n' > "$TMP/mvbin/mv"; chmod +x "$TMP/mvbin/mv"
if PATH="$TMP/mvbin:$PATH" sh "$REPO/install-client.sh" --prefix "$TMP/prefix2" >"$TMP/mv.log" 2>&1; then fail "a failed rename was not reported"; fi
cmp -s "$TMP/prefix2/bin/abox" "$TMP/first-binary" || fail "a failed install did not leave the abox that was there"
[[ "$(ls -A "$TMP/prefix2/bin" | tr '\n' ' ')" == "abox abox.prev " ]] || fail "a failed install left files: $(ls -A "$TMP/prefix2/bin")"
sed '$d' "$REPO/install-client.sh" | sh -s -- --prefix "$TMP/prefix-cut" --version "$version" >/dev/null 2>&1 || true
[[ ! -e "$TMP/prefix-cut" ]] || fail "a script without its last line installed something"
ok "a failed rename keeps abox, and a script that is cut short installs nothing"

echo "== what it must refuse, it refuses, and installs nothing"
tampered() { # a copy of the served directory whose binary no longer matches the checksums
  cp -R "$serve" "$TMP/serve-bad"
  printf 'tampered' >> "$TMP/serve-bad/download/v$version/abox_${version}_${host_os}_${host_arch}"
}
tampered
python3 "$TMP/server.py" "$TMP/serve-bad" "$TMP/port-bad" &
BAD_PID=$!
for _ in $(seq 1 50); do [[ -s "$TMP/port-bad" ]] && break; sleep 0.1; done
if ABOX_RELEASE_BASE="http://127.0.0.1:$(cat "$TMP/port-bad")/download" sh "$REPO/install-client.sh" --prefix "$TMP/prefix3" --version "$version" >"$TMP/bad.log" 2>&1; then
  kill "$BAD_PID" 2>/dev/null || true; fail "a binary that does not match SHA256SUMS was installed"
fi
grep -q "does not match" "$TMP/bad.log" || fail "the mismatch is not explained: $(cat "$TMP/bad.log")"
[[ ! -e "$TMP/prefix3/bin/abox" ]] || fail "a refused download left a binary"
kill "$BAD_PID" 2>/dev/null || true
wait "$BAD_PID" 2>/dev/null || true
sed -i.bak "/abox_${version}_${host_os}_${host_arch}/d" "$serve/download/v$version/SHA256SUMS" && rm -f "$serve/download/v$version/SHA256SUMS.bak"
if sh "$REPO/install-client.sh" --prefix "$TMP/prefix4" --version "$version" >"$TMP/unlisted.log" 2>&1; then fail "a binary that SHA256SUMS does not list was installed"; fi
grep -q "does not list" "$TMP/unlisted.log" || fail "not explained: $(cat "$TMP/unlisted.log")"
printf 'abc123  abox_%s_%s_%s\n' "$version" "$host_os" "$host_arch" > "$serve/download/v$version/SHA256SUMS"
if sh "$REPO/install-client.sh" --prefix "$TMP/prefix4" --version "$version" >"$TMP/short.log" 2>&1; then fail "a binary with a short hash in SHA256SUMS was installed"; fi
grep -q "does not list" "$TMP/short.log" || fail "not explained: $(cat "$TMP/short.log")"
cp "$TMP/rel/SHA256SUMS" "$serve/download/v$version/SHA256SUMS"
mkdir -p "$TMP/fakebin"
printf '#!/bin/sh\ncase "$1" in -s) echo Plan9 ;; -m) echo mips ;; esac\n' > "$TMP/fakebin/uname"; chmod +x "$TMP/fakebin/uname"
if PATH="$TMP/fakebin:$PATH" sh "$REPO/install-client.sh" --prefix "$TMP/prefix5" >"$TMP/os.log" 2>&1; then fail "an unsupported OS was accepted"; fi
grep -q "macOS and Linux only" "$TMP/os.log" || fail "not explained: $(cat "$TMP/os.log")"
for mirror in https://mirror.example.com/download https://github.com/someone/abox/releases/download; do
  if ABOX_RELEASE_BASE="$mirror" sh "$REPO/install-client.sh" --prefix "$TMP/prefix6" --version "$version" >"$TMP/base.log" 2>&1; then fail "$mirror was accepted"; fi
  grep -q "served on this machine" "$TMP/base.log" || fail "not explained: $(cat "$TMP/base.log")"
done
# a base that only looks like this machine: userinfo makes the real host a remote one
for sneaky in "http://127.0.0.1:80@evil.example/download" "http://localhost:80@evil.example/download" "http://127.0.0.1:80.evil.example/download" "http://127.0.0.1:x/download" "http://user:pw@127.0.0.1:80/download"; do
  if ABOX_RELEASE_BASE="$sneaky" sh "$REPO/install-client.sh" --prefix "$TMP/prefix6" --version "$version" >"$TMP/sneaky.log" 2>&1; then fail "$sneaky was accepted"; fi
  grep -q "served on this machine" "$TMP/sneaky.log" || fail "$sneaky was not refused as a base that is not this machine: $(cat "$TMP/sneaky.log")"
done
for bad in "../x" "1.0..0" "latest" "0.5.0/x" ""; do
  if sh "$REPO/install-client.sh" --prefix "$TMP/prefix7" --version "$bad" >/dev/null 2>&1; then fail "version '$bad' was accepted"; fi
done
if sh "$REPO/install-client.sh" --bogus >/dev/null 2>&1; then fail "an unknown option was accepted"; fi
mkdir -p "$TMP/sigbin"
printf '#!/bin/sh\nkill -TERM "$PPID"\nexit 0\n' > "$TMP/sigbin/curl"; chmod +x "$TMP/sigbin/curl"
set +e
PATH="$TMP/sigbin:$PATH" sh "$REPO/install-client.sh" --prefix "$TMP/prefix8" --version "$version" >"$TMP/sig.log" 2>&1
sig_code=$?
set -e
[[ "$sig_code" == 143 ]] || fail "a SIGTERM should end the installer with 143, it ended with $sig_code: $(cat "$TMP/sig.log")"
for leftover in "${TMPDIR:-/tmp}"/abox-install.*; do
  [[ ! -e "$leftover" ]] || fail "a signal left the temporary directory behind: $leftover"
done
[[ ! -e "$TMP/prefix8/bin/abox" ]] || fail "a signalled installer installed something"
for p in prefix3 prefix4 prefix5 prefix6 prefix7; do [[ ! -e "$TMP/$p/bin/abox" ]] || fail "$p got a binary"; done
ok "a tampered binary, an unlisted one, another OS, a mirror, a base that only looks local, bad versions and options, a signal: all refused, nothing installed"

echo "== abox update moves this machine to the newest release, keeps the old one, and --rollback goes back"
if is_box; then
  # a release build on a box updates the box itself, as root: this machine's update is a developer's machine's
  box_skip "abox update of a client (a release build here updates the box, as root)"
  echo "client suite passed"
  exit 0
fi
printf '%s\n' "$newer" > "$serve/LATEST_VERSION"
abox="$TMP/prefix2/bin/abox"
mkdir -p "$TMP/notabox"
client() { env HOME="$HOME_OF_TEST" XDG_CONFIG_HOME="$HOME_OF_TEST/.config" ABOX_ROOT="$TMP/notabox" ABOX_BOX= "$abox" "$@"; }
[[ "$(client self version --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])')" == "$version" ]] || fail "self version"
out=$(client update 2>&1) || { echo "$out" >&2; fail "update failed"; }
[[ "$("$abox" version)" == "abox $newer" ]] || fail "after the update abox says '$("$abox" version)'"
[[ "$("$abox.prev" version)" == "abox $version" ]] || fail "abox.prev is not the old binary"
grep -q "abox updated here from $version to $newer" <<<"$out" || fail "the update is not reported: $out"
grep -q "no box was updated" <<<"$out" || fail "an update with no box does not say so: $out"
for f in "$TMP/prefix2/bin"/* "$TMP/prefix2/bin"/.[!.]*; do
  [[ -e "$f" ]] || continue
  case ${f##*/} in abox|abox.prev) ;; *) fail "update left ${f##*/} in the directory" ;; esac
done
out=$(client update --client-only 2>&1) || fail "a second update failed"
grep -q "already $newer" <<<"$out" || fail "an update to the same version should change nothing: $out"
client update --rollback >/dev/null 2>&1 || fail "rollback failed"
[[ "$("$abox" version)" == "abox $version" ]] || fail "after the rollback abox says '$("$abox" version)'"
client update --rollback >/dev/null 2>&1 || fail "the rollback of a rollback failed"
[[ "$("$abox" version)" == "abox $newer" ]] || fail "going forward again says '$("$abox" version)'"
rm -rf "$TMP/prefix2/share/abox/docs"
client update --rollback >/dev/null 2>&1 || fail "the third rollback failed"
out=$(client update --client-only 2>&1) || fail "the update after the rollback failed"
[[ -f "$TMP/prefix2/share/abox/docs/index.html" ]] || fail "update did not install the docs site: $out"
ok "$version -> $newer -> back -> forward, with abox.prev kept and the docs site, over a real download"

echo "client suite passed"
