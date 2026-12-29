#!/usr/bin/env bash
# tests/select.sh: the items of tests/fast.sh that a change's paths select, and the command that it prints for a change.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# selected "ITEM..." PATH...
selected() {
  local got
  got=$(printf '%s\n' "${@:2}" | bash "$REPO/tests/select.sh" --paths | tr '\n' ' ')
  [[ "${got% }" == "$1" ]] || fail "paths ${*:2}: selected '${got% }', want '$1'"
  ok "${*:2} -> $1"
}
replays="replay:secrets replay:apply replay:diag replay:life replay:upgrade replay:install replay:harness"
selected "go" cli/internal/ext/firstparty_test.go
selected "go $replays" cli/internal/ext/render.go
selected "replay:install" cli/testdata/golden/install/install/gh-rejected.txt
selected "replay:secrets" cli/testdata/golden/box-secrets/auth/x.txt
selected "go probe" cli/testdata/golden/box-secrets/probe/llm.txt
selected "go $replays probe" cli/internal/box/probes.go
selected "go replay:apply" cli/testdata/golden/box-apply/apply/snap-ring.txt
selected "go replay:diag" cli/testdata/golden/diag/doctor/expiry-past.txt
selected "replay:install golden replay:secrets replay:apply replay:diag replay:life replay:upgrade replay:harness" scripts/golden/install-verbs.sh scripts/golden/lib.sh
selected "go runner" extensions/github/src/ops/ops.ts
selected "runner e2e" runner/test/isolate-host.ts
selected "golden" tests/golden.test.sh
selected "" tests/no-such-suite.test.sh
selected "" tests/privileged.test.sh
selected "go site docs publish" site/src/extensions/hindsight.md
selected "site docs publish" site/src/content/docs/how-to/web-ui.md
selected "site publish" site/astro.config.mjs
selected "brand go web web-dist web-unit site website docs" brand/tokens.json brand/README.md
selected "brand go web web-dist web-unit boundary site website docs" brand/parts/badge.tsx
selected "brand go web web-dist web-unit boundary site website docs" brand/css/fonts.css
selected "publish" scripts/site.sh scripts/site-check.mjs scripts/site-serve.mjs
selected "website docs publish" website/src/page.tsx website/scripts/assets.mjs
selected "website publish" website/scripts/assets.mjs
selected "website web-deps publish" website/package-lock.json
selected "docs" DEVELOPMENT.md docs/security.md
selected "" tmp/x
# a path also selects the suites that read it, or a folder above it, as $REPO/PATH; not VERSION
selected "select" tests/select.sh
selected "cli install doctor ledger" tests/lib/ledger.sh
selected "go ledger" scripts/dev/linux-gate/Dockerfile
selected "cli install doctor bare opencode" tests/lib/github-server.sh
selected "go docs" VERSION
selected "runner e2e boundary" runner/src/server.ts
selected "web web-dist web-unit boundary runner:architecture docs" web/src/app.ts
# the word check of the docs suite reads web/src, web/README.md, the README of each contract and brand/
selected "web web-dist docs" web/README.md
selected "go runner e2e docs" contracts/run-state@1/README.md
selected "web web-dist web-unit web-deps" web/package-lock.json
selected "install doctor boundary docs" config/abox.toml systemd/abox.service
selected "install doctor boundary" systemd/abox.service
selected "go runner e2e" contracts/repo-host@1/index.d.ts
selected "boundary" tests/boundary.test.sh
selected "go runner $replays docs website" extensions/hindsight/extension.json
selected "go $replays web-dist brand" cli/internal/look/tokens.json
selected "go $replays brand" cli/internal/look/art.json
# a path that a library of tests/lib names counts for the suites that source it (commands.sh: docs and website)
selected "go $replays docs website" cli/internal/cmds/meta/meta.go
selected "go" scripts/dev/kit.mjs
selected "go runner e2e boundary" runner/src/extmain.ts
selected "go runner e2e boundary web" runner/src/web/auth.ts runner/src/web/http.ts
selected "go web web-dist web-unit boundary runner:architecture" web/public/kit/abox.js
selected "go web web-dist web-unit boundary runner:architecture docs" web/src/views/settings-page.tsx
selected "go web web-dist web-unit" web/kit/stub.js web/kit/abox.d.ts
# web-unit (the typecheck and vitest of web/) for what its vitest reads: the pages of extensions and examples, their page
# tests, the golden of ext init --page; not an extension's own source
selected "go runner web web-unit" examples/hello/test/page.test.tsx
selected "go runner web-unit" extensions/github/web/app.js extensions/github/test/page.test.tsx
# a harness's render writes what the replays list; its tests do not
selected "go runner $replays" extensions/opencode/src/render.ts
selected "go runner $replays" extensions/claude-code/config/x.md
selected "go runner" extensions/opencode/test/ask.test.ts
selected "go web-unit docs website" cli/internal/cmds/extcmd/testdata/golden/init-page/test/page.test.tsx
selected "web web-dist web-unit" web/vite.config.ts
selected "web-unit" tests/web-unit.test.sh
# what the typecheck and the vitest of web/ read outside web/src: the runner's view types (@api/types, which re-exports its
# folder), the op goldens (@golden, typed fixtures), and web/scripts (tokens.mjs, kit-icons.mjs)
selected "runner e2e boundary web-unit" runner/src/observe/types.ts
selected "runner e2e boundary web-unit" runner/src/observe/ops-types-ext.ts
selected "go web-unit" cli/testdata/golden/ops/harness-status.json
selected "web web-dist web-unit" web/scripts/tokens.mjs

