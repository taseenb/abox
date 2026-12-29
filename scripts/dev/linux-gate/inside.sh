#!/usr/bin/env bash
# Runs inside the gate container (gate.sh): the tree in ~/work/abox, npm ci in runner/ when NEED_NODE=1, then the
# command.
set -euo pipefail
cmd=$1
mkdir -p ~/work
git config --global --add safe.directory '*'
if [[ "${SRC_MODE:-tree}" == commit ]]; then
  git clone -q /src ~/work/abox
else
  rsync -a --from0 --files-from=/src/tmp/gate/files /src/ ~/work/abox/   # gate_files (one.sh) wrote the list
  cp -a /src/.git ~/work/abox/
fi
cd ~/work/abox
if [[ "${NEED_NODE:-1}" == 1 ]]; then (cd runner && npm ci --silent --no-audit --no-fund); fi
export ABOX_TEST_JOBS=${ABOX_TEST_JOBS:-6}
exec bash -c "$cmd"
