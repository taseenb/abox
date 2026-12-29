# tests/shims.sh: sourced by suites (bash): thin functions over the hidden `abox internal GROUP -- OP` operations of the
# tree's test build (ABOX_TEST_HOOKS; cli/internal/cmds/testhooks, each one a suite calls). Source tests/paths.sh first.
# shellcheck shell=bash
# shellcheck disable=SC2034 # the names are the suites'

SECRET_GH_TOKEN=${SECRET_GH_TOKEN:-github_token}
SECRET_PROBE_SETENV=()
ABOX_CATALOG_CACHE_KEY=${ABOX_CATALOG_CACHE_KEY:-$$}
export ABOX_CATALOG_CACHE_KEY

info() { printf '   %s\n' "$*"; }
warn() { printf 'WARN: %s\n' "$*" >&2; }
die()  { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
log()  { printf '\n== %s\n' "$*"; }
step() { STEP_STARTED=$SECONDS; log "$1"; }
step_done() { info "done in $((SECONDS - STEP_STARTED))s"; }

abox_cli() { printf '%s\n' "$ABOX_TEST_BIN"; }

_abox_internal() {
  local what=$1 group=$2
  shift 2
  if [[ ! -x "${ABOX_TEST_HOOKS:-}" ]]; then
    printf 'abox: the test build of this tree is missing, so %s (tests/hooks.sh)\n' "$what" >&2
    return 2
  fi
  ABOX_ROOT="${ROOT:-}" "$ABOX_TEST_HOOKS" internal "$group" -- "$@"
}

packages_ensure() { _abox_internal "packages" install packages ensure "$@"; }
# each of the opencode extension's npm pins for this target (the test build's shim) in its `to` under the tree, as the
# doctor checks them: the binary in opencode/, the client in opencode/client/
opencode_install() {
  local manifest target pins name version integrity to
  manifest="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/extensions/opencode/extension.json"
  case $(uname -m) in aarch64|arm64) target=linux-arm64 ;; *) target=linux-x64 ;; esac
  pins=$(jq -r --arg t "$target" '.packages.npm[] | [(.name | sub("\\{target\\}"; $t)), .version, (.integrity[$t] // .integrity.any), (.to | ltrimstr("/opt/abox/") | rtrimstr("/"))] | @tsv' "$manifest") || exit 1
  while IFS=$'\t' read -r name version integrity to; do
    _abox_internal "packages" install packages npm "$name" "$version" "$integrity" "$ABOX_TREE/$to" || exit 1
  done <<<"$pins"
}

ensure_dir() {
  local owner=$1 group=$2 mode=$3 path=$4
  [[ -n "$path" && "$path" != "/" ]] || die "refusing to manage unsafe path: '$path'"
  if [[ -n "${ABOX_HOME:-}" && "$path" == "$ABOX_HOME"/* ]]; then
    _apply ensure-dir "$owner" "$group" "$mode" "$path" || die "could not prepare $path"
    return 0
  fi
  mkdir -p -- "$path"
  chmod "$mode" -- "$path"
}

secret_file_name() { printf 'abox-%s.cred' "${1//_/-}"; }
cred_file() { printf '%s/%s' "$ABOX_CREDSTORE" "$(secret_file_name "$1")"; }
_creds() { _abox_internal "the credentials cannot be read" "$@"; }
_creds_truth() {
  local rc=0
  _creds "$@" || rc=$?
  (( rc <= 1 )) || die "could not ask the abox binary: $*"
  return "$rc"
}
secret_load_source() {
  local path=${1:-}
  [[ -n "$path" ]] || return 0
  if [[ "$path" == "-" ]]; then
    SECRET_SOURCE=$(cat)
  else
    [[ -r "$path" ]] || die "secret file is not readable: $path"
    SECRET_SOURCE_HASH=$(sha256sum -- "$path" | cut -d' ' -f1)
  fi
  SECRET_SOURCE_PATH=$path
}
secret_acquire_all() {
  local -a args=(acquire)
  [[ "${1:-}" != --non-interactive ]] || args+=(--non-interactive)
  if [[ "$SECRET_SOURCE_PATH" == "-" ]]; then
    printf '%s' "$SECRET_SOURCE" | _creds secrets "${args[@]}" --secret-file - || exit 1
    SECRET_SOURCE=""
  elif [[ -n "$SECRET_SOURCE_PATH" ]]; then
    _creds secrets "${args[@]}" --secret-file "$SECRET_SOURCE_PATH" || exit 1
  else
    _creds secrets "${args[@]}" || exit 1
  fi
}
secret_probe_llm() {
  local cred=$1 base=${2:-} model
  shift 2 || shift $#
  local -a args=(llm --credential "$cred")
  [[ -z "$base" ]] || args+=(--base-url "$base")
  for model in "$@"; do [[ -z "$model" ]] || args+=(--model "$model"); done
  _creds secrets probe "$cred" -- "${args[@]}"
}
provider_default_id() { _creds providers default-id; }
provider_has_key() { _creds_truth providers has-key "$1"; }
models_wizard() {
  local out key value
  local -a args=(wizard --model "${ABOX_SEED_MODEL:-}" --small-model "${ABOX_SEED_SMALL_MODEL:-}")
  (( ! ${NON_INTERACTIVE:-0} )) || args+=(--non-interactive)
  out=$(mktemp)
  if ! _creds models "${args[@]}" --out "$out"; then
    rm -f -- "$out"
    exit 1
  fi
  while IFS='=' read -r key value; do
    case "$key" in
      ABOX_SEED_MODEL) ABOX_SEED_MODEL=$value ;;
      ABOX_SEED_SMALL_MODEL) ABOX_SEED_SMALL_MODEL=$value ;;
    esac
  done < "$out"
  rm -f -- "$out"
}
_apply() { _abox_internal "the box cannot be configured" apply "$@"; }
units_render_file() { _apply render-unit "$@"; }
_inst() { _abox_internal "the instance manifest cannot be written" instance "$@"; }
instance_init() { _inst init "$@"; }
instance_add_secret() { _inst add-secret "$@"; }
