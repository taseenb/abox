#!/usr/bin/env bash
# Builds the web UI (web/dist and the client's page of all the boxes) when it is missing or older than its sources, then the
# abox Go CLI for every release target into dist/, and writes dist/SHA256SUMS.
#
#   scripts/build.sh [--out DIR] [--version V] [--targets "os/arch ..."] [--host] [--testhooks] [--web]
#
#   --out DIR       where the binaries go (default: dist/, git-ignored)
#   --version V     the version to stamp (default: the VERSION file)
#   --targets LIST  os/arch pairs (default: darwin/arm64 darwin/amd64 linux/arm64 linux/amd64)
#   --host          build only this machine's own os/arch
#   --testhooks     the test build instead (tag aboxtesthooks: the test switches and the hidden `internal` operations
#                   the suites run), for this machine only, as abox-testhooks_<version>_<os>_<arch>; never released,
#                   no SHA256SUMS, the release builds left alone; the test builds of other versions in DIR are deleted
#   --web           the web UI only (it needs npm and the Node that web/package.json names, and no Go)
#
# Files are named abox_<version>_<os>_<arch>. The build is reproducible: CGO off, -trimpath, no VCS stamp, no build id,
# and the Go release pinned by the `go` line of cli/go.mod (GOTOOLCHAIN is set to it, so Go fetches exactly that one).
# tests/go.test.sh builds twice from two directories and compares.
# Runs on bash 3.2 (macOS) and GNU bash alike: no mapfile, no empty-array expansion.
set -euo pipefail
unset CDPATH # a CDPATH makes cd print where it went, into every $(cd DIR && pwd) below

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

die() { echo "build: $*" >&2; exit 1; }

out="$REPO/dist"
version=""
targets="darwin/arm64 darwin/amd64 linux/arm64 linux/amd64"
host=0
testhooks=0
web_only=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) [[ $# -ge 2 ]] || die "--out needs a directory"; out=$2; shift ;;
    --version) [[ $# -ge 2 ]] || die "--version needs a value"; version=$2; shift ;;
    --targets) [[ $# -ge 2 ]] || die "--targets needs a list"; targets=$2; shift ;;
    --host) host=1 ;;
    --testhooks) testhooks=1 ;;
    --web) web_only=1 ;;
    -h|--help) sed -n '2,19p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
  shift
done

# Neither output is committed. The time of web/dist/index.html, which the build writes first, says how old they are. A folder
# is newer than it when a file in it was deleted. A release's tree holds the built web UI and only the marks of brand/: nothing to do there.
web_ui() {
  local web="$REPO/web" brand="$REPO/brand" page="$REPO/cli/internal/cmds/webcmd/allpage" newer
  [[ -f "$web/package.json" && -d "$brand/parts" ]] || return 0
  if [[ -f "$web/dist/index.html" && -f "$page/index.html" ]]; then
    newer=$(find "$web/src" "$web/public" "$web/boxes" "$web/scripts" "$web/index.html" "$web/vite.config.ts" "$web/boxes.config.ts" \
      "$web/tsconfig.json" "$web/package.json" "$web/package-lock.json" "$REPO/cli/internal/look/tokens.json" "$brand/tokens.json" \
      "$brand/parts" "$brand/gen" "$brand/atlas" "$brand/css" "$brand/fonts" "$brand/marks" -newer "$web/dist/index.html") || die "could not read the sources of the web UI"
    [[ -n "$newer" ]] || return 0
  fi
  command -v npm >/dev/null 2>&1 || die "the web UI is not built, and npm is not installed. Install the Node that web/package.json names"
  echo "build: the web UI" >&2
  if [[ ! -f "$web/node_modules/.package-lock.json" || "$web/package-lock.json" -nt "$web/node_modules/.package-lock.json" ]]; then
    (cd "$web" && npm ci --prefer-offline --no-audit --no-fund --loglevel=error >&2) || die "npm ci failed in web/"
  fi
  # all but the tracked README, which keeps the folder there for `go build`
  find "$page" -type f ! -name README -exec rm -f {} +
  (cd "$web" && npm run --silent build >&2) || die "the web UI did not build"
  [[ -f "$web/dist/index.html" && -f "$page/index.html" ]] || die "the build of the web UI wrote no index.html"
}
web_ui
if (( web_only )); then exit 0; fi

command -v go >/dev/null 2>&1 || die "go is not installed (the pinned release is the go line of cli/go.mod)"
[[ -f "$REPO/cli/go.mod" ]] || die "no cli/go.mod under $REPO"
pin=$(awk '$1 == "go" { print $2; exit }' "$REPO/cli/go.mod")
[[ -n "$pin" ]] || die "no go line in cli/go.mod"
export GOTOOLCHAIN="go$pin"

if [[ -z "$version" ]]; then
  [[ -f "$REPO/VERSION" ]] || die "no VERSION file under $REPO"
  version=$(tr -d '[:space:]' < "$REPO/VERSION")
fi
[[ "$version" =~ ^[0-9A-Za-z._-]+$ ]] || die "unusable version: $version"
if (( host || testhooks )); then
  targets="$(go env GOOS)/$(go env GOARCH)"
fi

sha() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

mkdir -p "$out"
out=$(cd "$out" && pwd) # the build runs in cli/: a relative --out must not land there
prefix=abox
tags=()
if (( testhooks )); then
  prefix=abox-testhooks
  tags=(-tags aboxtesthooks)
  for f in "$out"/abox-testhooks_*; do
    [[ -e "$f" && "${f##*/}" != "abox-testhooks_${version}_"* ]] || continue
    rm -f "$f"
  done
else
  rm -f "$out"/abox_* "$out/SHA256SUMS"
fi

pkg=github.com/taseenb/abox/cli/internal/buildinfo
for target in $targets; do
  os=${target%/*}
  arch=${target#*/}
  [[ -n "$os" && -n "$arch" && "$os" != "$target" ]] || die "bad target (want os/arch): $target"
  name="${prefix}_${version}_${os}_${arch}"
  echo "build: $name" >&2
  # built aside and renamed: a suite running the previous build of the same name never sees a half-written file
  tmp=$(mktemp "$out/.$name.XXXXXX") || die "could not create a file in $out"
  if ! (
    cd "$REPO/cli"
    # GOWORK=off: a go.work above the checkout (e.g. in /tmp) could replace a module
    GOWORK=off CGO_ENABLED=0 GOOS=$os GOARCH=$arch GOFLAGS=-mod=readonly \
      go build ${tags[@]+"${tags[@]}"} -trimpath -buildvcs=false -ldflags "-s -w -buildid= -X $pkg.Version=$version" -o "$tmp" ./cmd/abox
  ) || ! chmod 755 "$tmp" || ! mv -f "$tmp" "$out/$name"; then
    rm -f "$tmp"
    die "go build failed for $target"
  fi
done

if (( ! testhooks )); then
  (cd "$out" && sha abox_* > SHA256SUMS) || die "could not write SHA256SUMS"
  echo "build: wrote $out/SHA256SUMS" >&2
fi
