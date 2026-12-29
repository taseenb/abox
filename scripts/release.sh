#!/usr/bin/env bash
# Builds the files of a release from the commit at HEAD and checks them. It uploads, tags and publishes nothing.
#
#   scripts/release.sh [--out DIR] [--rehearsal] [--targets "os/arch ..."] [--site DIR]
#
#   --out DIR       where the files go (default: dist/release, emptied first)
#   --rehearsal     allow a -dev version
#   --targets LIST  os/arch pairs (default: darwin/arm64 darwin/amd64 linux/arm64 linux/amd64)
#   --site DIR      a docs site built already (default: build site/ here)
#
# The files, named by the VERSION file:
#   abox_<version>_<os>_<arch>      the client and box binary, one per target
#   abox-<version>-tree.tar.gz      the tree that a box installs from, with the Linux binaries and the web UI
#   abox-<version>-docs.tar.gz      the built docs site, for `abox docs`
#   install-client.sh               the one-line installer of the client
#   SHA256SUMS                      the SHA-256 of every file above
# Runs on bash 3.2 (macOS) and GNU bash alike.
set -euo pipefail
unset CDPATH # a CDPATH makes cd print where it went, into every $(cd DIR && pwd) below

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

die() { echo "release: $*" >&2; exit 1; }

out="$REPO/dist/release"
own_out=1 # the default folder is ours: emptied before the build
rehearsal=0
targets=""
site=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) [[ $# -ge 2 ]] || die "--out needs a directory"; out=$2; own_out=0; shift ;;
    --rehearsal) rehearsal=1 ;;
    --targets) [[ $# -ge 2 ]] || die "--targets needs a list"; targets=$2; shift ;;
    --site) [[ $# -ge 2 ]] || die "--site needs a directory"; site=$2; shift ;;
    -h|--help) sed -n '2,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
  shift
done

command -v git >/dev/null 2>&1 || die "git is not installed"
git -C "$REPO" rev-parse --git-dir >/dev/null 2>&1 || die "$REPO is not a git checkout: a release is a commit"
[[ -f "$REPO/VERSION" ]] || die "no VERSION file"
version=$(tr -d '[:space:]' < "$REPO/VERSION")
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+[a-z]?(-[0-9A-Za-z][0-9A-Za-z.-]*)?$ ]] || die "VERSION does not hold a version: $version"
if [[ "$version" == *-dev && $rehearsal -eq 0 ]]; then
  die "VERSION is $version, a development version: set the release version first, or use --rehearsal to try the chain"
fi
if [[ -n "$(git -C "$REPO" status --porcelain)" ]]; then
  die "the working tree is not clean: the tree of a release is the commit at HEAD, so commit (or stash) first"
fi
[[ -f "$REPO/install-client.sh" ]] || die "no install-client.sh"
# the tree is `git archive` of HEAD, and every client refuses a release whose tree holds anything but files and
# folders (cli/internal/remote/release.go): a link or a submodule in HEAD would ship a release no box can install
odd=$(git -C "$REPO" ls-tree -r --full-tree HEAD | awk '$1 != "100644" && $1 != "100755"' | cut -f2 | head -n 5)
[[ -z "$odd" ]] || die "HEAD holds entries that are not files (a link or a submodule), which every client refuses in a release's tree: $(tr '\n' ' ' <<<"$odd")"
# the tree carries the box's binary for both Linux architectures
if [[ -n "$targets" && $rehearsal -eq 0 ]]; then
  for need in linux/amd64 linux/arm64; do
    case " $targets " in *" $need "*) ;; *) die "a release tree carries the box's binary for linux/amd64 and linux/arm64: --targets must include $need" ;; esac
  done
fi

sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

# --out absolute (git archive --add-file reads relative paths against the repository), made only now: a refused
# release leaves nothing behind; the default folder starts empty
if (( own_out )); then rm -rf "$out"; fi
mkdir -p "$out" || die "could not create $out"
out=$(cd "$out" && pwd)

# the web UI of this commit, never an older build
rm -rf "$REPO/web/dist"
build=("$REPO/scripts/build.sh" --out "$out" --version "$version")
[[ -z "$targets" ]] || build+=(--targets "$targets")
bash "${build[@]}"

tree="abox-$version-tree.tar.gz"
rm -f "$out/$tree" "$out/install-client.sh"
# --add-file entries take the commit's time, so the bytes stay reproducible (the web UI's: with the same Node)
page=cli/internal/cmds/webcmd/allpage
[[ -f "$REPO/web/dist/index.html" && -f "$REPO/$page/index.html" ]] || die "the web UI is not built: a release holds it, because a box builds nothing"
add=()
while IFS= read -r file; do
  add+=(--prefix="${file%/*}/" --add-file="$REPO/$file")
