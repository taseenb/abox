package remote

import (
	"os"
	"strings"
	"testing"
)

// A real sudo-rs listing: NOPASSWD ALL, then ALL with a password, then a per-command NOPASSWD drop-in.
const listing = `User admin may run the following commands on box-1:

Sudoers entry:
    RunAsUsers: ALL
    Options: !authenticate
    Commands:
	ALL

Sudoers entry:
    RunAsUsers: ALL
    RunAsGroups: ALL
    Options: authenticate
    Commands:
	ALL

Sudoers entry:
    RunAsUsers: root
    Options: !authenticate
    Commands:
	/usr/local/bin/abox ext op *
	/usr/bin/rm -f /etc/sudoers.d/zz-abox-shape
`

func probeOut(cmd, listing string) string { return cmd + "\n" + sudoListMarker + "\n" + listing }

func TestTheSudoListingAnswersNoPasswordOnlyForTheLastMatchingEntry(t *testing.T) {
	entry := func(runAs, options string, commands ...string) string {
		return "\nSudoers entry:\n    RunAsUsers: " + runAs + "\n    Options: " + options + "\n    Commands:\n\t" + strings.Join(commands, "\n\t") + "\n"
	}
	passwdAll := entry("ALL", "authenticate", "ALL")
	for _, c := range []struct {
		name, cmd, listing string
		want               bool
	}{
		{"box-1, the per-command rule", "/usr/local/bin/abox ext op github status", listing, true},
		{"box-1, another verb", "/usr/local/bin/abox status", listing, false},
		{"box-1, the star needs its space", "/usr/local/bin/abox ext op", listing, false},
		{"exact words", "/usr/bin/rm -f /etc/sudoers.d/zz-abox-shape", listing, true},
		{"exact words, more", "/usr/bin/rm -f /etc/sudoers.d/zz-abox-shape x", listing, false},
		{"the path alone allows any arguments", "/usr/local/bin/abox status", passwdAll + entry("root", "!authenticate", "/usr/local/bin/abox"), true},
		{"a password rule after it wins", "/usr/local/bin/abox ext op x", entry("root", "!authenticate", "/usr/local/bin/abox ext op *") + passwdAll, false},
		{"a Cmnd_Alias", "/usr/local/bin/abox ext op x", passwdAll + entry("root", "!authenticate", "ABOX_OPS"), false},
		{"a glob in the middle", "/usr/local/bin/abox ext op x", passwdAll + entry("root", "!authenticate", "/usr/local/bin/abox * x"), false},
		{"a glob in the path", "/usr/local/bin/abox ext op x", passwdAll + entry("root", "!authenticate", "/usr/local/bin/*"), false},
		{"a negated command", "/usr/local/bin/abox ext op x", passwdAll + entry("root", "!authenticate", "ALL", "!/usr/bin/su"), false},
		{"RunAs another user only", "/usr/local/bin/abox ext op x", passwdAll + entry("bob", "!authenticate", "ALL"), false},
		{"RunAs another user only, after a NOPASSWD rule", "/usr/local/bin/abox ext op x", passwdAll + entry("root", "!authenticate", "ALL") + entry("bob", "authenticate", "ALL"), true},
		{"RunAs an alias", "/usr/local/bin/abox ext op x", entry("root", "!authenticate", "ALL") + entry("ADMINS", "authenticate", "ALL"), false},
		{"C sudo's form: no Options line means a password", "/usr/local/bin/abox ext op x", "\nSudoers entry: /etc/sudoers.d/t\n    RunAsUsers: root\n    Commands:\n\tALL\n", false},
		{"no marker", "/usr/local/bin/abox ext op x", "", false},
		{"two command lines", "/usr/local/bin/abox ext op x\ny", listing, false},
	} {
		out := probeOut(c.cmd, c.listing)
		if c.name == "no marker" {
			out = c.cmd + "\n" + listing
		}
		if got := sudoListAllowsWithoutPassword(out); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestSudoListDecide is the decision for scripts/dev/sudo-shapes.sh: passes when ABOX_SUDO_LISTING needs no password.
func TestSudoListDecide(t *testing.T) {
	path := os.Getenv("ABOX_SUDO_LISTING")
	if path == "" {
		t.Skip("ABOX_SUDO_LISTING is not set")
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sudoListAllowsWithoutPassword(string(out)) {
		t.Fatal("asks")
	}
}

// A RunAs list with a negation, or an entry naming only groups, answers "ask" (0), never "no password".
func TestRunsAsRootAsksOnNegationOrGroupsOnly(t *testing.T) {
	neg := "Sudoers entry:\n    RunAsUsers: ALL, !root\n    Options: !authenticate\n    Commands:\n\tALL\n"
	grp := "Sudoers entry:\n    RunAsGroups: wheel\n    Options: !authenticate\n    Commands:\n\tALL\n"
	for name, l := range map[string]string{"(ALL, !root)": neg, "(:wheel)": grp} {
		es := sudoEntries(l)
		if len(es) != 1 || es[0].runsAsRoot() != 0 {
			t.Errorf("%s: runsAsRoot = %d, want 0", name, es[0].runsAsRoot())
		}
		if sudoListAllowsWithoutPassword(probeOut("/usr/bin/true", l)) {
			t.Errorf("%s: answered no password", name)
		}
	}
}
