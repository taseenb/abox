package life_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	lifecmd "github.com/taseenb/abox/cli/internal/cmds/life"
)

// lifeRun runs args on exportWorld's box (systemctl answers; no credential opens here); keys, when not empty, are typed
// on a terminal (its drawing on standard error).
func lifeRun(t *testing.T, root, keys string, args ...string) (int, string, string) {
	t.Helper()
	return lifeRunWith(t, root, keys, nil, args...)
}

// lifeRunWith is lifeRun with the harness set up further first (setup, when not nil).
func lifeRunWith(t *testing.T, root, keys string, setup func(h *clitest.Harness), args ...string) (int, string, string) {
	t.Helper()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester"})
	if setup != nil {
		setup(h)
	}
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + root + "/home/tester:/bin/bash\n")
	h.Runner.On("getent", "passwd").Exits(2)
	h.Runner.On("getent", "group").Exits(2)
	h.Runner.On("systemctl").Exits(0)
	h.Runner.On("systemd-run").Exits(1)
	if keys != "" {
		h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(keys)
	}
	reg := cli.NewRegistry()
	reg.Add(lifecmd.Commands()...)
	code := h.Run(reg, args...)
	return code, h.Out.String(), h.Err.String()
}

// took: a step's line on a terminal ends with how long it took.
var took = regexp.MustCompile(` \([0-9.]+ s\)\n`)

