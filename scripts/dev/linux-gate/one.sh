# shellcheck shell=bash
# one.sh, sourced by gate.sh and golden-record.sh: the files that go into the container, and one gate container at a time.
# gate_turn waits for another container whose script still runs (ABOX_GATE_WAIT seconds, 3600) and removes one whose
# script is gone (an orphan). It holds a lock (tmp/gate/.lock, its pid inside) from that check until gate_started sees
# its own container run, so two scripts that check at once never both start one.

# gate_files REPO: the working tree's list for the container (inside.sh), in tmp/gate/files: what git tracks and the new
# files that it does not ignore, without the deleted ones. Written here, because a git worktree's folder is not a
# repository inside the container.
gate_files() {
  mkdir -p "$1/tmp/gate"
  (cd "$1" && git ls-files -z -co --exclude-standard |
    while IFS= read -r -d '' f; do [[ -e "$f" || -L "$f" ]] && printf '%s\0' "$f"; done) > "$1/tmp/gate/files"
}

# gate_turn REPO PREFIX CNAME: returns holding the lock, with no other container of PREFIX running.
gate_turn() {
  local repo=$1 prefix=$2 cname=$3 waited=0 said="" busy other pid
  _gate_lock=$repo/tmp/gate/.lock
  mkdir -p "$repo/tmp/gate"
  while :; do
    until mkdir "$_gate_lock" 2>/dev/null; do
      pid=$(cat "$_gate_lock/pid" 2>/dev/null)
      if [[ -n "$pid" ]] && ! kill -0 "$pid" 2>/dev/null; then rm -rf "$_gate_lock"; continue; fi
      sleep 1
      waited=$(( waited + 1 ))
      (( waited < ${ABOX_GATE_WAIT:-3600} )) || { echo "gate: the lock ($_gate_lock, pid ${pid:-unknown}) is still held after ${waited}s" >&2; return 1; }
    done
    echo "$$" > "$_gate_lock/pid"
    busy=""
    while read -r other pid; do
      [[ -n "$other" && "$other" != "$cname" ]] || continue
      if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
        busy=$other
      else
        echo "gate: removing $other, an orphan (its script, pid ${pid:-unknown}, is gone)" >&2
        docker rm -f "$other" >/dev/null 2>&1 || true
      fi
    done < <(docker ps --filter "name=^/$prefix-" --format '{{.Names}} {{.Label "abox.gate.pid"}}')
    [[ -n "$busy" ]] || return 0
    rm -rf "$_gate_lock"
    [[ -n "$said" ]] || { echo "gate: waiting for $busy (one gate container at a time)" >&2; said=1; }
    (( waited < ${ABOX_GATE_WAIT:-3600} )) || { echo "gate: $busy still runs after ${waited}s" >&2; return 1; }
    sleep 5
    waited=$(( waited + 5 ))
  done
}

# gate_started CNAME DPID: once the container runs (or its docker run, DPID, has ended), the lock goes.
gate_started() {
  local cname=$1 dpid=$2 n=0
  while (( n < 120 )) && kill -0 "$dpid" 2>/dev/null && [[ -z "$(docker ps -q --filter "name=^/$cname\$")" ]]; do
    sleep 1
    n=$(( n + 1 ))
  done
  rm -rf "$_gate_lock"
}
