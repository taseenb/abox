#!/usr/bin/env bash
# credential-args.sh FILE: the installer's --credential NAME=PATH arguments for FILE's NAME=value lines (a suite's
# secrets file; # lines skipped), each value in a file of its own beside it (FILE.d/NAME, 0600), one word per line;
# a github_token line adds --option github.auth=token (the chassis chooses no mode: the extension's default is the App):
#   bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/secrets.env")
set -euo pipefail
file=$1
dir="$file.d"
mkdir -p "$dir"
chmod 700 "$dir"
while IFS= read -r line || [[ -n "$line" ]]; do
  [[ "$line" == *=* && "$line" != \#* ]] || continue
  name=${line%%=*}
  printf '%s' "${line#*=}" > "$dir/$name"
  chmod 600 "$dir/$name"
  printf -- '--credential\n%s=%s\n' "$name" "$dir/$name"
  [[ "$name" != github_token ]] || printf -- '--option\ngithub.auth=token\n'
done < "$file"
