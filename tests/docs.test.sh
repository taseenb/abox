#!/usr/bin/env bash
# Docs contract: what the docs tell an operator to run or look at must exist. Every `abox <command>` and `--flag` in a
# code span or fenced block is in the CLI; every file the docs place under the service state, /etc/abox or the
# credential store is named by the code or shipped config.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO"
TMP=$(mktemp -d /tmp/abox-docs-test.XXXXXX)
trap 'rm -rf "$TMP"' EXIT

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

# The roots: the internal docs and the site's hand-written pages; the generated reference/ is the code's.
ROOTS=(docs site/src/content/docs site/src/extensions)
GENERATED=site/src/content/docs/reference
# doc_files BASE: the Markdown under BASE's roots, the generated reference left out, one per line.
doc_files() {
  local base=$1 root
  for root in "${ROOTS[@]}"; do
    [[ -d "$base/$root" ]] || continue
    find "$base/$root" -type f \( -name '*.md' -o -name '*.mdx' \) -not -path "$base/$GENERATED/*"
  done | sed "s|^$base/||" | sort
}
DOCS=(README.md config/abox-README.md)
while IFS= read -r f; do DOCS+=("$f"); done < <(doc_files "$REPO")

# the commands, their flags and the client's registry (shared with tests/website.test.sh)
# shellcheck source=tests/lib/commands.sh
. "$REPO/tests/lib/commands.sh"

# missing_sudo: a fenced-block line that runs a root-only verb without sudo (client lines and docs/client.md exempt). The README's and the
# site's examples are for the laptop and its default box, with no `-b` (brand/voice.md), so there a block is the box's own when a line of it has sudo.
missing_sudo() {
  local verbs=$1
  shift
  awk -v verbsfile="$verbs" '
    BEGIN { while ((getline v < verbsfile) > 0) if (v ~ /^=/) known[substr(v, 2)] = 1; else root[v] = 1 }
    FNR == 1 { fenced = 0 }
    /^[ \t]*```/ { if (fenced && (own || !laptops)) printf "%s", found; fenced = !fenced; found = ""; own = 0; laptops = FILENAME ~ /(^|\/)(README\.md$|site\/)/; next }
    fenced {
      line = $0
      if (line ~ /^[ \t]*sudo abox /) own = 1
      sub(/#.*/, "", line); gsub(/^[ \t]+|[ \t]+$/, "", line); sub(/^\$ /, "", line)
      if (line !~ /^abox /) next
      split(line, w, " ")
      if (w[2] == "-b" || w[2] == "--box" || w[2] ~ /^--box=/) next
      # a two-word verb is that verb (`abox model show` is not `abox model`)
      if (root[w[2] " " w[3]] || (root[w[2]] && !known[w[2] " " w[3]])) found = found FILENAME ":" FNR ": " $0 "\n"
    }
  ' "$@"
}

echo "== the commands and flags the docs name exist"
build_client_registry
commands_of > "$TMP/commands"
flag_index > "$TMP/flags"
[[ "$(wc -l < "$TMP/commands")" -ge 15 ]] || { cat "$TMP/commands"; fail "could not read the command list from abox --help"; }
for expected in install upgrade status doctor config repos auth provider model standby run history backup restore export logs journal; do
  grep -qxF -- "$expected" "$TMP/commands" || fail "abox --help does not list $expected"
done
abox_commands "${DOCS[@]}" > "$TMP/refs"
[[ "$(wc -l < "$TMP/refs")" -ge 40 ]] || { echo "only $(wc -l < "$TMP/refs") abox commands found in the docs"; fail "the docs scan found almost nothing; the extractor is broken"; }
problems=$(check_commands "$TMP/commands" "$TMP/flags" "$TMP/refs")
[[ -z "$problems" ]] || { printf '%s\n' "$problems" >&2; fail "the docs name a command or flag that does not exist"; }
ok "$(wc -l < "$TMP/refs" | tr -d ' ') documented abox commands all exist"

echo "== the client's commands and flags the docs name exist"
client_refs=$(grep -cE ':abox (-b|--box)|:abox (add|list|show|remove|default|update|self|disconnect|commands)( |$)|:abox install [^-]' "$TMP/refs" || true)
[[ "$client_refs" -ge 20 ]] || fail "only $client_refs client commands found in the docs; the extractor or the docs lost them"
grep -E '^(README\.md|site/)' "$TMP/refs" | to_default_box > "$TMP/laptop.refs"
[[ "$(wc -l < "$TMP/laptop.refs")" -ge 200 ]] || fail "the README and the site hold almost no laptop command; the extractor is broken"
client_problems=$(cat "$TMP/refs" "$TMP/laptop.refs" > "$TMP/client.refs"; check_client_lines "$TMP/client.refs" "$TMP/client-commands.tsv" "$TMP/flags")
[[ -z "$client_problems" ]] || { printf '%s\n' "$client_problems" >&2; fail "the docs name a client command or flag that does not exist"; }
ok "$client_refs documented client commands all exist in abox commands --json"

echo "== the on-box examples of root-only verbs say sudo"
jq -r '.commands[] | if (.needs | index("root")) then .command else "=" + .command end' "$TMP/commands.json" > "$TMP/root-verbs"
[[ "$(grep -vc '^=' "$TMP/root-verbs")" -ge 10 ]] || fail "could not read the root-only verbs from abox commands --json"
sudo_docs=()
for doc in "${DOCS[@]}"; do [[ "$doc" == docs/client.md ]] || sudo_docs+=("$doc"); done
sudo_problems=$(missing_sudo "$TMP/root-verbs" "${sudo_docs[@]}")
[[ -z "$sudo_problems" ]] || { printf '%s\n' "$sudo_problems" >&2; fail "an on-box example runs a root-only verb without sudo"; }
ok "every on-box example of the $(grep -vc '^=' "$TMP/root-verbs") root-only verbs says sudo"

# A documented path's last name under abox's state, /etc/abox, /opt/abox or the credential store must be in the code,
# units or config; KNOWN lists names other tools write.
KNOWN=(
  config.json.bak         # the deployed config's backups, built as dest + ".bak." + a stamp (cli/internal/apply/config.go Deploy)
  opencode.log            # written by the OpenCode server itself (docs/operations.md names it for the plugin runbook)
  greeting.conf           # the example extension's rendered file (the tutorial's hello, abox-extensions' hello-world)
)
doc_paths() {
  grep -ohE '(~abox/\.local/state/abox|~abox/\.local/share/opencode|/etc/abox|/etc/credstore\.encrypted|/opt/abox)(/[A-Za-z0-9_.-]+)+' "$@" 2>/dev/null \
    | sort -u
}

# files_missing: stdin the documented paths; prints those whose last name (a trailing "." dropped) no source mentions.
# A name the one grep -o missed (only ever inside a longer one) is looked for alone.
files_missing() {
  local list=$TMP/doc-paths names=$TMP/doc-names found=$TMP/doc-found name path
  awk -v known="${KNOWN[*]}" '
    BEGIN { n = split(known, k, " "); for (i = 1; i <= n; i++) skip[k[i]] = 1 }
    { name = $0; sub(/.*\//, "", name); sub(/\.$/, "", name); if (name != "" && !(name in skip)) print name "\t" $0 }
  ' > "$list"
  cut -f1 "$list" | sort -u > "$names"
  [[ -s "$names" ]] || return 0
  { grep -rhoaF -f "$names" bin lib runner/src systemd config extensions install.sh uninstall.sh 2>/dev/null
    grep -rhoaF -f "$names" --include='*.go' --exclude='*_test.go' cli/cmd cli/internal 2>/dev/null; } | sort -u > "$found"
  while IFS=$'\t' read -r name path; do
    grep -qxF -- "$name" "$found" && continue
    { grep -rqF -- "$name" bin lib runner/src systemd config extensions install.sh uninstall.sh 2>/dev/null \
        || grep -rqF --include='*.go' --exclude='*_test.go' -- "$name" cli/cmd cli/internal 2>/dev/null; } \
      || echo "$path (nothing under bin/, lib/, runner/src, systemd/, config/, extensions/ or the Go sources mentions $name)"
  done < "$list"
}

echo "== the files the docs name exist"
missing=$(doc_paths "${DOCS[@]}" | files_missing)
[[ -z "$missing" ]] || { printf '%s\n' "$missing" >&2; fail "the docs name a file the code never mentions"; }
ok "every documented file name is one the code knows"

# The runner and the binary each carry a copy of the cost notices, and the operations doc quotes both: same words.
echo "== the Memory cost notices of the runner and the CLI are the docs' words"
cli_notice=$(sed -n 's/^func ModelCostNotice(name string) string { return name + " \(.*\)" }$/Memory \1/p' cli/internal/box/modelinfo.go)
ts_line=$(jq -r '.notice // empty' extensions/hindsight/extension.json)
[[ -n "$cli_notice" && -n "$ts_line" ]] || fail "could not read the Memory notices from cli/internal/box/modelinfo.go and extensions/hindsight/extension.json"
[[ "$cli_notice" == "Memory costs are not included in the totals." ]] || fail "the static notice changed: '$cli_notice'"
[[ "$ts_line" == "Memory costs are not included; check your provider." ]] || fail "the cost-line notice changed: '$ts_line'"
grep -qF -- "$cli_notice" docs/operations.md || fail "docs/operations.md does not quote the static Memory notice"
grep -qF -- "$ts_line" docs/operations.md || fail "docs/operations.md does not quote the cost-line Memory notice"
ok "'$ts_line' and '$cli_notice' are the same in code and docs"

warn_text=$(grep -o '\*\*Warning:\*\* cost not reported by the harness for \${names}: shown as \$0, not counted against the cost limits\.' runner/src/notices.ts | head -n 1)
[[ -n "$warn_text" ]] || fail "runner/src/notices.ts no longer has the unpriced-model warning"
grep -qF '**Warning:** cost not reported by the harness for <ref>: shown as $0, not counted against the cost limits.' docs/operations.md || fail "docs/operations.md does not quote the unpriced run's line"
grep -qF 'has no price; its cost counts as $0 and the cost limits do not apply.' docs/operations.md || fail "docs/operations.md does not quote the unpriced-model warning"
ok "the unpriced-model warning is quoted by the docs"


# unknown_web_verbs VERBS: stdin reference lines; prints those that run `abox web VERB` with a VERB not in VERBS.
unknown_web_verbs() {
  VERBS=$1 awk -F: '
    BEGIN { n = split(ENVIRON["VERBS"], v, "\n"); for (i = 1; i <= n; i++) has[v[i]] = 1 }
    { split($3, w, " "); if (w[2] == "web" && w[3] ~ /^[a-z]/ && !(w[3] in has)) print }
  '
}

doc_default() {
  awk -F'|' -v k="\`$2\`" '{ c = $2; gsub(/^ +| +$/, "", c) } c == k { d = $3; gsub(/[ `]/, "", d); print d; exit }' "$1"
}

