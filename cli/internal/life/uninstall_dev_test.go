package life

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// releaseCatalogIn: the release's extensions (the repository's) as p's tree's catalog, whose harnesses' session blocks
// name the server's password folder and the bind's mount point uninstall removes.
func releaseCatalogIn(t *testing.T, p box.Paths) {
	t.Helper()
	if err := os.CopyFS(apply.CatalogDir(p.Tree), os.DirFS(filepath.Join("..", "..", "..", "extensions"))); err != nil {
		t.Fatal(err)
	}
}

// Without a catalog (its tree gone), the password folders under /run/abox go by their name (dev-*), and no mount point
// is known, so none goes.
func TestUninstallWithoutACatalogRemovesThePasswordFoldersByName(t *testing.T) {
	u, p, _ := runWorld(t, `,"dev_account":{"name":"abox-dev","marker":"abox-dev-account"}`)
	u.devName = "abox-dev"
	dirs, mount := []string{box.DevPasswordDir(p, "opencode"), box.DevPasswordDir(p, "another")}, p.Root+"/etc/claude-code"
	for _, d := range append(slices.Clone(dirs), mount) {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := u.devRuntime(); err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if _, err := os.Lstat(d); err == nil {
			t.Errorf("%s is left", d)
		}
	}
	if _, err := os.Lstat(mount); err != nil {
		t.Errorf("a mount point no catalog names is removed: %v", err)
	}
}

// Before the accounts go, uninstall stops the person's units, removes root's folder of the person's server password and
// Claude Code's mount point when it is an empty folder; a mount point that holds anything stays.
func TestUninstallStopsThePersonsUnitsAndRemovesTheirRuntime(t *testing.T) {
	for _, held := range []bool{false, true} {
		u, p, run := runWorld(t, `,"dev_account":{"name":"abox-dev","marker":"abox-dev-account"}`)
		u.devName = "abox-dev"
		releaseCatalogIn(t, p)
		dir, mount := box.DevPasswordDir(p, "opencode"), p.Root+"/etc/claude-code"
		for _, d := range []string{dir, mount} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "password"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if held {
			if err := os.WriteFile(filepath.Join(mount, "managed-settings.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := u.devRuntime(); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(run.Calls(), "systemctl stop abox-dev-*") {
			t.Errorf("the person's units are not stopped: %q", run.Calls())
		}
		if _, err := os.Lstat(dir); err == nil {
			t.Errorf("%s is left", dir)
		}
		if _, err := os.Lstat(mount); (err == nil) != held {
			t.Errorf("the mount point holding something %v: %v", held, err)
		}
	}
}

func TestUninstallsDryRunSaysThePersonsRuntimeAndChangesNothing(t *testing.T) {
	u, p, run := runWorld(t, `,"dev_account":{"name":"abox-dev","marker":"abox-dev-account"}`)
	u.devName, u.Opt.DryRun = "abox-dev", true
	releaseCatalogIn(t, p)
	dir, mount := box.DevPasswordDir(p, "opencode"), p.Root+"/etc/claude-code"
	for _, d := range []string{dir, mount} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := u.devRuntime(); err != nil {
		t.Fatal(err)
	}
	out := u.S.Out.(interface{ String() string }).String()
	for _, want := range []string{"would: systemctl stop abox-dev-*\n", "would remove: " + dir + "\n", "would: rmdir " + mount + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if slices.ContainsFunc(run.Calls(), func(c string) bool { return strings.HasPrefix(c, "systemctl stop") }) {
		t.Errorf("a dry run stopped units: %q", run.Calls())
	}
	for _, d := range []string{dir, mount} {
		if _, err := os.Lstat(d); err != nil {
			t.Errorf("a dry run removed %s", d)
		}
	}
}

// A box without the person's account has none of its units: nothing to stop.
func TestUninstallWithoutThePersonsAccountStopsNoPersonsUnit(t *testing.T) {
	u, _, run := runWorld(t, "")
	if err := u.devRuntime(); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(run.Calls(), func(c string) bool { return strings.Contains(c, "abox-dev-") }) {
		t.Errorf("stopped the person's units: %q", run.Calls())
	}
}
