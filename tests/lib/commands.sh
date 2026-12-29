# shellcheck shell=bash
# tests/lib/commands.sh: sourced (bash) by tests/docs.test.sh and tests/website.test.sh, with REPO and TMP set and
# tests/lib/assert.sh sourced: the checks that every `abox ...` line a text names is a command, verb or flag of the CLI.
# build_client_registry writes TMP/commands.json, commands-all.json and client-commands.tsv (the client's registry);
# commands_of TMP/commands; abox_commands FILE... the FILE:N:CMD lines; check_commands and check_client_lines judge
# them.

commands_of() {
  jq -r '.commands[].command | split(" ")[0]' "$TMP/commands.json" | awk '!seen[$0]++'
}

abox_commands() {
  awk '
    function emit(file, n, seg,    parts, m, i, cmd) {
      m = split(seg, parts, /&&|;|\|/)
      for (i = 1; i <= m; i++) {
        cmd = parts[i]
        sub(/#.*/, "", cmd)
        gsub(/^[ \t]+|[ \t]+$/, "", cmd)
        sub(/^\$ /, "", cmd)
        sub(/^sudo -u [A-Za-z_][A-Za-z0-9_-]* /, "sudo ", cmd)   # `sudo -u abox X` runs X as the user abox
        sub(/^sudo( -[A-Za-z]+)* /, "", cmd)
        while (cmd ~ /^[A-Z_]+=[^ ]* /) sub(/^[A-Z_]+=[^ ]* /, "", cmd)
        if (cmd ~ /^abox( |$)/) print file ":" n ":" cmd
      }
    }
    FNR == 1 { fenced = 0 }
    /^[ \t]*```/ { fenced = !fenced; next }
    fenced { emit(FILENAME, FNR, $0); next }
    {
      line = $0
      while (match(line, /`[^`]+`/)) {
        emit(FILENAME, FNR, substr(line, RSTART + 1, RLENGTH - 2))
        line = substr(line, RSTART + RLENGTH)
      }
    }
  ' "$@"
}

# The flags the CLI's sources mention, one per line: a documented flag exists when it is part of one of them.
flag_index() { grep -rhoaE -- '--[a-z][a-z-]*' "$REPO/bin" "$REPO/lib" "$REPO/cli/internal/cmds" | sort -u; }

# The awk functions both checks share: split FILE:N:CMD, a token's flag (cut at "=" or a non [a-z-]), its lookup.
REFS_AWK='
  function parse(line,    c1, rest) {
    c1 = index(line, ":"); rest = substr(line, c1 + 1)
    where = substr(line, 1, c1) substr(rest, 1, index(rest, ":") - 1)
    cmd = substr(rest, index(rest, ":") + 1)
  }
  function flag_of(tok) {
    sub(/=.*/, "", tok)
    if (match(tok, /[^a-z-]/)) tok = substr(tok, 1, RSTART - 1)
    return tok
  }
  function mentioned(f,    i) {
    if (!loaded) { while ((getline v < flagsfile) > 0) toks[++nt] = v; loaded = 1 }
    if (f in seen) return seen[f]
    for (i = 1; i <= nt; i++) if (index(toks[i], f)) return seen[f] = 1
    return seen[f] = 0
  }
  function no_source(f) { return "no source under bin/, lib/ or cli/internal/cmds/ mentions " f }
'

