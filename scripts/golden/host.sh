# shellcheck shell=bash
# The host the golden recordings were made on, pinned for every recorder: the gate's Debian 12 container, user tester,
# umask 022, a large disk. A recorder that read the real machine failed its replay on another Linux box. Sourced by each
# *-verbs.sh after its environment is cleaned.
GOLDEN_HOST="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/host"
export ABOX_OS_RELEASE="$GOLDEN_HOST/os-release" PATH="$GOLDEN_HOST/bin:$PATH"
umask 022