# the command for a change: a repository of its own, so that no test needs abox's history
work=$(mktemp -d "${TMPDIR:-/tmp}/abox-select.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/tests" "$work/docs" "$work/cli"
cp "$REPO/tests/select.sh" "$work/tests/"
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.test GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.test GIT_CONFIG_GLOBAL=/dev/null
at() { git -C "$work" "$@"; }
commit() { at add -A && at -c commit.gpgsign=false commit -q -m "$1"; }
said() { # said WANT [BASE]: what select.sh prints there
  local got
  got=$(bash "$work/tests/select.sh" "${@:2}" 2>&1) || true
  [[ "$got" == "$1" ]] || fail "select.sh ${*:2} said '$got', want '$1'"
}
mkdir "$work.bin" && export PATH="$work.bin:$PATH"
trap 'rm -rf "$work" "$work.bin"' EXIT
on() { printf '#!/bin/sh\necho %s\n' "$1" > "$work.bin/uname"; chmod +x "$work.bin/uname"; } # on SYSTEM: what uname says
on Linux
at init -q -b main
echo a > "$work/docs/a.md"
commit base
said "nothing changed since main"
at checkout -q -b change
echo 'package cli' > "$work/cli/a_test.go"
commit 'a commit of the change'
said "bash tests/fast.sh go"
echo b > "$work/docs/a.md" && echo '{}' > "$work/cli/new_test.go"
said "bash tests/fast.sh go docs"
said "bash tests/fast.sh go docs" HEAD
rm "$work/cli/new_test.go"
said "bash tests/fast.sh docs" HEAD
echo x > "$work/NOTICE" && at checkout -q -- docs/a.md
said "no test reads the 1 changed files" HEAD
said "select: no commit nowhere here: name the one that your change starts from" nowhere
ok "the command holds the commits, the changed files and the new ones since main, or since the commit that is named"
mkdir "$work/config" && echo x > "$work/config/a.toml"
said "bash tests/fast.sh install doctor boundary docs" HEAD
on Darwin
said "bash tests/fast.sh boundary docs
scripts/dev/linux-gate/gate.sh one 'bash tests/fast.sh install doctor'" HEAD
rm -r "$work/config" && echo b > "$work/docs/a.md"
said "bash tests/fast.sh docs" HEAD
ok "on a Mac, what needs Linux is a command of its own, in a container"
