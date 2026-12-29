#!/usr/bin/env bash
# Prints a login link for the Vite dev server: asks the box to mint one (`sudo abox web --json`) and swaps the box's
# address for the Vite origin.
#   npm run login [-- ORIGIN]        (ORIGIN defaults to http://localhost:5173; ABOX_WEB_SSH names the box, see box.sh)
# The link works once, for 5 minutes.
set -euo pipefail
: "${ABOX_WEB_SSH:?set ABOX_WEB_SSH to the ssh arguments of the box, for example '-p 2223 user@host'}"
origin=${1:-http://localhost:5173}
read -r -a ssh_args <<<"$ABOX_WEB_SSH"

err=$(mktemp)
trap 'rm -f "$err"' EXIT
# -n: no password prompt (stdin is not a terminal here). Without passwordless sudo, run the command by hand with `ssh
# -t`.
if ! out=$(ssh "${ssh_args[@]}" sudo -n abox web --json 2>"$err" </dev/null); then
  cat "$err" >&2
  if grep -qi 'password is required' "$err"; then
    echo "this needs passwordless sudo for abox on the box; otherwise run: ssh -t ${ABOX_WEB_SSH} sudo abox web   and swap the address in the link for ${origin}" >&2
  fi
  exit 1
fi
url=$(jq -er .url <<<"$out") || { echo "the box did not answer with a login link: ${out}" >&2; exit 1; }
[[ "$url" == *"#grant="* ]] || { echo "the box's answer has no #grant= fragment" >&2; exit 1; }
printf '%s/#%s\n' "${origin%/}" "${url#*#}"
echo "valid for 5 minutes, one use" >&2
