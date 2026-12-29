package life_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	lifecmd "github.com/taseenb/abox/cli/internal/cmds/life"
)

// removalBox: an installed box with nothing recorded but its admin, and kept logs; or, with retained, an uninstalled
// one whose retained record names its logs.
func removalBox(t *testing.T, retained bool) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"etc/abox", "var/log/abox", "var/lib/abox", "home/tester/.abox"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file, doc := "etc/abox/instance.json", `{"schema":"abox/instance@1","schema_version":1,"install_id":"0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6",`+
		`"admin":{"name":"tester","home":"`+root+`/home/tester"},"paths":[{"path":"`+root+`/var/log/abox","kind":"dir","provenance":"created"}],"units":[],"secrets":{"key":null,"items":[]},"packages":[],"apt_sources":[]}`
	if retained {
		file, doc = "var/lib/abox/retained.json", `{"schema":"abox/retained@1","paths":["`+root+`/var/log/abox"],"credentials":[]}`
	}
	if err := os.WriteFile(filepath.Join(root, file), []byte(doc+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// removalRun runs args on root, on a terminal typed keys when keys is not "".
func removalRun(t *testing.T, root, keys string, args ...string) (int, string, string) {
	t.Helper()
	reg := cli.NewRegistry()
	reg.Add(lifecmd.Commands()...)
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Runner.On("systemctl")
	if keys != "" {
		h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(keys)
	}
	code := h.Run(reg, args...)
	return code, h.Out.String(), h.Err.String()
}

func installed(root string) bool {
	_, err := os.Stat(filepath.Join(root, "etc/abox/instance.json"))
	return err == nil
}

// The plan (what goes, what stays) is shown, then the one question on a terminal; yes removes, a line per phase and a
// summary; no changes nothing.
func TestUninstallShowsItsPlanThenAsksOnce(t *testing.T) {
	plan := "Uninstall plan\n  remove  the tool tree "
	t.Run("yes", func(t *testing.T) {
		root := removalBox(t, false)
		code, out, errOut := removalRun(t, root, "y", "uninstall")
		if code != 0 || installed(root) || !strings.HasPrefix(out, plan) || !strings.Contains(out, "  keep    the logs "+root+"/var/log/abox\n") ||
			!strings.Contains(errOut, "Uninstall abox from this box?") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
		if !strings.Contains(out, "✓ Removed the tool tree and abox's files") ||
			!strings.HasSuffix(out, "abox is uninstalled. What it kept is listed in "+root+"/var/lib/abox/retained.json.\n"+
				"Next: to delete it, run sudo ./uninstall.sh --purge-retained in a release tree (the abox command is gone).\n"+
				"That command leaves the admin's configuration "+root+"/home/tester/.abox.\n") {
			t.Errorf("%q", out)
		}
		if strings.Contains("\n"+out, "\n   ") || strings.Contains(out, "== ") || strings.Contains(out, "would") {
			t.Errorf("a log line is shown: %q", out)
		}
	})
	t.Run("no", func(t *testing.T) {
		root := removalBox(t, false)
		code, out, errOut := removalRun(t, root, "n", "uninstall")
		if code != 1 || !installed(root) || !strings.HasPrefix(out, plan) || strings.Contains(out, "✓") ||
			!strings.Contains(errOut, "nothing was uninstalled or changed") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
}

// Without a terminal nothing is asked: the plan, the phases and the summary; --dry-run prints the plan only (-v each
// removal it would make).
func TestUninstallWithoutATerminalAndItsDryRun(t *testing.T) {
	root := removalBox(t, false)
	code, out, errOut := removalRun(t, root, "", "uninstall", "--dry-run")
	if code != 0 || !installed(root) || !strings.HasSuffix(out, "Dry run: nothing was changed. Add -v to list each removal.\n") ||
		strings.Contains(out, "would") || strings.Contains(out, "✓") || errOut != "" {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if code, out, _ = removalRun(t, root, "", "uninstall", "--dry-run", "-v"); code != 0 || !strings.Contains(out, "would remove: "+root+"/etc/abox\n") {
		t.Fatalf("-v: exit %d: %q", code, out)
	}
	code, out, errOut = removalRun(t, root, "", "uninstall")
	if code != 0 || installed(root) || !strings.Contains(out, "✓ Removed the tool tree and abox's files\n") ||
		strings.Contains(errOut, "Uninstall abox from this box?") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
}

// purge-retained lists what it removes, asks once on a terminal (--yes does not), then removes it as one step.
func TestPurgeRetainedListsThenAsksOnce(t *testing.T) {
	root := removalBox(t, true)
	logs := filepath.Join(root, "var/log/abox")
	code, out, errOut := removalRun(t, root, "n", "purge-retained")
	if _, err := os.Stat(logs); code != 1 || err != nil || !strings.HasPrefix(out, "Purge plan: what the uninstall kept\n  remove  "+logs+"\n") ||
		!strings.Contains(errOut, "Remove what the uninstall kept?") {
		t.Fatalf("no: exit %d: %q %q", code, out, errOut)
	}
	code, out, errOut = removalRun(t, root, "y", "purge-retained")
	if _, err := os.Stat(logs); code != 0 || !os.IsNotExist(err) ||
		!strings.Contains(out, "✓ Removed what the uninstall kept · 1 path(s)") || !strings.HasSuffix(out, "\nThe admin's ~/.abox, the packages abox installed, the accounts and the adopted credentials stay, if the uninstall kept them.\n") {
		t.Fatalf("yes: exit %d: %q %q", code, out, errOut)
	}
	root = removalBox(t, true)
	if code, out, errOut = removalRun(t, root, "x", "purge-retained", "--yes"); code != 0 || strings.Contains(errOut, "Remove what") {
		t.Fatalf("--yes: exit %d: %q %q", code, out, errOut)
	}
}