number_words=(zero one two three four five six seven eight nine ten)
digits_or_word() { echo "($1|${number_words[$1]:-$1})"; }

echo "== every web verb the docs name exists, and every limits key has its row"
web_verbs=$(awk -F'\t' '$1 ~ /^web [a-z]/ { split($1, w, " "); print w[2] }' "$TMP/client-commands.tsv" | sort -u)
[[ "$(wc -l <<<"$web_verbs" | tr -d ' ')" -ge 4 ]] || fail "could not read the web verbs from abox commands --json: '$web_verbs'"
bad_verbs=$(abox_commands "${DOCS[@]}" | unknown_web_verbs "$web_verbs")
[[ -z "$bad_verbs" ]] || fail "the docs name an abox web verb the CLI does not have (it has: $(tr '\n' ' ' <<<"$web_verbs")): $(tr '\n' ' ' <<<"$bad_verbs")"
limit_keys=$(sed -n 's/^var LimitKeys = \[\]string{\(.*\)}$/\1/p' cli/internal/box/config.go | grep -o '"[a-z_]*"' | tr -d '"')
[[ "$(wc -l <<<"$limit_keys" | tr -d ' ')" -ge 5 ]] || fail "could not read the limits keys from cli/internal/box/config.go"
for key in $limit_keys; do
  grep -qF -- "\`limits.$key\`" docs/reference.md || fail "docs/reference.md has no row for limits.$key"
done
ok "the docs name only web verbs the CLI has; docs/reference.md has a row for every limits key"

echo "== the numbers the web docs quote are the code's"
port=$(sed -n 's/^.*`var:"ABOX_WEB_PORT" def:"\([0-9]*\)"`$/\1/p' cli/internal/box/paths.go)
grant_s=$(sed -n 's/^[a-z ]*const GRANT_TTL_SECONDS = \([0-9]*\);$/\1/p' runner/src/web/auth.ts)
session_h=$(sed -n 's/^[a-z ]*const SESSION_SECONDS = \([0-9]*\) \* 60 \* 60;$/\1/p' runner/src/web/auth.ts)
preview=$(sed -n 's/^[a-z ]*const PREVIEW_CHARS = \([0-9]*\);$/\1/p' runner/src/mask.ts)
run_mib=$(sed -n 's/^[a-z ]*const TRAIL_RUN_MAX_BYTES = \([0-9]*\) \* 1024 \* 1024;$/\1/p' runner/src/run/trail.ts)
keep_days=$(sed -n 's/^[a-z ]*const DEFAULT_TRAIL_RETENTION_DAYS = \([0-9]*\);$/\1/p' runner/src/config-limits.ts)
cap_mb=$(sed -n 's/^[a-z ]*const DEFAULT_TRAIL_MAX_MB = \([0-9]*\);$/\1/p' runner/src/config-limits.ts)
for v in port grant_s session_h preview run_mib keep_days cap_mb; do
  [[ -n "${!v}" ]] || fail "could not read $v from the code"
