#!/usr/bin/env bash
# tests/step.sh STEP: one installer step by itself (runtime, config, agentd, web), for suites that stage a tree in a
# sandbox, over the hidden operations of this tree's binary.
set -Eeuo pipefail
REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# shellcheck source=paths.sh
source "$REPO/tests/paths.sh"
# shellcheck source=shims.sh
source "$REPO/tests/shims.sh"

_rt() { _abox_internal "the tool tree cannot be installed" install runtime "$@" || exit 1; }

case "${1:-}" in
  runtime)
    step "tool tree (Node $NODE_VERSION, runner, CLI, the harness's packages)"
    _apply manifest phase2
    _rt node
    export PATH="$ABOX_TREE/node/v$NODE_VERSION/bin:$PATH"
    for op in runner tools web config; do _rt "$op"; done
    opencode_install
    step_done
    step "runtime smoke"
    _rt smoke
    step_done ;;
  config)
    step "2/5 managed OpenCode v2 configuration"
    _apply manifest phase2
    _apply harness-files "$ABOX_CONFIG_DEPLOYED"
    step_done ;;
  agentd) _abox_internal "the agent services cannot be installed" install services agentd || exit 1 ;;
  web) _abox_internal "the web UI cannot be installed" install services web || exit 1 ;;
  *) echo "usage: tests/step.sh runtime|config|agentd|web" >&2; exit 2 ;;
esac
