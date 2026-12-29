# shellcheck shell=bash
# The golden replays' shared part, sourced by scripts/golden/replay.sh: a replay runs its group's recorder
# (GROUP-verbs.sh) into OUT and compares each case with its recording under GOLDEN, through the group's
# `normalize_GROUP FILE` and the standing normalization below.
#
#   bash scripts/golden/replay.sh GROUP                      # compare
#   ABOX_GOLDEN_UPDATE=1 bash scripts/golden/replay.sh GROUP # record every case again

# GROUP: its folder under cli/testdata/golden/, its case folders, and the cases that others are recorded as changes of
REPLAY_TABLE='
secrets | box-secrets | auth auth2 provider provider2 model model2 argv |
apply   | box-apply   | apply apply2                                    | apply/snap-unchanged
diag    | diag        | doctor doctor-json fix status run               | doctor/healthy doctor-json/healthy
life    | life        | install uninstall purge export                  | uninstall/help uninstall/yes
upgrade | upgrade     | upgrade                                         | upgrade/help upgrade/real
install | install     | install                                         | install/help install/fresh install/repair
harness | harness     | opencode claude-code                            | opencode/upgrade opencode/doctor
'

# replay_names: the groups, in the table's order
replay_names() { awk 'NF { print $1 }' <<<"$REPLAY_TABLE"; }

# replay_group GROUP: sets GOLDEN, REPLAY_CASES (its case folders) and REPLAY_BASES from the table; 1 for an unknown GROUP
replay_group() {
  local folder cases bases
  IFS='|' read -r _ folder cases bases < <(awk -v g="$1" '$1 == g' <<<"$REPLAY_TABLE") || return 1
  GOLDEN="$REPO/cli/testdata/golden/${folder// /}"
  # shellcheck disable=SC2034 # read by replay.sh
  read -ra REPLAY_CASES <<<"$cases"
  REPLAY_BASES=$bases
}

# Each group's own normalization of a recorded case (the standing one follows it).
normalize_secrets() {
  sed -E \
    -e 's/\.rotate\.[A-Za-z0-9]{6,}/.rotate.<SUFFIX>/g' \
    -e 's/done in [0-9]+s/done in <N>s/g' \
    -e 's/\.bak\.[0-9]{8}T[0-9]{6}Z/.bak.<STAMP>/g' "$1"
}

normalize_apply() {
  sed -E -e 's/^    --- .*/    --- <FROM>/' -e 's/^    \+\+\+ .*/    +++ <TO>/' "$1"
}

normalize_diag() { cat "$1"; }

normalize_harness() { cat "$1"; }

normalize_life() {
  sed -E -e 's#(<REPO>/bin/\.\./lib|<ROOT>/opt/abox/legacy/bin/\.\./\.\./lib)/#<LIB>/#' "$1"
}

# the order of a run of `systemctl stop` is concurrent
normalize_upgrade() {
  sed -E \
    -e '/^home\/[^ ]+\/\.config\/go\/telemetry\/local\/[^ ]+\.count f [0-7]+$/d' \
    -e 's#(<REPO>|<WORK>/release-[a-z0-9]+|<ROOT>/opt/abox)(/bin/\.\.)?(/\.\.)?/lib/([a-z0-9-]+\.sh)#<LIB>/\4#g' \
    -e 's/_linux_(amd64|arm64)/_linux_<ARCH>/g' \
    -e 's#linux/(amd64|arm64)#linux/<ARCH>#g' \
    -e 's/(architecture — )(x86_64|aarch64)$/\1<UNAME>/' "$1" |
    perl -0pe 's/\n?\nabox: step "[^"\n]*" failed \(exit \d+\)\n {7}[^\n]*\n {7}command: [^\n]*\n/\n/g' |
    perl -0pe 's/((?:^systemctl stop [^\n]*\n)+)/join("", sort split(m{(?<=\n)}, $1))/gme'
}

normalize_install() {
  sed -E \
    -e 's#(<REPO>|<ROOT>/opt/abox)(/bin/\.\.)?(/\.\.)?/lib/([a-z0-9-]+\.sh)#<LIB>/\4#g' \
    -e 's/_linux_(amd64|arm64)/_linux_<ARCH>/g' \
    -e 's#linux/(amd64|arm64)#linux/<ARCH>#g' \
    -e 's/(architecture — )(x86_64|aarch64)$/\1<UNAME>/' "$1" |
    perl -0pe 's/\n?\nabox: step "[^"\n]*" failed \(exit \d+\)\n {7}[^\n]*\n {7}command: [^\n]*\n/\n/g'
}