done
[[ $((grant_s % 60)) == 0 ]] || fail "the login link lasts $grant_s s, which is not a whole number of minutes: say it in the docs and teach this test"
minutes=$((grant_s / 60))
problems=""
claim() { grep -qE -- "$2" "$1" || problems+="$1 does not say: $3"$'\n'; }
claim docs/operations.md "127\.0\.0\.1:$port" "the web UI is on 127.0.0.1:$port"
claim docs/reference.md "127\.0\.0\.1:$port" "the web UI is on 127.0.0.1:$port"
claim docs/operations.md "$(digits_or_word "$minutes") minutes" "the login link lasts $minutes minutes"
claim docs/security-web.md "$(digits_or_word "$minutes") minutes" "the login link lasts $minutes minutes"
claim docs/security-web.md "$session_h hours" "a login lasts $session_h hours"
claim docs/security-web.md "${preview}[- ]character" "previews are $preview characters"
claim docs/reference.md "$preview-character" "previews are $preview characters"
claim docs/operations.md "$run_mib MiB" "a run's trail stops at $run_mib MiB"
for doc in docs/reference.md docs/operations.md; do
  [[ "$(doc_default "$doc" limits.trail_retention_days)" == "$keep_days" ]] \
    || problems+="$doc: limits.trail_retention_days defaults to '$(doc_default "$doc" limits.trail_retention_days)', the code says $keep_days"$'\n'
  [[ "$(doc_default "$doc" limits.trail_max_mb)" == "$cap_mb" ]] \
    || problems+="$doc: limits.trail_max_mb defaults to '$(doc_default "$doc" limits.trail_max_mb)', the code says $cap_mb"$'\n'
done
[[ -z "$problems" ]] || { printf '%s' "$problems" >&2; fail "a web doc quotes a number the code does not use"; }
ok "port $port, $minutes-minute link, $session_h-hour login, $preview-character previews, $run_mib MiB per run, $keep_days days and $cap_mb MB agree with the docs"