# word_index DIR: each manifest's declared word under DIR/*/extension.json (its commands) on a line, then a line a
# verb: WORD VERB and the verb's flags (a file's flag, else an op arg's name with - for _; a fixed arg has none).
word_index() {
  jq -r 'select(.commands) | .commands.word as $w | .ops as $o | $w,
    ((.commands.verbs // {}) | to_entries[] | .key as $v | .value as $d
      | (((($o // {})[$d.op // ""].args // {}) | keys) - (($d.args // {}) | keys)) as $ks
      | ([$ks[] | . as $k | (($d.files // {})[$k] // ($k | gsub("_"; "-")))] | join(" ")) as $fl
      | "\($w) \($v) \($fl)")' "$1"/*/extension.json 2>/dev/null
}

# check_commands KNOWN FLAGS REFS: the box's commands and their flags (the client's lines are check_client_lines').
# MANIFESTS (default: the repo's extensions/) holds the manifests whose aliases and words the box resolves.
check_commands() {
  # a harness's alias word (its manifest's provides["agent-harness@1"].alias) is the box's to resolve
  local aliases dir="${MANIFESTS:-$REPO/extensions}"
  aliases=$(grep -ho '"alias": "[a-z0-9-]*"' "$dir"/*/extension.json 2>/dev/null | cut -d'"' -f4 | tr '\n' ' ')
  # an extension's declared word too: its verbs and their flags are the manifest's (abox WORD VERB --flag)
  word_index "$dir" > "$TMP/words"
  awk -v knownfile="$1" -v flagsfile="$2" -v aliases="$aliases" -v wordsfile="$TMP/words" "$REFS_AWK"'
    BEGIN {
      na = split(aliases, al, " "); for (i = 1; i <= na; i++) alias[al[i]] = 1
      while ((getline v < wordsfile) > 0) {
        nw = split(v, ww, " "); word[ww[1]] = 1
        if (nw > 1) verb[ww[1] " " ww[2]] = 1
        for (j = 3; j <= nw; j++) wflag[ww[1] " " ww[2] " --" ww[j]] = 1
      }
      while ((getline v < knownfile) > 0) { known[v] = 1; list = list v " " }
      split("add list show remove default update self disconnect commands", c, " ")   # the client'"'"'s own: check_client_lines judges them
      for (i in c) client[c[i]] = 1
    }
    {
      parse($0)
      n = split(cmd, w, " ")
      sub_ = w[2]
      if (sub_ == "" || sub_ ~ /^[-<[$]/ || sub_ == "...") next
      if (sub_ ~ /^[0-9]+\.[0-9]+/) next   # a version: an output line (abox 1.2.3 on this Mac), no command
      if (sub_ == "=") next   # status'"'"'s Models row (abox      = default): an output line, no command
      if (sub_ ~ /^[A-Z][A-Z_]*$/) next   # a placeholder (abox WORD: an extension'"'"'s declared word, its manifest'"'"'s commands)
      if (sub_ in client) next
      if (sub_ in alias) next
      if (sub_ in word) {
        v = w[3]
        if (v == "" || v ~ /^-/ || v ~ /^[A-Z][A-Z_]*$/) next   # the word alone runs its default read
        if (v == "...") next   # `abox WORD ...`: the word, the rest left out (as `abox ...` and `abox self ...`)
        if (!((sub_ " " v) in verb)) { print where ": `abox " sub_ " " v "` is not a verb of the extension word " sub_; next }
        for (i = 4; i <= n; i++) {
          if (w[i] !~ /^--[a-z]/) continue
          f = flag_of(w[i])
          if (f != "--help" && !((sub_ " " v " " f) in wflag)) print where ": `abox " sub_ " " v " " f "`: the verb declares no such flag"
        }
        next
      }
      if (sub_ == "install" && n >= 3 && w[3] !~ /^-/) next   # `abox install DESTINATION ...` is the client'"'"'s; the box'"'"'s takes flags only
      if (!(sub_ in known) && sub_ != "help" && sub_ != "version") {
        print where ": `abox " sub_ "` is not a command (abox --help lists: " list ")"
        next
      }
      for (i = 3; i <= n; i++) {
        if (w[i] !~ /^--[a-z]/) continue
        f = flag_of(w[i])
        if (!mentioned(f)) print where ": `abox " sub_ " " f "`: " no_source(f)
      }
    }
  ' "$3"
}

build_client_registry() {
  local bin version os arch
  if [[ "${ABOX_TEST_DIST_PREBUILT:-0}" == 1 ]]; then
    version=$(tr -d '[:space:]' < "$REPO/VERSION")
    { read -r os; read -r arch; } < <(go env GOOS GOARCH)
    bin="$REPO/dist/abox_${version}_${os}_${arch}"
    [[ -x "$bin" ]] || fail "no $bin (ABOX_TEST_DIST_PREBUILT=1: the caller builds dist/)"
  else
    bash "$REPO/scripts/build.sh" --host --out "$TMP/client-bin" >"$TMP/client-build.log" 2>&1 \
      || { cat "$TMP/client-build.log" >&2; fail "could not build the client to read its commands"; }
    for bin in "$TMP"/client-bin/abox_*; do break; done
  fi
  "$bin" commands --json > "$TMP/commands.json" || fail "$bin commands --json failed"
  "$bin" commands --json --all > "$TMP/commands-all.json" || fail "$bin commands --json --all failed"
  jq -r '.commands[] | [.command, .remote, (.flags | map(.name) | join(","))] | @tsv' "$TMP/commands.json" > "$TMP/client-commands.tsv"
  [[ "$(wc -l < "$TMP/client-commands.tsv" | tr -d ' ')" -ge 30 ]] || fail "could not read the client's commands from abox commands --json"
}

# to_default_box: the FILE:N:CMD lines of a laptop's text, whose commands name no box (brand/voice.md: they go to the default one), as
# lines that name one, for check_client_lines to judge. Left out: the client's own words, and a word alone (check_commands has it).
to_default_box() {
  sed -E 's/^([^:]+:[0-9]+:)abox ([a-z])/\1abox -b BOX \2/' \
    | awk '!/:abox -b BOX (add|list|show|remove|default|update|self|disconnect|commands|install|version|help|purge|lock|remember)( |$)/ && !/:abox -b BOX [a-z-]+$/'
}

# check_client_lines REFS REGISTRY FLAGS: the client's commands (`abox -b BOX ...` and its own verbs) and their flags.
check_client_lines() {
  # an extension's declared word reaches the box from a client (abox -b BOX WORD VERB --flag): its manifest's
  word_index "${MANIFESTS:-$REPO/extensions}" > "$TMP/client-words"
  # a harness's alias (abox -b BOX claude status) goes to the box as it is (the client's aliasForm): the box resolves it
  local aliases
  aliases=$(grep -ho '"alias": "[a-z0-9-]*"' "${MANIFESTS:-$REPO/extensions}"/*/extension.json 2>/dev/null | cut -d'"' -f4 | tr '\n' ' ')
  awk -v regfile="$2" -v flagsfile="$3" -v wordsfile="$TMP/client-words" -v aliases="$aliases" "$REFS_AWK"'
    function join(a, from, to,    s, i) { s = a[from]; for (i = from + 1; i <= to; i++) s = s " " a[i]; return s }
    BEGIN {
      na = split(aliases, al, " "); for (i = 1; i <= na; i++) alias[al[i]] = 1
      while ((getline v < wordsfile) > 0) {
        nv = split(v, ww, " "); word[ww[1]] = 1
        if (nv > 1) verb[ww[1] " " ww[2]] = 1
        for (j = 3; j <= nv; j++) wflag[ww[1] " " ww[2] " --" ww[j]] = 1
      }
      while ((getline v < regfile) > 0) {
        split(v, r, "\t")
        if (!(r[1] in remote)) { remote[r[1]] = r[2]; flags[r[1]] = r[3] }
      }
      split("add list show remove default update self disconnect commands", c, " ")
      for (i in c) client[c[i]] = 1
    }
    {
      parse($0)
      nw = split(cmd, w, " ")
      drop = 1                                    # "abox"
      if (w[2] == "-b" || w[2] == "--box") drop = 3
      else if (w[2] ~ /^--box=/) drop = 2
      else if (w[2] in client) ;
      else if (w[2] == "install") { if (w[3] == "" || w[3] ~ /^-/) next }   # a destination first: the client'"'"'s; flags only: the box'"'"'s
      else next
      m = 0
      delete a
      for (i = drop + 1; i <= nw; i++) a[++m] = w[i]
      if (a[1] !~ /^[a-z][a-z-]*$/) next          # a placeholder (VERB), a flag, nothing
      if (a[1] in alias) next                     # a harness alias: the box resolves it, as in check_commands
      if (a[1] in word) {                         # an extension word: its verbs and their flags come from its manifest
        v = a[2]
        if (v == "" || v ~ /^-/ || v == "..." || v ~ /^[A-Z][A-Z_]*$/) next
        if (!((a[1] " " v) in verb)) { print where ": `abox ... " a[1] " " v "` is not a verb of the extension word " a[1]; next }
        for (i = 3; i <= m; i++) {
          if (a[i] !~ /^--[a-z]/) continue
          f = flag_of(a[i])
          if (f != "--help" && !((a[1] " " v " " f) in wflag)) print where ": `abox ... " a[1] " " v " " f "`: the verb declares no such flag"
        }
        next
      }
      entry = ""; n = 0
      for (k = 1; k <= 3; k++) {
        p = join(a, 1, k < m ? k : m)
        if (p in remote) { entry = p; n = k }
      }
      if (entry == "" && index(" " join(a, 1, m) " ", " ... ")) {   # `abox self ...`: the group, with the rest left out
        p = join(a, 1, m)
        p = substr(p, 1, index(p, " ...") - 1)
        for (e in remote) if (index(e, p " ") == 1) next
      }
      if (entry == "") {
        print where ": `abox " substr(cmd, 6) "` is not a command of the client (abox commands lists them)"
        next
      }
      for (i = n + 1; i <= m; i++) {
        if (a[i] !~ /^--[a-z]/) continue
        f = flag_of(a[i])
        if (remote[entry] == "passthrough" || remote[entry] == "interactive") {
          if (!mentioned(f)) print where ": `abox ... " entry " " f "`: " no_source(f)
        } else if (substr(f, 3) != "help" && !index("," flags[entry] ",", "," substr(f, 3) ",")) {
          print where ": `abox ... " entry " " f "`: the client'"'"'s " entry " has no " f
        }
      }
    }
  ' "$1"
}
