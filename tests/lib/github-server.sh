# shellcheck shell=bash
# tests/lib/github-server.sh: the github extension's service for a suite. Sourced; needs ROOT (an installed or staged
# tree), REPO and TEST_LOG.
#
#   . "$REPO/tests/lib/github-server.sh"
#   github_server_start                      # repo-host@1 on /run/abox-svc/repo-host-1/github.sock
#   github_server_start EVENTS HOST          # or on these two sockets; each call is one more service
#   github_server_env GH_X=... [GH_Y=...]    # the fake API's knobs from the next call on (none: its defaults)
#   github_server_stop                       # stops them all; also at the shell's exit
#
# It runs the tree's extensions/github/src/server.ts as its unit does: GITHUB_AUTH=token, HOME=/, a fake github_token
# (GITHUB_SERVER_TOKEN, for the disclosure checks), its GitHub the fake API (tests/lib/github-api.mjs, calls to
# TEST_LOG); it listens on the socket path itself. Start it once per suite; a case's knobs go through
# github_server_env, read at each call. The start waits 10 s at most for the sockets.

GITHUB_SERVER_PIDS=()
GITHUB_SERVER_DIR=""
GITHUB_SERVER_TOKEN=""

# _github_server_setup: the service's folder (the fake API and its knobs, the credential, the logs), once.
_github_server_setup() {
  [[ -z $GITHUB_SERVER_DIR ]] || return 0
  GITHUB_SERVER_DIR="$ROOT/github-server"
  mkdir -p "$GITHUB_SERVER_DIR/credentials"
  chmod 700 "$GITHUB_SERVER_DIR/credentials"
  GITHUB_SERVER_TOKEN=$(printf 'fake-%s-%s' github-token "$$")
  printf '%s\n' "$GITHUB_SERVER_TOKEN" > "$GITHUB_SERVER_DIR/credentials/github_token"
  printf '{}\n' > "$GITHUB_SERVER_DIR/api.json"
  rm -f "$GITHUB_SERVER_DIR/port"
  TEST_LOG="$TEST_LOG" "$ROOT/opt/abox/node/current/bin/node" "$REPO/tests/lib/github-api.mjs" "$GITHUB_SERVER_DIR" \
    > "$GITHUB_SERVER_DIR/api.log" 2>&1 &
  GITHUB_SERVER_PIDS+=("$!")
  for _ in $(seq 1 100); do
    [[ -s $GITHUB_SERVER_DIR/port ]] && break
    sleep 0.1
  done
  [[ -s $GITHUB_SERVER_DIR/port ]] || { cat "$GITHUB_SERVER_DIR/api.log" >&2; echo "FAIL: the fake GitHub API did not listen within 10 s" >&2; return 1; }
  local cur was=()
  cur=$(trap -p EXIT)
  if [[ -n $cur ]]; then
    eval "was=($cur)" # trap -- 'COMMAND' EXIT
    cur=${was[2]}
  fi
  # shellcheck disable=SC2064 # the suite's own exit trap, kept after the stop
  trap "github_server_stop; $cur" EXIT
}

github_server_start() {
  local events=${1:-} host=${2:-} n
  _github_server_setup || return 1
  n=${#GITHUB_SERVER_PIDS[@]}
  if [[ -z $host ]]; then
    host="$ROOT/run/abox-svc/repo-host-1/github.sock"
    events="$GITHUB_SERVER_DIR/events-$n.sock"
  fi
  mkdir -p "$(dirname "$events")" "$(dirname "$host")"
  rm -f "$events" "$host"
  env -i PATH="/usr/local/bin:/usr/bin:/bin" HOME=/ GITHUB_AUTH=token \
    CREDENTIALS_DIRECTORY="$GITHUB_SERVER_DIR/credentials" ABOX_GITHUB_API="http://127.0.0.1:$(cat "$GITHUB_SERVER_DIR/port")" \
    "$ROOT/opt/abox/node/current/bin/node" "$ROOT/opt/abox/extensions/github/src/server.ts" "$events" "$host" \
    > "$GITHUB_SERVER_DIR/server-$n.log" 2>&1 &
  GITHUB_SERVER_PIDS+=("$!")
  for _ in $(seq 1 100); do
    [[ -S $events && -S $host ]] && return 0
    kill -0 "$!" 2>/dev/null || break
    sleep 0.1
  done
  cat "$GITHUB_SERVER_DIR/server-$n.log" >&2
  echo "FAIL: the github extension's service did not listen on $host within 10 s" >&2
  return 1
}

# github_server_env NAME=VALUE...: the fake API's knobs from its next call on, in place of the last ones.
github_server_env() {
  _github_server_setup || return 1
  jq -n '[$ARGS.positional[] | index("=") as $i | {(.[:$i]): .[$i + 1:]}] | add // {}' --args "$@" \
    > "$GITHUB_SERVER_DIR/api.json"
}

# github_server_log: what the services wrote (their JSON lines), for a failure's message.
github_server_log() { cat "$GITHUB_SERVER_DIR"/server-*.log 2>/dev/null || true; }

github_server_stop() {
  local pid
  for pid in "${GITHUB_SERVER_PIDS[@]:-}"; do
    [[ -n $pid ]] || continue
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 50); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    kill -9 "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  GITHUB_SERVER_PIDS=()
}
