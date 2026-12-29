package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// fakeSudo models the sudoers behaviour the scripts depend on (checked against real sudo 1.9.16 and 1.9.9):
// FAKE_RULES holds `NOPASSWD PATTERN` or `PASSWD PATTERN` lines (ALL or a shell pattern, `*` crosses spaces), the last
// match wins. `-v` needs no password when every rule is NOPASSWD, `-l` when any is. A password records FAKE_STAMP,
// which `-k` ignores; `-n` never reads stdin. `-ll CMD` prints the long entry, or with FAKE_LISTING=rs the resolved
// command only; `-ll` alone prints every rule, sudo-rs's form.
const fakeSudo = `#!/bin/sh
n= k= S= v= ll=
while [ $# -gt 0 ]; do
  case "$1" in
    -n) n=1 ;; -k) k=1 ;; -S) S=1 ;; -v) v=1 ;; -ll) ll=1 ;; -p) shift ;;
    --) shift; break ;;
    *) break ;;
  esac
  shift
done
cmd="$*"
match() {
  tag=
  while read -r t pat; do
    [ -n "$t" ] || continue
    if [ "$pat" = ALL ]; then tag=$t; else case "$cmd" in $pat) tag=$t ;; esac; fi
  done <<EOF
$FAKE_RULES
EOF
  echo "$tag"
}
auth() {
  [ -z "$k" ] && [ -e "$FAKE_STAMP" ] && return 0
  [ -n "$n" ] && { echo "sudo: a password is required" >&2; exit 1; }
  [ -n "$S" ] || exit 99 # it would ask on a terminal
  IFS= read -r pw
  [ "$pw" = hunter2 ] || { echo "Sorry, try again." >&2; exit 1; }
  touch "$FAKE_STAMP"
}
if [ -n "$v" ]; then
  printf '%s\n' "$FAKE_RULES" | grep -q '^PASSWD' && auth
  exit 0
fi
if [ -n "$ll" ]; then
  printf '%s\n' "$FAKE_RULES" | grep -q '^NOPASSWD' || auth
  if [ -z "$cmd" ]; then
    echo "User u may run the following commands on box:"
    while read -r t pat; do
      [ -n "$t" ] || continue
      c=ALL; [ "$pat" = ALL ] || { c=$(command -v "${pat%% *}"); case "$pat" in *" "*) c="$c ${pat#* }" ;; esac; }
      o=authenticate; [ "$t" = NOPASSWD ] && o=!authenticate
      printf '\nSudoers entry:\n    RunAsUsers: root\n    Options: %s\n    Commands:\n\t%s\n' "$o" "$c"
    done <<EOF
$FAKE_RULES
EOF
    exit 0
  fi
  tag=$(match)
  [ -n "$tag" ] || { echo "Sorry, user is not allowed to execute '$cmd'" >&2; exit 1; }
  if [ "$FAKE_LISTING" = rs ]; then p=$(command -v "$1"); shift; echo "$p${1+ $*}"; exit 0; fi
  echo "Sudoers entry: /etc/sudoers.d/t"
  [ "$tag" = NOPASSWD ] && echo "    Options: !authenticate"
  printf '    Commands:\n\t%s\n' "$cmd"
  exit 0
fi
tag=$(match)
[ -n "$tag" ] || { echo "Sorry, user is not allowed to execute '$cmd'" >&2; exit 1; }
[ "$tag" = NOPASSWD ] || auth
exec "$@"
`

type sudoBox struct {
	t   *testing.T
	dir string
	env []string
}

// newSudoBox: a PATH with the fake sudo and an abox that prints its words and its whole stdin.
func newSudoBox(t *testing.T, rules, listing string) *sudoBox {
	dir := t.TempDir()
	b := &sudoBox{t: t, dir: dir, env: []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "FAKE_RULES=" + rules, "FAKE_STAMP=" + filepath.Join(dir, "stamp")}}
	b.env = append(b.env, "FAKE_LISTING="+listing)
	b.write("sudo", fakeSudo)
	b.write("abox", "#!/bin/sh\nprintf 'ran[%s] stdin[%s]' \"$*\" \"$(cat)\"\n")
	return b
}

func (b *sudoBox) write(name, body string) {
	if err := os.WriteFile(filepath.Join(b.dir, name), []byte(body), 0o755); err != nil {
		b.t.Fatal(err)
	}
}