done < <(cd "$REPO" && find web/dist "$page" -type f ! -name '.*' ! -path "$page/README" | LC_ALL=C sort)
add+=(--prefix=dist/)
for arch in amd64 arm64; do
  bin="$out/abox_${version}_linux_${arch}"
  if [[ -f "$bin" ]]; then
    add+=(--add-file="$bin")
  elif (( rehearsal )); then
    echo "release: note - no linux/$arch build: the tree carries no binary for that architecture (a rehearsal)" >&2
  else
    die "no linux/$arch build in $out (the targets were checked before the build)"
  fi
done
# flat (no prefix), gzip -n (no name or time): the same commit gives the same bytes
git -C "$REPO" archive --format=tar "${add[@]}" --prefix= HEAD | gzip -n -9 > "$out/$tree"
cp "$REPO/install-client.sh" "$out/install-client.sh"

# the docs site: plain files only, sorted, owner 0, one fixed time and mode, gzip -n: the same site gives the same bytes
docs="abox-$version-docs.tar.gz"
rm -f "$out/$docs"
if [[ -z "$site" ]]; then
  command -v npm >/dev/null 2>&1 || die "npm is not installed (the docs site is built with it; or pass --site DIR)"
  (cd "$REPO/site" && export ASTRO_TELEMETRY_DISABLED=1 && npm ci --no-audit --no-fund >&2 && npm run build >&2) || die "the docs site did not build"
  site="$REPO/site/dist"
fi
[[ -f "$site/index.html" ]] || die "$site is not a built docs site (no index.html)"
[[ -z "$(find "$site" ! -type f ! -type d)" ]] || die "the docs site holds entries that are not files or folders"
stage=$(mktemp -d "${TMPDIR:-/tmp}/abox-release-docs.XXXXXX")
trap 'rm -rf "$stage"' EXIT
cp -R "$site/." "$stage/"
find "$stage" -type d -exec chmod 755 {} + ; find "$stage" -type f -exec chmod 644 {} +
find "$stage" -exec env TZ=UTC touch -h -t 200001010000 {} +
(cd "$stage" && find . -type f | sed 's|^\./||' | LC_ALL=C sort > "$stage.list")
if tar --version 2>/dev/null | grep -q GNU; then
  tarflags=(--format=ustar --owner=0 --group=0 --numeric-owner)
else
  tarflags=(--format ustar --uid 0 --gid 0 --uname "" --gname "")
fi
(cd "$stage" && tar "${tarflags[@]}" -cf - -T "$stage.list") | gzip -n -9 > "$out/$docs"
rm -f "$stage.list"
tar -tzf "$out/$docs" | grep -qxF index.html || die "the docs archive has no index.html at its root"

(cd "$out" && LC_ALL=C sha abox_"${version}"_* "$tree" "$docs" install-client.sh > SHA256SUMS.new && mv SHA256SUMS.new SHA256SUMS)

(cd "$out" && if command -v sha256sum >/dev/null 2>&1; then sha256sum -c --quiet SHA256SUMS; else shasum -a 256 -c --quiet SHA256SUMS; fi) \
  || die "SHA256SUMS does not match the files"
listing=$(tar -tzf "$out/$tree")
# lib/bootstrap.sh: the finder every bootstrap sources; systemd/abox.tmpfiles: the providers' sockets' folder
for need in install.sh lib/install.sh lib/bootstrap.sh bin/abox VERSION systemd/abox.tmpfiles web/dist/index.html; do
  grep -qxF -- "$need" <<<"$listing" || die "the tree has no $need (it must be flat, with install.sh at its root)"
done
if grep -qE '(^/|(^|/)\.\.(/|$))' <<<"$listing"; then die "the tree has a path that is absolute or leaves its directory"; fi
[[ "$(tar -xzOf "$out/$tree" VERSION | tr -d '[:space:]')" == "$version" ]] || die "the tree's VERSION is not $version"
# the tree's binaries are the published ones, byte for byte
for arch in amd64 arm64; do
  name="abox_${version}_linux_${arch}"
  [[ -f "$out/$name" ]] || continue
  [[ "$(tar -xzOf "$out/$tree" "dist/$name" | sha | cut -d' ' -f1)" == "$(sha "$out/$name" | cut -d' ' -f1)" ]] \
    || die "the tree's dist/$name is not the release's $name"
done

echo "release: $version is in $out" >&2
for f in "$out"/abox_"${version}"_* "$out/$tree" "$out/$docs" "$out/install-client.sh" "$out/SHA256SUMS"; do
  printf '  %10s  %s\n' "$(wc -c < "$f" | tr -d ' ')" "${f##*/}" >&2
done
echo "release: nothing was uploaded. To publish: tag the commit v$version, push the tag, and attach these files to a GitHub release of it." >&2