# every replay's GitHub is a closed loopback port: a recorder never reaches the real one (nor sends it a token)
export ABOX_GITHUB_API=http://127.0.0.1:9

GOLDEN_VERSION=$(tr -d '[:space:]' < "$REPO/VERSION")

# placeholders: <VERSION> (a sentence's period may follow it), <ARCH>, <PID>; a unit's inputs (credentials are sealed
# again in every world); <DIGEST> (a comment under extensions/ moves it; TestFirstPartyDigests pins it instead); <SHA256> of an apt source's key
# (a scanner takes it for a secret; the manifest holds it)
golden_standing() {
  # shellcheck disable=SC2016 # perl's variables
  perl -0pe '
    BEGIN { $v = quotemeta(shift @ARGV) }
    s/(?<![0-9A-Za-z.-])$v(?![0-9A-Za-z-]|\.[0-9A-Za-z])/<VERSION>/g;
    s/\bABOX_ARCH=(?:amd64|arm64)\b/ABOX_ARCH=<ARCH>/g;
    s/\b(abox-hook-[a-z0-9-]+_[a-z]+-|abox-exports-[a-z0-9-]+_)[0-9]+-([0-9]+)\b/$1<PID>-$2/g;
    s/\b(abox-check-[a-z0-9-]+_[0-9]+-)[0-9]+\b/$1<PID>/g;
    s/"((?:from_)?digest)": "sha256:[0-9a-f]{64}"/"$1": "<DIGEST>"/g;
    s/"key_sha256": "[0-9a-f]{64}"/"key_sha256": "<SHA256>"/g;
    s{^(\s*"inputs": \{\n)((?:\s*"[^"\n]+": "sha256:[0-9a-f]{64}",?\n)+)}{ my ($h, $b) = ($1, $2); $b =~ s/"sha256:[0-9a-f]{64}"/"<INPUTS>"/g; "$h$b" }mge;
  ' "$GOLDEN_VERSION"
}

golden_text() {
  normalize "$1" | golden_standing
}

# golden_reached_github: recordings holding an answer from the real GitHub (must be none); install/gh-rejected's
# 401 is its own loopback fake's
golden_reached_github() {
  (cd "$GOLDEN" && { grep -rlE 'api\.github\.com' "$@"; grep -rlE 'HTTP 401' "$@" | grep -vE '(^|/)gh-rejected\.txt$'; } 2>/dev/null | LC_ALL=C sort -u) || true
}

# replay_cases GROUP FOLDER...: normalizes OUT's cases, then compares them with their recordings, or records them. A
# recording holds what its own case changes (cli/internal/golden, cli/cmd/abox-golden).
replay_cases() {
  local name=$1 rel whole
  local -a how=()
  shift
  if [[ -n "$(golden_reached_github "$@")" ]]; then
    echo "$name-replay: these recordings reached GitHub: $(golden_reached_github "$@" | tr '\n' ' ')" >&2
    [[ "${ABOX_GOLDEN_UPDATE:-}" == 1 ]] || return 1
  fi
  [[ "${ABOX_GOLDEN_UPDATE:-}" != 1 ]] || how=(-record -bases "$REPLAY_BASES")
  whole=$(mktemp -d "/tmp/abox-$name-whole.XXXXXX")
  while IFS= read -r rel; do
    mkdir -p "$whole/${rel%/*}"
    golden_text "$OUT/$rel" > "$whole/$rel"
  done < <(cd "$OUT" && find "$@" -name '*.txt')
  local rc=0
  (cd "$REPO/cli" && go run ./cmd/abox-golden ${how[@]+"${how[@]}"} "$GOLDEN" "$whole" "$@") || rc=1
  rm -rf "$whole"
  if [[ "${ABOX_GOLDEN_UPDATE:-}" == 1 && -n "$(golden_reached_github "$@")" ]]; then
    echo "$name-replay: the new recordings reached GitHub" >&2
    rc=1
  fi
  return "$rc"
}
