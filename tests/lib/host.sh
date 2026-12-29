# shellcheck shell=bash
# The host the suites run on: `is_box` is true on a box, a host with the instance manifest or the installed
# binary as a file (the CLI's own test, Env.OnABox: /etc/abox/instance.json, /opt/abox/bin/abox). A check that reads
# the host's own install, where a developer's machine has none, runs off a box only; on one it says why with
# `box_skip REASON` and the rest of its suite runs.
is_box() { [[ -f /etc/abox/instance.json || -f /opt/abox/bin/abox ]]; }
box_skip() { printf '  skip on a box - %s\n' "$*"; }
