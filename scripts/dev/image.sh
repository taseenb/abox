# shellcheck shell=bash
# image.sh, sourced: the dev containers' images. An image's tag is a short sha256 of its Dockerfile and its base, so a
# changed Dockerfile is always built, and the test ledger never takes a pass of the old image for one of the new.
#
#   image_ref NAME DOCKERFILE [BASE]        NAME:SUM
#   gate_image                              the Linux gate's image (ABOX_GATE_IMAGE replaces it)
#   image_ready REF FOLDER LOG [ARG...]     builds REF from FOLDER when it is missing, with docker build's ARGs

_image_dev=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

image_ref() {
  local sum
  sum=$({ cat "$2" && printf '%s' "${3:-}"; } | if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi) || return 1
  printf '%s:%s\n' "$1" "${sum:0:12}"
}

gate_image() {
  if [[ -n "${ABOX_GATE_IMAGE:-}" ]]; then printf '%s\n' "$ABOX_GATE_IMAGE"; return; fi
  image_ref abox-g2-linux "$_image_dev/linux-gate/Dockerfile"
}

image_ready() {
  local ref=$1 folder=$2 log=$3
  shift 3
  docker image inspect "$ref" >/dev/null 2>&1 && return 0
  echo "building $ref ($log)"
  docker build "$@" -t "$ref" "$folder" > "$log" 2>&1 || { echo "the image build failed: $log" >&2; return 1; }
}
