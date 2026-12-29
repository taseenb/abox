package cli_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// Each session verb's own help page (help_sessions.go), pinned before the per-harness code moves behind the contract:
// its usage, its words and the alias's commands. The root and help all pages pin the verbs' lines (abox-root.txt,
// abox-all.txt). -update rewrites the goldens.
func TestGoldenEachSessionVerbsHelpPage(t *testing.T) {
	for golden, forms := range map[string][][]string{
		"abox-opencode.txt": {{"opencode", "-h"}, {"opencode", "--help"}, {"help", "opencode"}},
		"abox-claude.txt":   {{"claude", "-h"}, {"claude", "--help"}, {"help", "claude"}},
	} {
		for _, args := range forms {
			code, out, errOut := runAbox(t, args...)
			if code != 0 || errOut != "" {
				t.Fatalf("abox %v: exit %d, stderr %q", args, code, errOut)
			}
			clitest.Golden(t, golden, out)
		}
	}
}

// Without a box (none chosen, no default, not on one), WORD COMMAND -h shows the command's help, as WORD -h does.
func TestASessionVerbsCommandHelpNeedsNoBox(t *testing.T) {
	for _, args := range [][]string{{"opencode", "login", "-h"}, {"opencode", "files", "-h"}, {"claude", "login", "--help"}, {"claude", "status", "-h"}} {
		code, out, errOut := runAbox(t, args...)
		if code != 0 || errOut != "" || !strings.HasPrefix(out, "usage: abox "+args[0]+" "+args[1]) {
			t.Errorf("abox %v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
}
