package life

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// personWorld: an uninstall world whose manifest records the person's account, with two folders in ~abox-dev/work.
func personWorld(t *testing.T) (*Uninstall, string) {
	t.Helper()
	u, p, _ := runWorld(t, `,"dev_account":{"name":"abox-dev","marker":"abox-dev-account"}`)
	u.Test = true // the sandbox: no admin to give the copies to
	u.devName, u.devHome = "abox-dev", p.Root+"/home/abox-dev"
	for _, f := range []string{"work/project.web/scratch/notes", "work/owner__repo/main.go"} {
		path := filepath.Join(u.devHome, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("the person's own work"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return u, u.devHome + "/work"
}

// The plan counts the person's work folders as it counts the agents' workspace clones, and says where they are copied.
func TestUninstallsPlanCountsThePersonsWork(t *testing.T) {
	u, work := personWorld(t)
	u.plan()
	want := "  remove  2 work folder(s) of the person in " + work + ": owner__repo and project.web\n"
	if got := u.S.Out.(*bytes.Buffer).String(); !strings.Contains(got, want) {
		t.Errorf("no %q in the plan:\n%s", want, got)
	}
	u.S.Out.(*bytes.Buffer).Reset()
	u.Opt.KeepWorkspace = "/srv/kept"
	u.plan()
	if got := u.S.Out.(*bytes.Buffer).String(); !strings.Contains(got, ": owner__repo and project.web, copied to /srv/kept/person first\n") {
		t.Errorf("the plan does not say the copy:\n%s", got)
	}
	u.S.Out.(*bytes.Buffer).Reset()
	u.Opt.KeepAccount = true
	u.plan()
	if got := u.S.Out.(*bytes.Buffer).String(); strings.Contains(got, "work folder(s)") {
		t.Errorf("--keep-account keeps the home, but the plan removes the work:\n%s", got)
	}
}

// Without a terminal's yes, --yes or --keep-workspace, the person's work is not removed.
func TestUninstallRefusesThePersonsWorkWithoutConfirmation(t *testing.T) {
	u, _ := personWorld(t)
	err := u.confirm()
	if err == nil || err.Error() != "the person's work folders are not removed without confirmation. Run the command again with --yes or --keep-workspace DIR" {
		t.Errorf("the refusal: %v", err)
	}
	for name, opt := range map[string]UninstallOptions{
		"--yes": {Yes: true}, "--keep-workspace": {KeepWorkspace: "/srv/kept"}, "--keep-account": {KeepAccount: true},
	} {
		u.Opt = opt
		if err := u.confirm(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	u.Opt, u.Ask = UninstallOptions{}, func() (bool, error) { return true, nil }
	if err := u.confirm(); err != nil {
		t.Errorf("a terminal's yes: %v", err)
	}
}

// --keep-workspace DIR copies the agents' clones into DIR and the person's work folders into DIR/person, through the
// person's home's opener: a link is copied as a link, never followed; DIR in the person's home is refused.
func TestKeepWorkspaceCopiesThePersonsWork(t *testing.T) {
	u, work := personWorld(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("not the person's"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, work+"/owner__repo/link"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(u.P.Home+"/workspace/o__r", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := u.copyPersonWork(u.devHome + "/kept"); err == nil || !strings.Contains(err.Error(), "the person's work folder cannot be copied into the person's home") {
		t.Errorf("a copy into the person's home: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "kept")
	u.Opt.KeepWorkspace = dest
	if err := u.workspace(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dest + "/o__r"); err != nil || !info.IsDir() {
		t.Errorf("the agents' clone: %v", err)
	}
	if data, err := os.ReadFile(dest + "/person/project.web/scratch/notes"); err != nil || string(data) != "the person's own work" {
		t.Errorf("the person's work: %q %v", data, err)
	}
	if info, err := os.Lstat(dest + "/person/owner__repo/link"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is not copied as a link: %v", err)
	}
	if got, want := u.copiedWorkspace(), "Copied the workspace clones to "+dest+" and the person's work folders to "+dest+"/person"; got != want {
		t.Errorf("the line %q, want %q", got, want)
	}
}
