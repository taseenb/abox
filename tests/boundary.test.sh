#!/usr/bin/env bash
# The core's boundary (cli/internal/layers/boundary_test.go): no extension's id or alias in the core's shipped files past
# boundary.allow's counts. The Go gate runs it with every cli/ change; this suite is the item a commit that changes
# only runner/, web/, config/, systemd/ or contracts/ selects (tests/select.sh), so the full gate
# (tests/run.sh, whose Go gate runs it already) does not list it again.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

( cd "$REPO/cli" && go test -count=1 ./internal/layers/ ) || fail "the boundary test (cli/internal/layers) failed"
ok "the core names no extension past cli/internal/layers/boundary.allow"