echo "== the words: one name for the web UI, and abox lowercase"
# stray_words PATH...: the whole words that a text the user reads never says (brand/voice.md, "Words to keep out"): "dashboard" or "dashboards" in any case, "ABOX" and "Abox" in their
# case. Left out: test data, built files (dist/), the voice guide's own list, and the header names X-Abox-* (a protocol's
# names, not the product's)
stray_words() {
  local skip=(--exclude='*.test.*' --exclude-dir=test --exclude-dir=testdata --exclude-dir=__tests__ --exclude-dir=dist
    --exclude-dir=node_modules --exclude=voice.md)
  { grep -rniwE "${skip[@]}" 'dashboards?' "$@" || true
    grep -rnwE "${skip[@]}" 'ABOX|Abox' "$@" | sed -E 's/X-Abox-[A-Za-z-]+//g' | grep -wE 'ABOX|Abox' || true; } | cut -c1-160
}
# the README, the roadmap, the docs, the shipped config, the docs site's and the website's sources, the brand, the web
# UI's README and visible text, the contracts' READMEs
stray=$(stray_words README.md ROADMAP.md docs config site/src website/src brand web/README.md contracts/*/README.md web/src)
[[ -z "$stray" ]] || { printf '%s\n' "$stray" >&2; fail "a text says \"dashboard\" (the name is the web UI) or \"ABOX\"/\"Abox\" (the name is abox)"; }
ok "no \"dashboard\", \"ABOX\" or \"Abox\" in the README, the roadmap, the docs, config, the sites' sources, brand/, the web UI or the contracts"

echo "== the words: no figure"
# figure_words PATH...: FILE:N:TEXT for each whole word that a text the user reads never says (brand/voice.md, "Words to
# keep out"): "robot", "robots" and "mascot" in any case. Left out: built files; the test data of web/src (a test's
# /robot mention prefix), by the path given, not a name at any depth; the voice guide's own list (brand/voice.md, by its
# path); and <meta name="robots"> (the crawlers' word). "Roboto" in a font stack is another word. CHANGELOG.md and the
# roadmap's history are not read.
figure_words() {
  local path skip
  for path in "$@"; do
    skip=(--exclude-dir=dist --exclude-dir=node_modules)
    case $path in
      web/src) skip+=(--exclude='*.test.*' --exclude-dir=test --exclude-dir=testdata --exclude-dir=__tests__) ;;
    esac
    grep -rHniwE "${skip[@]}" 'robots?|mascots?' "$path" |
      perl -ne 'my ($at, $t) = /^([^:]*:\d+:)(.*)$/s; print if ($t =~ s/<meta name="robots"[^>]*>//gr) =~ /\b(?i:robots?|mascots?)\b/' || true
  done | perl -ne 'print unless m{^brand/voice\.md:}' | cut -c1-160
}
# the README, the docs, the docs site's sources, the web UI (its page, sources and README) and brand/: one list for the
# scan and the planted run, so a root dropped from it fails the planted run
figure_roots=(README.md docs site/src web/index.html web/src web/README.md brand)
figures=$(figure_words "${figure_roots[@]}")
[[ -z "$figures" ]] || { printf '%s\n' "$figures" >&2; fail "a text names a robot or a mascot: abox draws no figure (brand/voice.md)"; }
# one planted word under each root, beside each exception
mkdir -p "$TMP/figures/docs" "$TMP/figures/site/src/content/docs/test" "$TMP/figures/web/src/x" "$TMP/figures/brand"
printf '%s\n' 'A robot hands the work on.' > "$TMP/figures/README.md"
printf '%s\n' 'The mascot waves.' > "$TMP/figures/web/README.md"
printf '%s\n' 'A Robot builds.' 'The robotic arm is another word.' > "$TMP/figures/docs/a.md"
printf '%s\n' 'A robot builds.' > "$TMP/figures/docs/voice.md"
printf '%s\n' 'The mascot opens it.' > "$TMP/figures/site/src/content/docs/test/p.md"
printf '%s\n' 'font-family: Roboto, sans-serif;' '/* a ROBOT */' > "$TMP/figures/site/src/b.css"
printf '%s\n' '<meta name="robots" content="noindex" />' '<p>Two mascots.</p>' > "$TMP/figures/web/index.html"
printf '%s\n' '/** never a robot */' > "$TMP/figures/web/src/x/c.tsx"
printf '%s\n' 'post("@abox /robot build");' > "$TMP/figures/web/src/x/c.test.tsx"
printf '%s\n' '| robot, mascot | the role |' > "$TMP/figures/brand/voice.md"
printf '%s\n' 'Robots read everything twice.' > "$TMP/figures/brand/d.md"
for root in "${figure_roots[@]}"; do [[ -e "$TMP/figures/$root" ]] || fail "no word planted under the figure check's root $root"; done
planted=$(cd "$TMP/figures" && figure_words "${figure_roots[@]}" | cut -d: -f1,2 | LC_ALL=C sort | tr '\n' ' ')
[[ "$planted" == "README.md:1 brand/d.md:1 docs/a.md:1 docs/voice.md:1 site/src/b.css:2 site/src/content/docs/test/p.md:1 web/README.md:1 web/index.html:2 web/src/x/c.tsx:1 " ]] \
  || fail "the figure word check found '$planted', not the nine planted words"
ok "no robot or mascot in the README, the docs, the docs site, the web UI or brand/ (a planted one in each is found)"

echo "== the harnesses are equals: none the default, none instead of or beside another"
# ranked_harnesses PATH...: FILE:N: TEXT for each place where a harness's name or id (any case), or in code an
# interpolation of a name or a harness ({name}, ${harnessName(h)}), is within 40 characters of the same sentence of "the
# default", "by default", "instead of", "beside" or "also", or is followed by "(default)" (brand/voice.md). Each file is read whole, so a sentence wrapped after the name is caught (a blank line ends it); N is
# the line the match starts on. Left out: test data and built files (name a golden folder itself to read it). The
# operator docs are not read: they name the box's default where a command or a flag does, and their "beside" is often
# about something else.
ranked_harnesses() {
  find "$@" \( -name node_modules -o -name dist -o -name test -o -name testdata -o -name __tests__ \) -prune \
      -o -type f ! -name '*.test.*' -print0 |
    xargs -0 perl -0777 -ne 'BEGIN { $n = qr/(?:\b(?i:opencode|claude)(?i:-code)?\b|\{[^{}\n]*(?:[Nn]ame|[Hh]arness)[^{}\n]*\})/;
        $w = qr/(?i:\bthe default\b|\bby default\b|\binstead of\b|\bbeside\b|\balso\b)/; $s = qr/(?:[^.!?\n]|\n(?!\s*\n))/ }
      while (/$n$s{0,40}?(?:$w|\(default\))|$w$s{0,40}?$n/g) {
        my $line = 1 + (substr($_, 0, $-[0]) =~ tr/\n//);
        print "$ARGV:$line: ", substr(substr($_, $-[0], $+[0] - $-[0]) =~ s/\s+/ /gr, 0, 160), "\n" }' | sort -u
}
# the CLI's sentences as it says them, the names filled in: its goldens (cli's strings name no harness themselves)
cli_goldens() { find cli -type d -path '*/testdata/golden' -prune -print | sort; }
# the brand's surfaces: the README, the website, the docs site's home and Get started, brand/ (the voice guide
# included) and the web UI
goldens=(); while IFS= read -r d; do goldens+=("$d"); done < <(cli_goldens)
ranked=$(ranked_harnesses README.md website/src site/src/content/docs/index.md site/src/content/docs/get-started brand web/src "${goldens[@]}")
[[ -z "$ranked" ]] || { printf '%s\n' "$ranked" >&2; fail "a brand surface or the CLI ranks the harnesses: no harness is \"the default\", nor runs \"instead of\", \"beside\" or \"also\" next to another"; }
ok "no harness is the default, or instead of, beside or also next to another, in the README, the website, the docs site's home and Get started, brand/, the web UI or the CLI's sentences (its goldens)"

echo "== the harnesses in their names' order: Claude, then OpenCode"
# opencode_first PATH...: FILE:N: LINE for each line that lists OpenCode before Claude, by name, alias or id: "OpenCode or
# Claude", "the OpenCode server or Claude", "OpenCode, Claude or both", "OpenCode's or Claude's", "`abox opencode` and
# `abox claude`", "(`opencode`, `claude-code`)". Left out: test data, built
# files, the contracts (an interface's frozen text, copied byte for byte) and the docs site's generated reference.
opencode_first() {
  find "$@" \( -name node_modules -o -name dist -o -name test -o -name testdata -o -name __tests__ -o -name contracts \
      -o -path '*/content/docs/reference' \) -prune -o -type f ! -name '*.test.*' -print0 |
    xargs -0 perl -ne 'print "$ARGV:$.: ", substr($_, 0, 160) =~ s/\n//r, "\n"
        if /\b(?i:abox )?(?i:opencode)\b(?:\x27s)?(?: [a-z]+)?`?(?:,? (?:or|and(?: for)?)|,) `?(?:the |abox )?(?i:claude)\b/;
      close ARGV if eof' | sort
}
first=$(opencode_first README.md docs site/src website/src brand web/src extensions config)
[[ -z "$first" ]] || { printf '%s\n' "$first" >&2; fail "a list names OpenCode before Claude: the harnesses go in their names' order"; }
ok "every list of the harnesses in the README, docs/, the sites, brand/, the web UI, the extensions and config names Claude first"

echo "== the harness is named Claude where the person sees it"
# old_claude_names ROOT: FILE:N for each "Claude Agent" under ROOT that is not the SDK's name (the Claude Agent SDK, also
# across a line break) nor the branding guidelines' own words (allow "Claude Agent"). The CHANGELOG is
# history; tests/fixtures/opencode is OpenCode's own provider list (its vendor data).
old_claude_names() {
  local roots=() r
  for r in README.md ROADMAP.md config docs site/src extensions web/src cli runner/src runner/test contracts scripts tests; do
    [[ -e "$1/$r" ]] && roots+=("$r")
  done
  (( ${#roots[@]} )) || return 0
  (cd "$1" && find "${roots[@]}" \( -name node_modules -o -name dist -o -name .astro -o -path tests/fixtures/opencode \
      -o -path tests/docs.test.sh \) -prune -o -type f -print0 |
    xargs -0 perl -0777 -ne 'while (/Claude Agent(?!\s*(?:\/\/|\*|#)?\s*SDK)/g) { my $at = $-[0];
      next if $at >= 7 && substr($_, $at - 7, 7) eq q{allow "}; print "$ARGV:", 1 + (substr($_, 0, $at) =~ tr/\n//), "\n" }' | sort)
}
stray=$(old_claude_names "$REPO")
[[ -z "$stray" ]] || { printf '%s\n' "$stray" >&2; fail "the harness's display name is Claude: \"Claude Agent\" is only the SDK's name"; }
mkdir -p "$TMP/claude/docs" "$TMP/claude/extensions/x" "$TMP/claude/tests/fixtures/opencode"
printf '%s\n' 'Claude Agent runs.' 'The Claude Agent SDK, the Claude Agent' 'SDK and guidelines that allow "Claude Agent".' > "$TMP/claude/docs/a.md"
printf '%s\n' '{' '  "name": "Claude Agent"' '}' > "$TMP/claude/extensions/x/extension.json"
printf '%s\n' '{"name": "Claude Agent"}' > "$TMP/claude/tests/fixtures/opencode/c.json"
planted=$(old_claude_names "$TMP/claude" | tr '\n' ' ')
[[ "$planted" == "docs/a.md:1 extensions/x/extension.json:2 " ]] || fail "the Claude name check found '$planted', not the two planted names"
ok "\"Claude Agent\" appears only as the SDK's name (a planted name in a doc and a manifest is found)"

# page_ops_missing OPS FILE...: each operation a `"web": { "ops": [...] }` example of FILE asks (on one line or many)
# that OPS (runner/src/web/ops.ts, the catalog's copy) lacks, as FILE: NAME.
page_ops_missing() {
  local ops=$1; shift
  perl -0ne '
    BEGIN { open(my $f, "<", shift @ARGV) or die; local $/; my $t = <$f>; $has{$1} = 1 while $t =~ /^\s*"([a-z][a-z0-9_.]*)":\s*\{/mg }
    # a page may ask its own extension ops too (ID.NAME, the last "id" before its web.ops): those are not the helper ones
    while (/"web"\s*:\s*\{\s*"ops"\s*:\s*\[([^\]]*)\]/g) {
      my ($l, $at) = ($1, $-[0]); my ($id) = substr($_, 0, $at) =~ /.*"id"\s*:\s*"([a-z][a-z0-9-]*)"/s;
      while ($l =~ /"([^"]+)"/g) { my $op = $1; next if defined $id && index($op, "$id.") == 0; print "$ARGV: $op\n" unless $has{$op} }
    }
  ' "$ops" "$@"
}

echo "== the docs' pages ask operations the admin helper has"
page_examples=$(grep -lE '"web"[[:space:]]*:' "${DOCS[@]}" | wc -l | tr -d ' ')
[[ "$page_examples" -ge 2 ]] || fail "only $page_examples docs show a page's web.ops: the scan reads the wrong files"
missing_ops=$(page_ops_missing runner/src/web/ops.ts "${DOCS[@]}")
[[ -z "$missing_ops" ]] || { printf '%s\n' "$missing_ops" >&2; fail "a doc's page asks an operation runner/src/web/ops.ts does not have"; }
ok "every web.ops the docs show is an operation of the admin helper"

echo "== the README names the release"
readme_versions() { # FILE VERSION: the lines that name another release, one per problem
  local file=$1 version=$2 v
  v=$(sed -n 's/^> \*\*Status: early alpha (\([^)]*\))\.\*\*.*/\1/p' "$file")
  [[ "$v" == "$version" ]] || printf 'status banner: %s\n' "${v:-missing}"
  v=$(sed -n 's/^\*\*Works today (\([^)]*\)):\*\*.*/\1/p' "$file")
  [[ "$v" == "$version" ]] || printf 'Works today: %s\n' "${v:-missing}"
  { grep -oE -- '--release [0-9][0-9.]*[a-z]?' "$file" || true; } | sed 's/--release //' | sort -u | while read -r v; do
    [[ "$v" == "$version" ]] || printf -- '--release %s\n' "$v"
  done
}
version=$(tr -d '[:space:]' < VERSION)
if [[ "$version" == *-dev ]]; then
  ok "VERSION is $version: the README is checked on the release commit"
else
  problems=$(readme_versions README.md "$version")
  [[ -z "$problems" ]] || { printf '%s\n' "$problems" >&2; fail "README.md names another release than $version"; }
  ok "README.md names $version in its banner, Works today and any --release"
fi

echo "== the docs carry no version notes"
# version_notes FILE...: FILE:N:LINE for each line naming an abox release (0.2 on; 0.1.x is the examples'), once the
# forms that are facts, not history, are cut out (banner, --release/--version args, asset names, the update floor,
# the upgrade prompt, NAME@V pins, the reset marker, an upgrade record's from/to).
version_notes() {
  awk '
    {
      line = $0
      gsub(/\*\*Status: early alpha \(v?0\.[0-9.]+[a-z]?\)\.\*\*/, "", line)
      gsub(/\*\*Works today \(0\.[0-9.]+[a-z]?\):\*\*/, "", line)
      gsub(/--(release|version) v?0\.[0-9.]+/, "", line)
      gsub(/gh release download v0\.[0-9.]+/, "", line)
      gsub(/abox_0\.[0-9.]+_/, "", line)
      gsub(/([Oo]nly|updates) from 0\.[0-9.]+/, "", line)
      gsub(/from 0\.[0-9.]+ and no older/, "", line)
      gsub(/older than 0\.[0-9.]+/, "", line)
      gsub(/(abox 0\.[0-9]+ )?goes down only to 0\.[0-9.]+/, "", line)
      gsub(/this box runs abox 0\.[0-9.]+,/, "", line)
      gsub(/Upgrade [a-z]+ from abox 0\.[0-9.]+ to abox 0\.[0-9.]+\?/, "", line)
      gsub(/[A-Za-z0-9-]@v?0\.[0-9.]+/, "", line)
      gsub(/"mark": "[a-z-]+-0\.[0-9.]+"/, "", line)
      gsub(/"(from|to)": "0\.[0-9.]+"/, "", line)
      if (line ~ /(^|[^$0-9.A-Za-z_\/])v?0\.([2-9]|[1-9][0-9])(\.[0-9]+)*([^0-9]|$)/) print FILENAME ":" FNR ":" $0
    }
  ' "$@"
}
notes=$(version_notes README.md docs/*.md | cut -c1-160)
[[ -z "$notes" ]] || { printf '%s\n' "$notes" >&2; fail "a doc carries a version note: say what is true now (the history is in CHANGELOG.md)"; }
ok "README.md and docs/*.md name a release only in the banner, commands, the update floor and recorded values"

echo "== the site's pages are checked, its generated reference is not"
mkdir -p "$TMP/tree/site/src/content/docs/how-to" "$TMP/tree/site/src/content/docs/reference/cli" "$TMP/tree/site/src/extensions" "$TMP/tree/docs"
printf '%s\n' '```bash' 'abox nosuch --flag' 'abox export' 'sudo abox status' '```' '```bash' 'abox export' '```' > "$TMP/tree/site/src/content/docs/how-to/bad.md"
printf '%s\n' '```bash' 'abox generated --only' '```' > "$TMP/tree/site/src/content/docs/reference/cli/gen.md"
: > "$TMP/tree/site/src/extensions/x.md"; : > "$TMP/tree/docs/a.md"
files=$(doc_files "$TMP/tree" | tr '\n' ' ')
[[ "$files" == "docs/a.md site/src/content/docs/how-to/bad.md site/src/extensions/x.md " ]] || fail "doc_files walked the wrong files: '$files'"
site_bad=$(cd "$TMP/tree" && abox_commands site/src/content/docs/how-to/bad.md > "$TMP/site.refs" && check_commands "$TMP/commands" "$TMP/flags" "$TMP/site.refs")
grep -q 'nosuch' <<<"$site_bad" || fail "a site page naming abox nosuch --flag was not reported"
grep -q 'site/src/content/docs/how-to/bad.md:3' <<<"$(cd "$TMP/tree" && missing_sudo "$TMP/root-verbs" site/src/content/docs/how-to/bad.md)" \
  || fail "a site page running a root-only verb without sudo was not reported"
[[ "$(cd "$TMP/tree" && missing_sudo "$TMP/root-verbs" site/src/content/docs/how-to/bad.md | wc -l | tr -d " ")" == 1 ]] || fail "a laptop's block on a site page was reported as the box's own"
ok "a site page's unknown command and missing sudo are reported, a laptop's block is not; the generated reference is left out"

echo "== the check catches drift"
cat > "$TMP/bad.md" <<'EOF'
Run `sudo abox frobnicate` to do it, or:

```bash
sudo abox doctor --interrupt     # a flag that was never added
abox status && sudo abox standby --bogus-flag
```

Prose that says abox status is ignored, and so is /abox status as a mention.
The state is in `~abox/.local/state/abox/events-per-run.ndjson`.
EOF
abox_commands "$TMP/bad.md" > "$TMP/bad.refs"
[[ "$(wc -l < "$TMP/bad.refs" | tr -d ' ')" == 4 ]] || { cat "$TMP/bad.refs"; fail "the extractor found the wrong commands in the sample"; }
bad=$(check_commands "$TMP/commands" "$TMP/flags" "$TMP/bad.refs")
grep -q 'frobnicate' <<<"$bad" || fail "an unknown command was not reported"
grep -q -- '--interrupt' <<<"$bad" || fail "an unknown flag was not reported"
grep -q -- '--bogus-flag' <<<"$bad" || fail "an unknown flag on a later command was not reported"
[[ "$(grep -c 'is not a command' <<<"$bad")" == 1 ]] || fail "a real command was reported as unknown"
doc_paths "$TMP/bad.md" | grep -q 'events-per-run.ndjson' || fail "the path extractor missed a documented file"
ok "an unknown command, an unknown flag and an unknown file are all reported"

# an extension's declared word: its verbs and their flags come from its manifest, as an alias's word does
mkdir -p "$TMP/exts/acme"
cp cli/internal/extsetup/testdata/acme/extension.json "$TMP/exts/acme/extension.json"
cat > "$TMP/word.md" <<'EOF'
```bash
abox acme
abox acme ...
abox -b my-box acme token --token-file ~/acme.token
abox acme app --app-id 123 --key ./app.key
abox acme frobnicate
abox acme token --use
abox acme app --key-file x
abox -b my-box acme frobnicate
abox -b my-box acme token --use
abox -b my-box acme ...
```
EOF
abox_commands "$TMP/word.md" > "$TMP/word.refs"
word_bad=$(MANIFESTS="$TMP/exts" check_commands "$TMP/commands" "$TMP/flags" "$TMP/word.refs")
[[ "$(grep -c . <<<"$word_bad")" == 3 ]] && grep -q '`abox acme frobnicate` is not a verb of the extension word acme' <<<"$word_bad" &&
  grep -q '`abox acme token --use`: the verb declares no such flag' <<<"$word_bad" &&
  grep -q '`abox acme app --key-file`' <<<"$word_bad" || { echo "$word_bad"; fail "an extension word's verbs and flags were not read from its manifest"; }
# from a client (abox -b BOX WORD ...): the same verbs and flags, the client's registry naming none of them
word_client=$(MANIFESTS="$TMP/exts" check_client_lines "$TMP/word.refs" "$TMP/client-commands.tsv" "$TMP/flags")
[[ "$(grep -c . <<<"$word_client")" == 2 ]] && grep -q '`abox ... acme frobnicate` is not a verb of the extension word acme' <<<"$word_client" &&
  grep -q '`abox ... acme token --use`: the verb declares no such flag' <<<"$word_client" || { echo "$word_client"; fail "a client line's extension word was not read from its manifest"; }
ok "an extension's declared word: its verbs and flags are its manifest's"

cat > "$TMP/bad-client.md" <<'EOF'
```bash
abox -b prod frobnicate
abox self explode now
abox update --nonsense
abox -b prod web --detach
abox -b prod web --open - --detach
abox -b prod doctor --fix
abox -b prod doctor --no-such-flag-in-any-source
abox install admin@h --release 0.5.0 --name x
abox install admin@h --bogus
abox -b NAME VERB --anything
abox self ...
abox nonsense ...
```
EOF
abox_commands "$TMP/bad-client.md" > "$TMP/bad-client.refs"
[[ -n "$(echo 'README.md:1:abox repos ad' | to_default_box > "$TMP/short.refs"; check_client_lines "$TMP/short.refs" "$TMP/client-commands.tsv" "$TMP/flags")" ]] || fail "a laptop's command with a wrong second word was not reported"
bad_client=$(check_client_lines "$TMP/bad-client.refs" "$TMP/client-commands.tsv" "$TMP/flags")
[[ "$(wc -l <<<"$bad_client" | tr -d ' ')" == 5 ]] || { printf '%s\n' "$bad_client"; fail "the client check should report exactly five of the sample's lines"; }
for expected in frobnicate explode -- nonsense no-such-flag-in-any-source bogus; do
  [[ "$expected" == -- ]] && continue
  grep -qF -- "$expected" <<<"$bad_client" || fail "the client check missed $expected"
done
ok "an unknown client command, a missing subcommand and unknown flags are reported; real ones, placeholders and forwarded flags are not"

printf '%s\n' 'Run `abox web frobnicate` or `sudo abox web enable --json` or `abox web status`.' > "$TMP/webbad.md"
bad_web=$(abox_commands "$TMP/webbad.md" | unknown_web_verbs "$(printf 'status\nenable\n')")
[[ "$(wc -l <<<"$bad_web" | tr -d ' ')" == 1 && "$bad_web" == *frobnicate* ]] || fail "unknown_web_verbs did not report exactly the verb the CLI lacks: '$bad_web'"
cat > "$TMP/limits.md" <<'EOF'
| Key | Default | Meaning |
| `limits.trail_max_mb` | `1000` | a cap |
| `limits.trail_retention_days` | `30` | days |
EOF
[[ "$(doc_default "$TMP/limits.md" limits.trail_max_mb)" == "1000" ]] || fail "doc_default did not read the default cell of its row"
[[ -z "$(doc_default "$TMP/limits.md" limits.nothing)" ]] || fail "doc_default invented a default for a key with no row"
[[ "$(digits_or_word 5)" == "(5|five)" && "$(digits_or_word 42)" == "(42|42)" ]] || fail "digits_or_word is wrong"
mkdir -p "$TMP/stray/src" "$TMP/stray/test"
printf '%s\n' 'Abox runs agents.' 'Set the X-Abox-Page header.' 'The tree is $ABOX_TREE.' 'abox is lowercase.' > "$TMP/stray/doc.md"
printf '%s\n' 'export const title = "The Dashboard";' > "$TMP/stray/src/view.tsx"
printf '%s\n' 'const t = "dashboard"; // test data' > "$TMP/stray/test/view.ts"
words_bad=$(stray_words "$TMP/stray")
[[ "$(wc -l <<<"$words_bad" | tr -d ' ')" == 2 && "$words_bad" == *"doc.md:1:"* && "$words_bad" == *"view.tsx:1:"* ]] \
  || fail "stray_words did not report exactly the planted Abox and Dashboard: '$words_bad'"
ok "an unknown web verb, a wrong default, a planted Abox and a planted Dashboard are all reported; X-Abox-*, \$ABOX_TREE and test data are not"

mkdir -p "$TMP/ranked/src" "$TMP/ranked/test"
printf '%s\n' 'OpenCode is the default.' 'Add --harness claude-code to use Claude instead of OpenCode.' 'Claude can run beside it.' \
  'The fallback, `opencode` by default.' 'A role without one uses the default model.' 'Work beside the agents.' \
  'Claude runs. The default model is set.' 'Use Claude or OpenCode.' > "$TMP/ranked/doc.md"
printf '%s\n' '<StatusBadge>{harness} (default)</StatusBadge>' 'aria-label={`Make ${harnessName(h)} the default`}' \
  'label="Use for runs"' > "$TMP/ranked/src/view.tsx"
printf '%s\n' 'OpenCode is the default.' > "$TMP/ranked/test/view.ts"
printf '%s\n' 'OpenCode is the default.' > "$TMP/ranked/src/view.test.tsx"
printf '%s\n' 'You can run Claude' 'instead of OpenCode.' 'OpenCode also runs.' 'Ask Claude' '' 'instead of guessing.' \
  > "$TMP/ranked/wrapped.md"
mkdir -p "$TMP/ranked/testdata/golden"
printf '%s\n' 'Extensions' 'opencode (OpenCode) is added by default, with this consent:' > "$TMP/ranked/testdata/golden/install.txt"
ranked=$(ranked_harnesses "$TMP/ranked" "$TMP/ranked/testdata/golden" | sed "s|$TMP/ranked/||" | cut -d: -f1,2 | tr '\n' ' ')
[[ "$ranked" == "doc.md:1 doc.md:2 doc.md:3 doc.md:4 src/view.tsx:1 src/view.tsx:2 testdata/golden/install.txt:2 wrapped.md:1 wrapped.md:3 " ]] \
  || fail "ranked_harnesses did not report exactly the nine planted rankings: '$ranked'"
ok "a planted default, instead of, beside, by default, (default), an interpolated default, also, a sentence wrapped after the name and a named golden are reported; a model's default, the agents, another sentence, a blank line between and test data are not"

mkdir -p "$TMP/first/test" "$TMP/first/contracts"
printf '%s\n' 'Use OpenCode or Claude.' 'It runs the harness (the OpenCode server or Claude).' '`abox opencode` and `abox claude` open it.' \
  'Only these (`opencode`, `claude-code`).' 'The harness: OpenCode, Claude or both.' "OpenCode's or Claude's sessions." \
  'Use Claude or OpenCode.' 'OpenCode reads its file; Claude reads its settings.' > "$TMP/first/doc.md"
printf '%s\n' 'Use OpenCode or Claude.' > "$TMP/first/test/doc.md"
printf '%s\n' 'Use OpenCode or Claude.' > "$TMP/first/contracts/README.md"
first=$(opencode_first "$TMP/first" | sed "s|$TMP/first/||" | cut -d: -f1,2 | tr '\n' ' ')
[[ "$first" == "doc.md:1 doc.md:2 doc.md:3 doc.md:4 doc.md:5 doc.md:6 " ]] \
  || fail "opencode_first did not report exactly the six planted lists: '$first'"
ok "a planted list with OpenCode first is reported by name, server, alias, id, comma and possessive; Claude first, another clause, test data and a contract are not"

printf '%s\n' '  "auth.status": { write: false },' '  "ext.status": { write: false },' > "$TMP/ops.ts"
# the third block's page asks its own op (hello.hello, its id's): not the helper's, and not reported
printf '%s\n' '```json' '"web": { "ops": ["ext.status", "nope.op"] }' '```' '```json' '"web": {' '  "ops": [' '    "auth.status",' '    "gone.op"' '  ]' '}' '```' \
  '```json' '{ "id": "hello",' '  "web": { "ops": ["hello.hello", "other.op"] } }' '```' > "$TMP/pages.md"
bad_ops=$(page_ops_missing "$TMP/ops.ts" "$TMP/pages.md")
[[ "$bad_ops" == "$TMP/pages.md: nope.op"$'\n'"$TMP/pages.md: gone.op"$'\n'"$TMP/pages.md: other.op" ]] || fail "page_ops_missing did not report exactly the three unknown operations: '$bad_ops'"
ok "an unknown operation in a page's web.ops, on one line or many, is reported"

printf '%s\n' '> **Status: early alpha (1.2.3).** x' '**Works today (1.2.3):** y' 'abox install b --release 1.2.3' > "$TMP/readme-ok.md"
[[ -z "$(readme_versions "$TMP/readme-ok.md" 1.2.3)" ]] || fail "readme_versions reported a README that names its release"
printf '%s\n' '> **Status: early alpha (1.2.2).** x' '**Works today (1.2):** y' 'abox install b --release 1.2.2' > "$TMP/readme-bad.md"
[[ "$(readme_versions "$TMP/readme-bad.md" 1.2.3 | wc -l | tr -d ' ')" == 3 ]] || fail "readme_versions missed a stale banner, Works today or --release"
ok "a stale banner, Works today and --release are all reported"

cat > "$TMP/notes.md" <<'EOF'
The web UI's Logs page (0.8.6) lists them.
| Extension tools (layer A, 0.6.1) | `/opt/abox/tools/` |
From 0.10.15 the core's units run as agents.
runner/src/publictext.ts  0.10.17: the core's text
metering them is not part of 0.3.
> **Status: early alpha (0.12.3).** abox
abox install admin@my-box.example --release 0.12.3 ; abox update --version 0.7.5
**Only from 0.11.8.** A box updates from 0.11.8 and from nothing older.
The plugin is `@vectorize-io/hindsight-coding-agents@0.8.8`; `"mark": "agents-account-0.5.12"`, `"from": "0.11.8"`
`ok my-tool 0.1.0`, `0.0.0.0`, $0.42, a 0.600 file
EOF
notes=$(version_notes "$TMP/notes.md")
[[ "$(wc -l <<<"$notes" | tr -d ' ')" == 5 && "$notes" == *":1:"* && "$notes" == *":5:"* ]] \
  || fail "version_notes did not report exactly the sample's five notes: '$notes'"
ok "a parenthesised version, a From/since narration and a version label are reported; the banner, commands, the floor and recorded values are not"

printf 'config sync\nexport\nmodel\n=model show\n' > "$TMP/root-sample"
cat > "$TMP/sudo-bad.md" <<'EOF'
```bash
abox config sync            # missing sudo
sudo abox config sync
abox -b prod config sync    # the client's
abox status
abox export --dir /tmp/x
abox model show              # another verb than the root-only model
abox model
```
Inline `abox config sync` is prose.
EOF
sudo_bad=$(missing_sudo "$TMP/root-sample" "$TMP/sudo-bad.md")
[[ "$(wc -l <<<"$sudo_bad" | tr -d ' ')" == 3 && "$sudo_bad" == *":2: abox config sync"* && "$sudo_bad" == *":6: abox export"* && "$sudo_bad" == *":8: abox model"* ]] \
  || fail "missing_sudo did not report exactly the three lines without sudo: '$sudo_bad'"
ok "an on-box root-only verb without sudo is reported; sudo, the client's -b and other verbs are not"

# A transient unit's id is followed by "_": abox-hook-ID_HOOK-PID-N. A "-" after the id would also match a
# longer id's units (my against my-tool), so no doc teaches it.
hookunit=$(git ls-files -z docs site/src README.md | xargs -0 grep -nIE 'abox-(hook|op|exports|check)-(<id>|ID|my-tool|<ID>)-' -- 2>/dev/null || true)
[[ -z "$hookunit" ]] || fail "a doc names an extension's transient units with '-' after the id (it is '_'):
$hookunit"
ok "the docs name an extension's transient units with '_' after the id"


# The site's hand-written pages against the code: every `abox VERB [SUBVERB]` is a command (or an alias word's
# verb), every config key path is in the schema (configtype.go's and limits.go's config tags, the first-party manifests' options), and
# every top-level verb is named by a page. tests/site-drift.allow holds the deliberate exceptions, as "FILE: MESSAGE"
# (one that does not occur fails too).
echo "== the site's pages name only commands and config keys the code has, and every top-level verb"
site_list() { cat "$@" 2>/dev/null | grep -v '^#' | grep -v '^$' | sort -u || true; }
site_drift=$(node tests/lib/site-drift.mjs "$REPO" "$TMP/commands-all.json" "$TMP/commands.json") || fail "tests/lib/site-drift.mjs failed"
site_found=$(sed -E 's/^([^:]+):[0-9]+: /\1: /' <<<"$site_drift" | grep -v '^$' | sort -u || true)
site_new=$(comm -23 <(printf '%s\n' "$site_found" | grep -v '^$' || true) <(site_list tests/site-drift.allow))
[[ -z "$site_new" ]] || { printf '%s\n' "$site_drift" >&2
  fail "the site drifts from the code (fix the page; a deliberate case goes in tests/site-drift.allow):
$site_new"; }
site_stale=$(comm -23 <(site_list tests/site-drift.allow) <(printf '%s\n' "$site_found"))
[[ -z "$site_stale" ]] || fail "tests/site-drift.allow lists drift that does not occur: remove these lines:
$site_stale"
ok "the site's pages name only real commands and config keys, and every top-level verb"

# the check catches drift: a page with a wrong subverb, alias verb, top-level word and keys (in a span and a JSON block)
fake=$TMP/site-fake
mkdir -p "$fake/site/src/content/docs/reference" "$fake/site/src/extensions" "$fake/cli/internal/box"
cp cli/internal/box/configtype.go cli/internal/box/limits.go cli/internal/box/config.go cli/internal/box/configpeople.go cli/internal/box/configbindings.go "$fake/cli/internal/box/"
cp -R extensions "$fake/"
cat > "$fake/site/src/content/docs/p.md" <<'PAGE'
Run `abox ext ad foo`, `abox -b B model sett`, `abox claude logn`, `abox nope`, `abox ext add docker`, `abox claude login`.
Keys `limits.max_fix_loop`, `extensions.opencode.models.smal`, `repos[].slugg`, `extensions.claude-code.models.small`, `providers.ID.settings.baseURL`.
```json
"backup": { "scheduld": false },
"limits": { "max_fix_loops": 2 }
```
PAGE
fake_all=$(node tests/lib/site-drift.mjs "$fake" "$TMP/commands-all.json" "$TMP/commands.json")
fake_out=$(grep -v '^site:0:' <<<"$fake_all" || true)
for want in '`abox ext ad`' '`abox model sett`' 'alias claude has no verb logn' '`abox nope`' 'no key limits.max_fix_loop' \
  'no key extensions.opencode.models.smal' 'no key repos.slugg' 'key backup.scheduld'; do
  grep -qF -- "$want" <<<"$fake_out" || fail "site-drift.mjs did not report $want: '$fake_out'"
done
[[ "$(wc -l <<<"$fake_out" | tr -d ' ')" == 8 ]] || fail "site-drift.mjs reported other than the 8 planted problems: '$fake_out'"
grep -qF 'no hand-written page names `abox doctor`' <<<"$fake_all" || fail "site-drift.mjs did not report a top-level verb no page names"
ok "the site check reports a wrong subverb, alias verb, command and config key, and a top-level verb no page names"

echo "docs contract passed"