var escapes = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]|\r`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escapes.ReplaceAllString(drawn, "") }

// archiveWorld: exportWorld's box backed up into /var/backups/abox, and also into the admin's home when two.
func archiveWorld(t *testing.T, two bool) (root string, archives []string) {
	t.Helper()
	root, _ = exportWorld(t)
	dirs := []string{filepath.Join(root, "var/backups/abox")}
	if two {
		dirs = append(dirs, filepath.Join(root, "home/tester"))
	}
	for _, dir := range dirs {
		if code, out, errOut := lifeRun(t, root, "", "backup", "--out", dir); code != 0 {
			t.Fatalf("backup: %d %q %q", code, out, errOut)
		}
		found, _ := filepath.Glob(filepath.Join(dir, "abox-*.tar.gz"))
		archives = append(archives, found...)
	}
	return root, archives
}

func paused(root string) bool {
	_, err := os.Lstat(filepath.Join(root, "etc/abox/STANDBY"))
	return err == nil
}

// On a terminal with no archive named, restore names the box's archive and what a restore changes, then asks once.
func TestRestoreNamesTheArchiveAndAsksOnce(t *testing.T) {
	t.Run("no", func(t *testing.T) {
		root, archives := archiveWorld(t, false)
		code, out, errOut := lifeRun(t, root, "n", "restore")
		out = took.ReplaceAllString(out, "\n")
		if code != 0 || !strings.HasPrefix(out, "✓ archive checked: "+archives[0]+"\n  made by abox ") ||
			!strings.Contains(out, "\nRestoring replaces the admin's configuration") || !strings.HasSuffix(out, "\nnot restored: nothing was changed\n") ||
			!strings.Contains(screen(errOut), "Restore it? Box on standby  no") || paused(root) {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("yes", func(t *testing.T) {
		root, _ := archiveWorld(t, false)
		// the apply loads the firewall first: its unit's template, and systemd's folder
		for _, dir := range []string{"opt/abox/systemd", "etc/systemd/system"} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "opt/abox/systemd", box.FirewallUnit), []byte("[Unit]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := lifeRun(t, root, "y", "restore")
		out = took.ReplaceAllString(out, "\n")
		if code != 0 || !strings.Contains(out, "\n✓ box on standby, agentd stopped\n") || !paused(root) ||
			!strings.HasSuffix(out, "\nRestored; the box is on standby: sudo abox doctor, then sudo abox standby off\n") {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
	t.Run("a dry run asks nothing", func(t *testing.T) {
		root, _ := archiveWorld(t, false)
		code, out, errOut := lifeRun(t, root, "y", "restore", "--dry-run")
		if code != 0 || !strings.HasSuffix(out, "\ndry run: nothing was changed\n") || strings.Contains(screen(errOut), "Restore it?") || paused(root) {
			t.Fatalf("exit %d: %q %q", code, out, errOut)
		}
	})
}

// Several archives are a choice, newest first (a dry run asks nothing more); leaving it changes nothing.
func TestRestoreOffersTheBoxsArchives(t *testing.T) {
	root, archives := archiveWorld(t, true)
	code, out, errOut := lifeRun(t, root, "\x1b[B\r", "restore", "--dry-run") // the second: the admin's home's
	if code != 0 || !strings.Contains(screen(errOut), "Which archive?  ") ||
		!strings.HasPrefix(took.ReplaceAllString(out, "\n"), "✓ archive checked: "+archives[1]+"\n") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if code, out, errOut := lifeRun(t, root, "\x1b", "restore"); code != 130 || paused(root) {
		t.Fatalf("esc: exit %d: %q %q", code, out, errOut)
	}
}

// Without a terminal the newest archive in /var/backups/abox is restored, no question; the restore is quiet: a line
// per part, its details printed under Details: when it fails (here agentd does not stop or start), shown with -v.
func TestRestoreWithoutATerminalIsQuiet(t *testing.T) {
	failing := func(h *clitest.Harness) {
		h.Runner.On("systemctl", "stop").Exits(1)
		h.Runner.On("systemctl", "restart").Exits(1)
	}
	for _, verbose := range []bool{false, true} {
		root, archives := archiveWorld(t, true)
		args := []string{"restore"}
		if verbose {
			args = append([]string{"-v"}, args...)
		}
		code, out, errOut := lifeRunWith(t, root, "", failing, args...)
		if code != 1 || !strings.Contains(out, "✓ archive checked: "+archives[0]+"\n") || !strings.Contains(out, "\n✗ the box is on standby, but agentd did not stop\n") ||
			!strings.Contains(out, "\n! the box is on standby: sudo abox doctor, then sudo abox standby off\n") ||
			!strings.Contains(errOut, "abox: the restore did not finish: agentd (then `sudo systemctl stop abox-agentd.service`)") || !paused(root) {
			t.Fatalf("-v %v: exit %d: %q %q", verbose, code, out, errOut)
		}
		details := errOut
		if verbose {
			details = out
			if strings.Contains(errOut, "Details:") {
				t.Errorf("-v printed the details twice: %q", errOut)
			}
		} else if strings.Contains(out, "   ") || !strings.Contains(errOut, "Details:\n") {
			t.Errorf("not quiet: %q %q", out, errOut)
		}
		if !strings.Contains(details, "   config sync\n") || !strings.Contains(details, "  parts: ") {
			t.Errorf("-v %v: the details: %q %q", verbose, out, errOut)
		}
	}
}

// export asks for its folder on a terminal (nothing typed: the box's backups folder); without one, its usage error.
func TestExportAsksForItsFolder(t *testing.T) {
	root, _ := exportWorld(t)
	typed := filepath.Join(root, "typed")
	for keys, file := range map[string]string{typed + "\r": filepath.Join(typed, "abox-export.json"),
		"\r": filepath.Join(root, "var/backups/abox/abox-export.json")} {
		code, out, errOut := lifeRun(t, root, keys, "export")
		if code != 0 || took.ReplaceAllString(out, "\n") != "✓ config.json checked, the manifest's secrets left out\nExported to "+file+"\n" ||
			!strings.Contains(screen(errOut), "Folder on the box") {
			t.Fatalf("%q: exit %d: %q %q", keys, code, out, errOut)
		}
		if _, err := os.Stat(file); err != nil {
			t.Error(err)
		}
	}
	if code, _, errOut := lifeRun(t, root, "", "export"); code != 2 || !strings.HasPrefix(errOut, "abox: export needs --dir DIR\n") {
		t.Errorf("no terminal: exit %d %q", code, errOut)
	}
}

// backup is quiet: a line per part and the archive; -v shows what each part did.
func TestBackupIsQuiet(t *testing.T) {
	root, _ := exportWorld(t)
	dir := filepath.Join(root, "out")
	code, out, errOut := lifeRun(t, root, "", "backup", "--out", dir)
	line := regexp.MustCompile(`^✓ abox's data\nArchive: ` + regexp.QuoteMeta(dir) + `/abox-[0-9TZ]+\.tar\.gz \([0-9]+ KiB\) · keep a copy off the box\n$`)
	if code != 0 || !line.MatchString(out) {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if code, out, errOut := lifeRun(t, root, "", "-v", "backup", "--out", dir); code != 0 || !strings.Contains(out, "   backing up abox's data\n") {
		t.Fatalf("-v: exit %d: %q %q", code, out, errOut)
	}
}
