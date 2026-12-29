package life_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	lifecmd "github.com/taseenb/abox/cli/internal/cmds/life"
)

func TestTheRemovalVerbsRunAfterTheBoxIsGone(t *testing.T) {
	root := t.TempDir()
	reg := cli.NewRegistry()
	reg.Add(lifecmd.Commands()...)
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	if code := h.Run(reg, "uninstall"); code != 0 || h.Out.String() != "abox is not installed here ("+root+"/etc/abox/instance.json is missing). Nothing to remove.\n" {
		t.Errorf("uninstall: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	if code := h.Run(reg, "purge-retained", "--dry-run"); code != 0 || h.Out.String() != "Nothing to purge: "+root+"/var/lib/abox/retained.json does not exist.\n" {
		t.Errorf("purge-retained: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	h = clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	if code := h.Run(reg, "export", "--dir", root+"/x"); code != 1 || !strings.Contains(h.Err.String(), "runs on a box") {
		t.Errorf("export still needs a box: %d %q", code, h.Err.String())
	}
}

// "not root" is tested here: the recordings run with ABOX_TEST=1, which passes require_root.
func TestTheLifecycleVerbsNeedRoot(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	reg := cli.NewRegistry()
	reg.Add(lifecmd.Commands()...)
	for _, args := range [][]string{{"uninstall", "--dry-run"}, {"purge-retained", "--dry-run"}, {"export", "--dir", root + "/x"}} {
		h := clitest.New(map[string]string{"ABOX_ROOT": root})
		if code := h.Run(reg, args...); code != 1 || !strings.Contains(h.Err.String(), "root") || h.Out.Len() != 0 {
			t.Errorf("%v: %d %q %q", args, code, h.Out.String(), h.Err.String())
		}
	}
}