func (b *sudoBox) run(script, stdin string, words ...string) sys.Result {
	command := remoteCommand(append([]string{"sh", "-c", script, "sh"}, words...)...)
	res, err := sys.OSRunner{}.Run(context.Background(), sys.Cmd{Name: "sh", Args: []string{"-c", command}, Env: b.env, Stdin: strings.NewReader(stdin)})
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

// flow is the client's: the probe; sudo -n with the data alone, or the password line then the data.
func (b *sudoBox) flow(s sudoScripts, words ...string) (asked bool, res sys.Result) {
	_ = os.Remove(filepath.Join(b.dir, "stamp"))
	probe := b.run(s.probe, "", words...)
	switch code := probe.ExitCode; code {
	case 0:
		return false, b.run(s.root, "DATA", words...)
	case exitAskListing:
		if sudoListAllowsWithoutPassword(string(probe.Stdout)) {
			return false, b.run(s.run, "DATA", words...)
		}
		return true, b.run(s.withPw, "hunter2\nDATA", words...)
	case exitNeedsPassword:
		return true, b.run(s.withPw, "hunter2\nDATA", words...)
	default:
		b.t.Fatalf("%v: the probe answered %d", words, code)
	}
	return
}

// Under every sudoers shape and listing, the command reads exactly the data, never the password line; the client asks
// for the password when sudo needs it and only then.
func TestEverySudoersShapeAsksOnlyWhenNeededAndTheCommandReadsOnlyItsData(t *testing.T) {
	const exact = "NOPASSWD abox auth set tok --secret-file -"
	type shape struct {
		shape, rules string
		program      bool
		words        string
		asks         bool
		ran          string // what abox printed; "" when sudo refused
	}
	shapes := []shape{
		{"NOPASSWD ALL", "NOPASSWD ALL", false, "status", false, "ran[status] stdin[DATA]"},
		{"ALL with a password", "PASSWD ALL", false, "status", true, "ran[status] stdin[DATA]"},
		{"a NOPASSWD star, its words", "PASSWD ALL\nNOPASSWD abox ext op *", false, "ext op x", false, "ran[ext op x] stdin[DATA]"},
		{"a NOPASSWD star, other words", "PASSWD ALL\nNOPASSWD abox ext op *", false, "status", true, "ran[status] stdin[DATA]"},
		{"a NOPASSWD star before ALL (the last match wins)", "NOPASSWD abox ext op *\nPASSWD ALL", false, "ext op x", true, "ran[ext op x] stdin[DATA]"},
		{"NOPASSWD exact words, those", "PASSWD ALL\n" + exact, false, "auth set tok --secret-file -", false, "ran[auth set tok --secret-file -] stdin[DATA]"},
		{"NOPASSWD exact words, more words", "PASSWD ALL\n" + exact, false, "auth set tok --secret-file - x", true, "ran[auth set tok --secret-file - x] stdin[DATA]"},
		{"only NOPASSWD exact words, those", exact, false, "auth set tok --secret-file -", false, "ran[auth set tok --secret-file -] stdin[DATA]"},
		{"only NOPASSWD exact words, others (sudo refuses)", exact, false, "status", true, ""},
		{"a program, under an abox-only NOPASSWD rule", "PASSWD ALL\nNOPASSWD abox *", true, "abox2 install", true, "ran[install] stdin[DATA]"},
		{"a program, its own NOPASSWD rule", "PASSWD ALL\nNOPASSWD abox2 *", true, "abox2 install", false, "ran[install] stdin[DATA]"},
	}
	for _, listing := range []string{"", "rs"} {
		for _, c := range shapes {
			c.shape = "listing " + listing + ": " + c.shape
			b := newSudoBox(t, c.rules, listing)
			b.write("abox2", "#!/bin/sh\nprintf 'ran[%s] stdin[%s]' \"$*\" \"$(cat)\"\n")
			s := aboxScripts
			if c.program {
				s = programScripts
			}
			asked, res := b.flow(s, strings.Fields(c.words)...)
			if asked != c.asks || string(res.Stdout) != c.ran || (c.ran != "") != res.OK() {
				t.Errorf("%s: asked %v (want %v), printed %q (want %q), exit %d %s", c.shape, asked, c.asks, res.Stdout, c.ran, res.ExitCode, res.Stderr)
			}
			// a password kept from an earlier command goes straight to the password script, a timestamp there or not
			if c.ran != "" {
				for range 2 {
					if got := b.run(s.withPw, "hunter2\nDATA", strings.Fields(c.words)...); string(got.Stdout) != c.ran {
						t.Errorf("%s, a kept password: printed %q, want %q", c.shape, got.Stdout, c.ran)
					}
				}
			}
		}
	}
}

// TestDumpSudoScripts writes the scripts for the real-sudo check in a container (scripts/dev/sudo-shapes.sh).
func TestDumpSudoScripts(t *testing.T) {
	dir := os.Getenv("ABOX_DUMP_SUDO_SCRIPTS")
	if dir == "" {
		t.Skip("ABOX_DUMP_SUDO_SCRIPTS is not set")
	}
	for name, script := range map[string]string{"probe": aboxScripts.probe, "root": aboxScripts.root, "withpw": aboxScripts.withPw,
		"verify": scriptVerify, "run": aboxScripts.run, "probe-prog": programScripts.probe, "run-prog": programScripts.run, "root-prog": programScripts.root, "withpw-prog": programScripts.withPw} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
