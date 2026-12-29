#!/usr/bin/env bash
# select.sh [BASE]: the tests that your change needs, as the command to run:
#
#   bash tests/select.sh            # what differs from main: commits, changed files and new ones
#   bash tests/select.sh HEAD       # only what is not committed yet
#   git diff --name-only A B | bash tests/select.sh --paths [COMMIT]   # the items alone, one a line, for the paths on
#                                   # standard input (COMMIT: read the suites as they are there)
#
# On a Mac it prints two commands: what runs there, and what needs Linux, in a container.
#
# Two rules choose the items of tests/fast.sh: the table below, by path, and what the suites read: a path selects each
# suite that names it, or a folder above it, as $REPO/PATH.
set -uo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

# select_items [COMMIT]: the items that the paths on standard input (one a line) select, each once
select_items() {
  local paths
  paths=$(cat)
  { printf '%s\n' "$paths" | path_items; printf '%s\n' "$paths" | readers "${1:-}"; } | awk 'NF && !seen[$0]++'
}

# readers [COMMIT]: the suites (tests/NAME.test.sh, the commit's or the working tree's) that read a path on standard
# input, or a folder above it. A path that a library of tests/lib/ names counts for each suite that sources it as
# $REPO/tests/lib/NAME.sh. Left out: VERSION (go and docs check it; the other suites only name the build with it), a
# bare top-level folder ($REPO/cli), tmp/ and node_modules (never committed), and the privileged suite (it needs root).
readers() {
  local sha=${1:-} pat='\$\{?REPO\}?"?/[A-Za-z0-9_./-]+'
  awk 'function kept(ref) { return !(ref == "VERSION" || ref !~ /\// && ref !~ /\./ || ref ~ /^tmp\// || ref ~ /node_modules/) }
    NR == FNR {
      ref = $2; sub(/\/+$/, "", ref)
      if ($1 ~ /^tests\/lib\//) { lib[++m] = $1; libat[m] = ref; next }   # a library names it: credited below
      if ($1 == "privileged" || !kept(ref)) next
      refs[++n] = $1; at[n] = ref
      if (ref ~ /^tests\/lib\/[^\/]+\.sh$/) sources[ref] = sources[ref] " " $1
      next
    }
    FNR == 1 { for (j = 1; j <= m; j++) if (kept(libat[j])) { k = split(sources[lib[j]], by, " "); for (i = 1; i <= k; i++) { refs[++n] = by[i]; at[n] = libat[j] } } }
    { for (i = 1; i <= n; i++) if ($0 == at[i] || index($0, at[i] "/") == 1) print refs[i] }' <(
    if [[ -n "$sha" ]]; then git -C "$REPO" grep -oE "$pat" "$sha" -- 'tests/*.test.sh' 'tests/lib/*.sh' | sed "s|^$sha:||"
    else (cd "$REPO" && grep -oE "$pat" tests/*.test.sh tests/lib/*.sh); fi 2>/dev/null |
      sed -nE 's|^tests/([a-z0-9-]+)\.test\.sh:\$\{?REPO\}?"?/|\1 |p; s|^(tests/lib/[A-Za-z0-9_.-]+\.sh):\$\{?REPO\}?"?/|\1 |p') -
}

# path_items: the items that the table selects for the paths on standard input, each once
path_items() {
  awk -v repo="$REPO" '
    function add(item) { if (!(item in seen)) { seen[item] = 1; order[++n] = item } }
    function replays() { add("replay:secrets"); add("replay:apply"); add("replay:diag"); add("replay:life"); add("replay:upgrade"); add("replay:install"); add("replay:harness") }
    # the recordings of `abox probe llm`: the probe suite runs them, no replay does
    /^cli\/testdata\/golden\/box-secrets\/probe\// { add("go"); add("probe"); next }
    /^cli\/testdata\/golden\/box-secrets\// { add("replay:secrets"); next }
    # Go tests read the apply and diag recordings too (apply/units_test.go, aliases_test.go, diag/*_test.go)
    /^cli\/testdata\/golden\/box-apply\// { add("go"); add("replay:apply"); next }
    /^cli\/testdata\/golden\/(diag|life|upgrade|install|harness)\// { split($0, p, "/"); if (p[4] == "diag") add("go"); add("replay:" p[4]); next }
    # the golden of the page that ext init --page writes holds a page test, which the vitest of web/ runs (vite.config.ts)
    /^cli\/internal\/cmds\/extcmd\/testdata\/golden\/init-page\// { add("go"); add("web-unit"); next }
    # the op goldens are typed fixtures of the web UI too (@golden in web/tsconfig.json)
    /^cli\/testdata\/golden\/ops\// { add("go"); add("web-unit"); next }
    /^cli\/.*_test\.go$/ || /^cli\/.*testdata\// { add("go"); next }
    /^cli\/internal\/(cmds\/probe\/|box\/probes\.go$)/ { add("go"); replays(); add("probe"); next }
    # the tokens of the web UI come from it (web/scripts/tokens.mjs)
    # brand.test.mjs holds the two copies of brand/ byte for byte (renderLook, renderArt); the Go tests compare values
    /^cli\/internal\/look\/tokens\.json$/ { add("go"); replays(); add("web-dist"); add("brand"); next }
    /^cli\/internal\/look\/art\.json$/ { add("go"); replays(); add("brand"); next }
    /^cli\// { add("go"); replays(); next }
    /^scripts\/golden\/(secrets|apply|diag|life|upgrade|install|harness)-verbs\.sh$/ { split($0, p, "[/-]"); add("replay:" p[3]); next }
    /^scripts\/golden\// { add("golden"); replays(); next }
    # a shipped manifest is in the replays (the extension records of the box, the lines of its units and hooks); its
    # other files are not (the listings of the trees leave opt/abox/extensions out, the records mask the digest)
    # the command checks of docs and website (tests/lib/commands.sh) read each manifest: its alias and its words
    /^extensions\/[^\/]+\/extension\.json$/ { add("go"); add("runner"); replays(); add("docs"); add("website"); next }
    # the page of an extension and its page tests (test/*.test.tsx) are in the vitest of web/ (web-unit)
    /^extensions\/[^\/]+\/(web\/|test\/[^\/]+\.test\.tsx$)/ { add("go"); add("runner"); add("web-unit"); next }
    # the render of a harness (main.ts, src/, config/) writes the configuration folder the install, life, upgrade and
    # apply replays list (etc/abox/HARNESS/) and the restart inputs of its record
    /^extensions\/(opencode|claude-code)\/(main\.ts$|src\/|config\/)/ { add("go"); add("runner"); replays(); next }
    /^extensions\// { add("go"); add("runner"); next }
    # the examples: the Go test holds each as an outside tree, the runner lane runs their tests, the vitest of web-unit
    # their pages (examples/NAME/test/*.test.tsx)
    /^examples\// { add("go"); add("runner"); add("web"); add("web-unit"); next }
    /^runner\/test\/(e2e-|golden\/e2e\/)/ { add("runner"); add("e2e"); next }
    # Go tests hold the copies of the kit and the runner in the client equal to these (scripts/dev/kit.mjs writes them;
    # the preview, authoring and localrun tests of cli/internal/ext) or read them (the frame of the preview, the grant)
    /^scripts\/dev\/kit\.mjs$/ { add("go"); next }
    /^runner\/src\/(extmain\.ts|web\/(auth|http)\.ts)$/ { add("go"); add("runner"); add("e2e"); add("boundary"); next }
    /^web\/public\/kit\// || /^web\/src\/views\/settings-page\.tsx$/ { add("go"); add("web"); add("web-dist"); add("web-unit"); add("boundary"); add("runner:architecture"); if ($0 ~ /^web\/src\//) add("docs"); next }
    /^web\/kit\// { add("go"); add("web"); add("web-dist"); add("web-unit"); next }
    # the boundary (cli/internal/layers) reads runner/src, web/, config/, systemd/ and contracts/ too; the import rule
    # (runner/test/architecture.test.ts) reads web/src
    # the view types are @api/types of the web UI (types.ts re-exports its folder): its typecheck and vitest
    /^runner\/src\/observe\// { add("runner"); add("e2e"); add("boundary"); add("web-unit"); next }
    /^runner\/src\// { add("runner"); add("e2e"); add("boundary"); next }
    /^runner\/package\.json$/ { add("runner"); add("e2e"); add("boundary"); next }
    /^runner\// { add("runner"); add("e2e"); next }
    # the word check of the docs suite (tests/docs.test.sh) reads web/src, web/README.md, the README of each contract and
    # brand/, and site/src, website/src and config (their rules below)
    # web-unit: the typecheck, eslint and the vitest of the web UI, for its sources, its package, its build settings and
    # its lint settings
    /^web\/boxes(\/|\.config\.ts$)/ { add("web"); add("web-dist"); add("web-unit"); add("boundary"); add("docs"); next }
    /^web\/(src|public)\// { add("web"); add("web-dist"); add("web-unit"); add("boundary"); add("runner:architecture"); if ($0 ~ /^web\/src\//) add("docs"); next }
    /^web\// { add("web"); add("web-dist"); if ($0 ~ /^web\/(package\.json|package-lock\.json|vite\.config\.ts|tsconfig\.json|eslint\.config\.js)$/ || $0 ~ /^web\/scripts\//) add("web-unit"); if ($0 == "web/README.md") add("docs"); next }
    /^contracts\// { add("go"); add("runner"); add("e2e"); if ($0 ~ /^contracts\/[^\/]+\/README\.md$/) add("docs"); next }
    # publish: the joined site and its script (scripts/site.sh), for a change to either part or to the script
    /^scripts\/site(\.sh|-check\.mjs|-serve\.mjs)$/ { add("publish"); next }
    /^site\/src\/extensions\// { add("go"); add("site"); add("docs"); add("publish"); next }
    /^site\/src\// { add("site"); add("docs"); add("publish"); next }   # the word check of docs reads site/src
    /^site\// { add("site"); add("publish"); next }
    # the website: its suite; its package files select the dependency guard too
    /^website\/(package\.json|package-lock\.json|\.npmrc|ALLOWED_DEPS)$/ { add("website"); add("web-deps"); add("publish"); next }
    /^website\/src\// { add("website"); add("docs"); add("publish"); next }   # the word check of docs reads website/src
    /^website\// { add("website"); add("publish"); next }
    # brand/, the source of the look: its own tests; it generates cli/internal/look/tokens.json (a Go test holds the two
    # equal), which the tokens of the web UI and the theme of the docs site read; the website reads its CSS,
    # fonts, marks, parts and pictures; the web UI takes its parts, CSS, fonts and marks through @brand (its typecheck and
    # vitest, web-unit), and its parts and CSS ship in the built web UI, so the boundary reads them
    /^brand\// { add("brand"); add("go"); add("web"); add("web-dist"); add("web-unit"); if ($0 ~ /^brand\/(parts|css)\//) add("boundary"); add("site"); add("website"); add("docs"); next }
    /^tests\/privileged\.test\.sh$/ { next }   # root in a systemd container: scripts/dev/privileged/run.sh, never the gate
    # a suite that the change deletes selects nothing (fast.sh has no such item)
    /^tests\/[a-z0-9-]+\.test\.sh$/ { s = $0; sub(/^tests\//, "", s); sub(/\.test\.sh$/, "", s); if ((getline line < (repo "/" $0)) >= 0) add(s); close(repo "/" $0); next }
    /^tests\/select\.sh$/ { next }   # its reader is select, by the second rule
    /^tests\// { add("cli"); add("install"); add("doctor"); next }
    /^config\// { add("install"); add("doctor"); add("boundary"); add("docs"); next }   # the word check of docs reads config
    /^systemd\// { add("install"); add("doctor"); add("boundary"); next }
    /^(install|install-client|uninstall)\.sh$/ || /^lib\// { add("install"); add("installer"); next }
    /^VERSION$/ { add("go"); add("docs"); next }
    /\.md$/ || /^docs\// { add("docs"); next }
    END { for (i = 1; i <= n; i++) print order[i] }
  '
}

case "${1:-}" in
  --paths) select_items "${2:-}"; exit ;;
  -h | --help) awk 'NR > 1 && !/^#/ { exit } NR > 1 { sub(/^# ?/, ""); print }' "${BASH_SOURCE[0]}"; exit ;;
esac

cd "$REPO" || exit 2
ref=${1:-main}
[[ -n "${1:-}" ]] || git rev-parse -q --verify "$ref^{commit}" >/dev/null || ref=origin/main
base=$(git merge-base "$ref" HEAD 2>/dev/null) || { echo "select: no commit $ref here: name the one that your change starts from" >&2; exit 2; }
paths=$({ git diff --name-only "$base"; git ls-files --others --exclude-standard; } | sort -u)
[[ -n "$paths" ]] || { echo "nothing changed since $ref"; exit 0; }
items=$(printf '%s\n' "$paths" | select_items | paste -sd ' ' -)
[[ -n "$items" ]] || { echo "no test reads the $(wc -l <<<"$paths" | tr -d ' ') changed files"; exit 0; }
if [[ "$(uname -s)" != Darwin ]]; then echo "bash tests/fast.sh $items"; exit 0; fi
# what a Mac runs itself; every other item needs Linux
here="" there=""
for item in $items; do
  case "$item" in
    go | gofull | runner | runner:* | e2e | e2e:* | select | ledger | public | secrets | boundary | stale-artifacts | client) here="$here $item" ;;
    docs | site | website | publish | brand | web-unit | web-dist | web-deps) here="$here $item" ;;
    *) there="$there $item" ;;
  esac
done
[[ -z "$here" ]] || echo "bash tests/fast.sh$here"
[[ -z "$there" ]] || echo "scripts/dev/linux-gate/gate.sh one 'bash tests/fast.sh${there}'"
